package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

const maxWeighingWeightKg = 2_000_000_000

type weighGatePolygonRepo interface {
	FindByID(ctx context.Context, id int64) (*repository.Polygon, error)
	UpdateWeighGateHeartbeat(ctx context.Context, polygonID int64, online, cameraConnected, scaleConnected bool, seenAt time.Time) error
}

type weighGateVehicleRepo interface {
	FindActivePlates(ctx context.Context, polygonID *int64) ([]string, error)
	FindIDByNormalizedPlate(ctx context.Context, normalizedPlate string) (*int64, error)
}

type weighGateWeighingRepo interface {
	FindDuplicateID(ctx context.Context, polygonID int64, plate string, weightKg int, weighedAtUTC time.Time) (int64, bool, error)
	CreateAndMarkOnline(ctx context.Context, polygonID int64, vehicleID *int64, plate string, weightKg int, weighedAtUTC time.Time, nowUTC time.Time) (int64, error)
}

type WeighGateService struct {
	polygonRepo  weighGatePolygonRepo
	vehicleRepo  weighGateVehicleRepo
	weighingRepo weighGateWeighingRepo
	clock        helper.Clock
}

func NewWeighGateService(
	polygonRepo weighGatePolygonRepo,
	vehicleRepo weighGateVehicleRepo,
	weighingRepo weighGateWeighingRepo,
	clock helper.Clock,
) *WeighGateService {
	return &WeighGateService{
		polygonRepo:  polygonRepo,
		vehicleRepo:  vehicleRepo,
		weighingRepo: weighingRepo,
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

	newID, err := s.weighingRepo.CreateAndMarkOnline(
		ctx, polygon.ID, vehicleID, plate, weightKg, weighedAt, s.clock.Now(),
	)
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

	if err := s.polygonRepo.UpdateWeighGateHeartbeat(
		ctx, polygon.ID, online, cameraConnected, scaleConnected, s.clock.Now(),
	); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return dto.NotFound(dto.ErrPolygonNotFound)
		}
		return err
	}
	return nil
}
