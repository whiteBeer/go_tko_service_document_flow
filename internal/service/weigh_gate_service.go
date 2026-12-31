package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

const (
	maxWeighingWeightKg      = 2_000_000_000
	maxWeighingPhotoBytes    = 2 * 1024 * 1024 // 2 MiB декодированного изображения
	maxWeighingPhotoBase64   = 3 * 1024 * 1024 // с запасом под ~33% overhead base64
)

type weighGatePolygonRepo interface {
	FindByID(ctx context.Context, id int64) (*repository.Polygon, error)
	RecordWeighGateHeartbeat(ctx context.Context, polygonID int64, online bool, scaleStatus, cameraStatus string, scaleZeroKg *int, seenAt time.Time) error
	ExpireStaleWeighGates(ctx context.Context, cutoffUTC, nowUTC time.Time) (int, error)
}

type weighGateVehicleRepo interface {
	FindActivePlates(ctx context.Context, polygonID *int64) ([]string, error)
	FindIDByNormalizedPlate(ctx context.Context, normalizedPlate string) (*int64, error)
}

type weighGateWeighingRepo interface {
	FindDuplicateID(ctx context.Context, polygonID int64, plate string, weightKg int, weighedAtUTC time.Time) (int64, bool, error)
	CreateAndMarkOnline(ctx context.Context, polygonID int64, vehicleID *int64, plate string, weightKg int, weighedAtUTC time.Time, photoKey *string, nowUTC time.Time) (int64, error)
}

type WeighGateService struct {
	polygonRepo  weighGatePolygonRepo
	vehicleRepo  weighGateVehicleRepo
	weighingRepo weighGateWeighingRepo
	photoStorage WeighingPhotoStorage
	clock        helper.Clock
}

func NewWeighGateService(
	polygonRepo weighGatePolygonRepo,
	vehicleRepo weighGateVehicleRepo,
	weighingRepo weighGateWeighingRepo,
	photoStorage WeighingPhotoStorage,
	clock helper.Clock,
) *WeighGateService {
	return &WeighGateService{
		polygonRepo:  polygonRepo,
		vehicleRepo:  vehicleRepo,
		weighingRepo: weighingRepo,
		photoStorage: photoStorage,
		clock:        clock,
	}
}

func (s *WeighGateService) Cars(ctx context.Context, polygonIDRaw string) ([]string, error) {
	var polygonID *int64
	if trimmed := strings.TrimSpace(polygonIDRaw); trimmed != "" {
		id, ok := helper.ParsePositiveInt64(trimmed)
		if !ok {
			return nil, dto.BadRequest(dto.ErrPolygonNotFound)
		}
		poly, err := s.polygonRepo.FindByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if poly == nil {
			return nil, dto.NotFound(dto.ErrPolygonNotFound)
		}
		polygonID = &id
	}

	plates, err := s.vehicleRepo.FindActivePlates(ctx, polygonID)
	if err != nil {
		return nil, err
	}
	if plates == nil {
		plates = []string{}
	}
	return plates, nil
}

// RecordWeighing принимает одно событие взвешивания.
// Возвращает HTTP-статус (201 создано, 200 дубликат) и JSON-тело.
func (s *WeighGateService) RecordWeighing(
	ctx context.Context,
	polygonIDRaw string,
	body map[string]any,
) (int, dto.WeighGateWeighingResponse, error) {
	polygonID, ok := helper.ParsePositiveInt64(strings.TrimSpace(polygonIDRaw))
	if !ok {
		return 0, dto.WeighGateWeighingResponse{}, dto.BadRequest(dto.ErrWeighGatePolygonRequired)
	}

	polygon, err := s.polygonRepo.FindByID(ctx, polygonID)
	if err != nil {
		return 0, dto.WeighGateWeighingResponse{}, err
	}
	if polygon == nil {
		return 0, dto.WeighGateWeighingResponse{}, dto.NotFound(dto.ErrPolygonNotFound)
	}

	rawPlate, ok := body["plate"].(string)
	if !ok {
		return 0, dto.WeighGateWeighingResponse{}, dto.Unprocessable(dto.ErrWeighGateInvalidPayload)
	}
	plate := helper.NormalizeLicenseNumber(rawPlate)
	if plate == "" || utf8.RuneCountInString(plate) > 64 {
		return 0, dto.WeighGateWeighingResponse{}, dto.Unprocessable(dto.ErrWeighGateInvalidPayload)
	}

	weightKg, ok := helper.ParseExactInt(body["weightKg"])
	if !ok || weightKg <= 0 || weightKg > maxWeighingWeightKg {
		return 0, dto.WeighGateWeighingResponse{}, dto.Unprocessable(dto.ErrWeighGateInvalidPayload)
	}

	rawWeighedAt, ok := body["weighedAt"].(string)
	if !ok || strings.TrimSpace(rawWeighedAt) == "" {
		return 0, dto.WeighGateWeighingResponse{}, dto.Unprocessable(dto.ErrWeighGateInvalidPayload)
	}
	weighedAt, err := helper.ParseWeighedAt(rawWeighedAt)
	if err != nil {
		return 0, dto.WeighGateWeighingResponse{}, dto.Unprocessable(dto.ErrWeighGateInvalidPayload)
	}

	// Предварительная проверка дубликата
	existingID, exists, err := s.weighingRepo.FindDuplicateID(ctx, polygon.ID, plate, weightKg, weighedAt)
	if err != nil {
		return 0, dto.WeighGateWeighingResponse{}, err
	}
	if exists {
		return 200, dto.WeighGateWeighingResponse{
			OK:        true,
			ID:        &existingID,
			Duplicate: true,
		}, nil
	}

	// Ищем ТС среди ВСЕХ транспортных средств (независимо от status и vehicle_polygons)
	vehicleID, err := s.vehicleRepo.FindIDByNormalizedPlate(ctx, plate)
	if err != nil {
		return 0, dto.WeighGateWeighingResponse{}, err
	}

	var photoKey *string
	if rawPhoto, hasPhoto := body["photoBase64"]; hasPhoto && rawPhoto != nil && s.photoStorage != nil {
		if photoBytes, contentType, ok := decodeWeighingPhoto(rawPhoto); !ok {
			slog.Warn("weigh-gate: некорректное фото взвешивания, сохраняем без фото", "polygon_id", polygon.ID, "plate", plate)
		} else {
			key := buildWeighingPhotoKey(polygon.ID, weighedAt, contentType)
			if upErr := s.photoStorage.UploadPhoto(ctx, key, photoBytes, contentType); upErr != nil {
				slog.Warn("weigh-gate: не удалось загрузить фото в MinIO, сохраняем без фото", "polygon_id", polygon.ID, "plate", plate, "error", upErr)
			} else {
				photoKey = &key
			}
		}
	}

	newID, err := s.weighingRepo.CreateAndMarkOnline(
		ctx, polygon.ID, vehicleID, plate, weightKg, weighedAt, photoKey, s.clock.Now(),
	)
	if err != nil && photoKey != nil && s.photoStorage != nil {
		if delErr := s.photoStorage.DeletePhoto(ctx, *photoKey); delErr != nil {
			slog.Warn("weigh-gate: не удалось удалить осиротевшее фото из MinIO", "photo_key", *photoKey, "error", delErr)
		}
	}
	if errors.Is(err, repository.ErrUniqueViolation) {
		// Гонка между двумя параллельными запросами с одним и тем же взвешиванием
		dupID, found, _ := s.weighingRepo.FindDuplicateID(ctx, polygon.ID, plate, weightKg, weighedAt)
		resp := dto.WeighGateWeighingResponse{OK: true, Duplicate: true}
		if found {
			resp.ID = &dupID
		}
		return 200, resp, nil
	}
	if err != nil {
		return 0, dto.WeighGateWeighingResponse{}, err
	}

	return 201, dto.WeighGateWeighingResponse{
		OK:        true,
		ID:        &newID,
		Duplicate: false,
	}, nil
}

func (s *WeighGateService) Heartbeat(ctx context.Context, polygonIDRaw string, body map[string]any) error {
	polygonID, ok := helper.ParsePositiveInt64(strings.TrimSpace(polygonIDRaw))
	if !ok {
		return dto.BadRequest(dto.ErrWeighGatePolygonRequired)
	}

	polygon, err := s.polygonRepo.FindByID(ctx, polygonID)
	if err != nil {
		return err
	}
	if polygon == nil {
		return dto.NotFound(dto.ErrPolygonNotFound)
	}

	online := helper.ParseBoolFlexible(body["online"], true)
	cameraConnected := online && helper.ParseBoolFlexible(body["cameraConnected"], false)
	scaleConnected := online && helper.ParseBoolFlexible(body["scaleConnected"], false)
	scaleMalfunction := scaleConnected && helper.ParseBoolFlexible(body["scaleMalfunction"], false)

	cameraStatus := dto.CameraStatusOffline
	if cameraConnected {
		cameraStatus = dto.CameraStatusOK
	}

	scaleStatus := dto.ScaleStatusOffline
	var scaleZeroKg *int
	if scaleConnected {
		if scaleMalfunction {
			scaleStatus = dto.ScaleStatusMalfunction
			if kg, ok := helper.ParseExactInt(body["scaleZeroKg"]); ok && kg >= -maxWeighingWeightKg && kg <= maxWeighingWeightKg {
				scaleZeroKg = &kg
			}
		} else {
			scaleStatus = dto.ScaleStatusOK
		}
	}

	if err := s.polygonRepo.RecordWeighGateHeartbeat(
		ctx, polygon.ID, online, scaleStatus, cameraStatus, scaleZeroKg, s.clock.Now(),
	); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return dto.NotFound(dto.ErrPolygonNotFound)
		}
		return err
	}
	return nil
}

// ExpireStalePolygons переводит полигоны без связи > 5 минут в статус offline в polygons_activity.
func (s *WeighGateService) ExpireStalePolygons(ctx context.Context) (int, error) {
	now := s.clock.Now()
	cutoff := now.Add(-WeighGateOnlineTimeout)
	return s.polygonRepo.ExpireStaleWeighGates(ctx, cutoff, now)
}

func decodeWeighingPhoto(raw any) ([]byte, string, bool) {
	str, ok := raw.(string)
	if !ok {
		return nil, "", false
	}
	s := strings.TrimSpace(str)
	if s == "" {
		return nil, "", false
	}
	if strings.HasPrefix(s, "data:") {
		if idx := strings.Index(s, ","); idx != -1 {
			s = strings.TrimSpace(s[idx+1:])
		}
	}
	if len(s) == 0 || len(s) > maxWeighingPhotoBase64 {
		return nil, "", false
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(data) == 0 || len(data) > maxWeighingPhotoBytes {
		return nil, "", false
	}
	ct := http.DetectContentType(data)
	switch ct {
	case "image/jpeg", "image/png", "image/webp":
		return data, ct, true
	default:
		return nil, "", false
	}
}

func buildWeighingPhotoKey(polygonID int64, weighedAt time.Time, contentType string) string {
	ext := "jpg"
	switch contentType {
	case "image/png":
		ext = "png"
	case "image/webp":
		ext = "webp"
	}
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	u := weighedAt.UTC()
	return fmt.Sprintf("polygons/%d/%s/%d_%s.%s", polygonID, u.Format("2006-01-02"), u.UnixMilli(), hex.EncodeToString(rnd[:]), ext)
}
