package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

const (
	WeighGateOnlineTimeout = 300 * time.Second
	defaultPageSize        = 25
	maxPageSize            = 100
)

type polygonStore interface {
	FindAll(ctx context.Context) ([]repository.Polygon, error)
	FindByID(ctx context.Context, id int64) (*repository.Polygon, error)
	Create(ctx context.Context, p *repository.Polygon) (*repository.Polygon, error)
	Update(ctx context.Context, p *repository.Polygon) (*repository.Polygon, error)
	Reorder(ctx context.Context, entries []dto.PolygonReorderEntry) error
	FindActivityPage(ctx context.Context, page, limit int, f repository.PolygonActivityFilters) (*repository.PolygonActivityPage, error)
}

type polygonWeighingStore interface {
	GetPolygonStats(ctx context.Context, todayStartUTC time.Time) (map[int64]repository.PolygonWeighingStats, error)
	GetSinglePolygonStats(ctx context.Context, polygonID int64, todayStartUTC time.Time) (repository.PolygonWeighingStats, error)
	FindByID(ctx context.Context, id int64) (*repository.WeighingRow, error)
	FindPage(ctx context.Context, page, limit int, f repository.WeighingFilters) (*repository.WeighingPage, error)
	Update(ctx context.Context, id int64, plate string, vehicleID *int64, weightKg int) (*repository.WeighingRow, error)
	Delete(ctx context.Context, id int64) (*string, error)
}

type polygonVehicleMatcher interface {
	FindIDByNormalizedPlate(ctx context.Context, normalizedPlate string) (*int64, error)
}

type PolygonService struct {
	polygonRepo     polygonStore
	weighingRepo    polygonWeighingStore
	vehicleRepo     polygonVehicleMatcher
	photoStorage    WeighingPhotoStorage
	weighGateAPIKey string
	clock           helper.Clock
}

func NewPolygonService(
	polygonRepo polygonStore,
	weighingRepo polygonWeighingStore,
	vehicleRepo polygonVehicleMatcher,
	photoStorage WeighingPhotoStorage,
	weighGateAPIKey string,
	clock helper.Clock,
) *PolygonService {
	return &PolygonService{
		polygonRepo:     polygonRepo,
		weighingRepo:    weighingRepo,
		vehicleRepo:     vehicleRepo,
		photoStorage:    photoStorage,
		weighGateAPIKey: strings.TrimSpace(weighGateAPIKey),
		clock:           clock,
	}
}

func (s *PolygonService) List(ctx context.Context, isAdmin bool) (*dto.PolygonsListResponse, error) {
	polygons, err := s.polygonRepo.FindAll(ctx)
	if err != nil {
		return nil, err
	}

	now := s.clock.Now()
	todayStart := helper.TodayStartUTC(now)
	stats, err := s.weighingRepo.GetPolygonStats(ctx, todayStart)
	if err != nil {
		return nil, err
	}

	items := make([]dto.PolygonItem, 0, len(polygons))
	for _, p := range polygons {
		items = append(items, presentPolygon(p, stats[p.ID], now))
	}

	password := ""
	if isAdmin {
		password = s.weighGateAPIKey
	}

	return &dto.PolygonsListResponse{
		Items:             items,
		WeighGatePassword: password,
	}, nil
}

func (s *PolygonService) Create(ctx context.Context, body map[string]any) (*dto.PolygonItem, error) {
	rawName, ok := body["name"].(string)
	if !ok {
		return nil, dto.BadRequest(dto.ErrPolygonNameRequired)
	}
	name := helper.TruncateRunes(strings.TrimSpace(rawName), 255)
	if name == "" {
		return nil, dto.BadRequest(dto.ErrPolygonNameRequired)
	}

	lat, ok := helper.ParseGPSCoord(body["gps_lat"])
	if !ok {
		return nil, dto.BadRequest(dto.ErrPolygonInvalidCoordinates)
	}
	lng, ok := helper.ParseGPSCoord(body["gps_lng"])
	if !ok {
		return nil, dto.BadRequest(dto.ErrPolygonInvalidCoordinates)
	}
	if !helper.ValidateGPSPair(lat, lng) {
		return nil, dto.BadRequest(dto.ErrPolygonInvalidCoordinates)
	}

	isActive := true
	if rawActive, exists := body["is_active"]; exists {
		isActive = helper.ParseBoolFlexible(rawActive, true)
	}

	p := &repository.Polygon{
		Name:         name,
		GpsLat:       lat,
		GpsLng:       lng,
		ContactName:  optionalTrimmedString(body["contact_name"], 255),
		ContactPhone: optionalTrimmedString(body["contact_phone"], 64),
		IsActive:     isActive,
	}

	created, err := s.polygonRepo.Create(ctx, p)
	if errors.Is(err, repository.ErrUniqueViolation) {
		return nil, dto.Conflict(dto.ErrPolygonNameExists)
	}
	if err != nil {
		return nil, err
	}

	item := presentPolygon(*created, repository.PolygonWeighingStats{}, s.clock.Now())
	return &item, nil
}

func (s *PolygonService) Update(ctx context.Context, id int64, body map[string]any) (*dto.PolygonItem, error) {
	if id <= 0 {
		return nil, dto.NotFound(dto.ErrPolygonNotFound)
	}
	existing, err := s.polygonRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, dto.NotFound(dto.ErrPolygonNotFound)
	}
	if len(body) == 0 {
		return nil, dto.BadRequest(dto.ErrUpdateFieldsRequired)
	}

	if rawName, exists := body["name"]; exists {
		str, ok := rawName.(string)
		if !ok {
			return nil, dto.BadRequest(dto.ErrPolygonNameRequired)
		}
		name := helper.TruncateRunes(strings.TrimSpace(str), 255)
		if name == "" {
			return nil, dto.BadRequest(dto.ErrPolygonNameRequired)
		}
		existing.Name = name
	}

	if rawLat, exists := body["gps_lat"]; exists {
		lat, ok := helper.ParseGPSCoord(rawLat)
		if !ok {
			return nil, dto.BadRequest(dto.ErrPolygonInvalidCoordinates)
		}
		existing.GpsLat = lat
	}

	if rawLng, exists := body["gps_lng"]; exists {
		lng, ok := helper.ParseGPSCoord(rawLng)
		if !ok {
			return nil, dto.BadRequest(dto.ErrPolygonInvalidCoordinates)
		}
		existing.GpsLng = lng
	}

	if !helper.ValidateGPSPair(existing.GpsLat, existing.GpsLng) {
		return nil, dto.BadRequest(dto.ErrPolygonInvalidCoordinates)
	}

	if rawContact, exists := body["contact_name"]; exists {
		existing.ContactName = optionalTrimmedString(rawContact, 255)
	}
	if rawPhone, exists := body["contact_phone"]; exists {
		existing.ContactPhone = optionalTrimmedString(rawPhone, 64)
	}
	if rawActive, exists := body["is_active"]; exists {
		existing.IsActive = helper.ParseBoolFlexible(rawActive, existing.IsActive)
	}

	updated, err := s.polygonRepo.Update(ctx, existing)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, dto.NotFound(dto.ErrPolygonNotFound)
	}
	if errors.Is(err, repository.ErrUniqueViolation) {
		return nil, dto.Conflict(dto.ErrPolygonNameExists)
	}
	if err != nil {
		return nil, err
	}

	now := s.clock.Now()
	st, err := s.weighingRepo.GetSinglePolygonStats(ctx, updated.ID, helper.TodayStartUTC(now))
	if err != nil {
		return nil, err
	}

	item := presentPolygon(*updated, st, now)
	return &item, nil
}

func (s *PolygonService) Reorder(ctx context.Context, body map[string]any) error {
	rawOrder, ok := body["order"].([]any)
	if !ok || len(rawOrder) == 0 {
		return dto.BadRequest(dto.ErrPolygonReorderInvalid)
	}

	entries := make([]dto.PolygonReorderEntry, 0, len(rawOrder))
	seen := make(map[int64]struct{}, len(rawOrder))

	for _, rawEntry := range rawOrder {
		entryMap, ok := rawEntry.(map[string]any)
		if !ok {
			return dto.BadRequest(dto.ErrPolygonReorderInvalid)
		}
		id, ok := helper.ParsePositiveInt64(entryMap["id"])
		if !ok {
			return dto.BadRequest(dto.ErrPolygonReorderInvalid)
		}
		if _, dup := seen[id]; dup {
			return dto.BadRequest(dto.ErrPolygonReorderInvalid)
		}
		pos, ok := helper.ParseNonNegativeInt(entryMap["position"])
		if !ok {
			return dto.BadRequest(dto.ErrPolygonReorderInvalid)
		}
		seen[id] = struct{}{}
		entries = append(entries, dto.PolygonReorderEntry{ID: id, Position: pos})
	}

	return s.polygonRepo.Reorder(ctx, entries)
}

func (s *PolygonService) ListWeighings(
	ctx context.Context,
	page, pageSize int,
	polygonIDRaw, dateFromRaw, dateToRaw, plateRaw, hasVehicleRaw string,
) (*dto.WeighingsListResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	var filters repository.WeighingFilters
	if id, ok := helper.ParsePositiveInt64(strings.TrimSpace(polygonIDRaw)); ok {
		filters.PolygonID = &id
	}

	if sFrom := strings.TrimSpace(dateFromRaw); sFrom != "" {
		parsed, ok := helper.ParseStrictDate(sFrom, time.UTC)
		if !ok {
			return nil, dto.BadRequest(dto.ErrWeighingInvalidDate)
		}
		utc := parsed.UTC()
		filters.DateFromUTC = &utc
	}

	if sTo := strings.TrimSpace(dateToRaw); sTo != "" {
		parsed, ok := helper.ParseStrictDate(sTo, time.UTC)
		if !ok {
			return nil, dto.BadRequest(dto.ErrWeighingInvalidDate)
		}
		nextDayUTC := parsed.AddDate(0, 0, 1).UTC()
		filters.DateToExclusiveUTC = &nextDayUTC
	}

	switch strings.ToLower(strings.TrimSpace(hasVehicleRaw)) {
	case "1", "true":
		b := true
		filters.HasVehicle = &b
	case "0", "false":
		b := false
		filters.HasVehicle = &b
	}

	filters.Plate = strings.TrimSpace(plateRaw)

	res, err := s.weighingRepo.FindPage(ctx, page, pageSize, filters)
	if err != nil {
		return nil, err
	}

	items := make([]dto.WeighingItem, 0, len(res.Items))
	for _, row := range res.Items {
		items = append(items, presentWeighing(row))
	}

	return &dto.WeighingsListResponse{
		Items: items,
		Summary: dto.WeighingSummary{
			TotalCount:    res.Total,
			TotalWeightKg: res.TotalWeightKg,
		},
		Pagination: dto.Pagination{
			CurrentPage:  res.Page,
			TotalPages:   res.TotalPages,
			TotalItems:   res.Total,
			ItemsPerPage: res.Limit,
		},
	}, nil
}

func (s *PolygonService) UpdateWeighing(ctx context.Context, id int64, body map[string]any) (*dto.WeighingItem, error) {
	if id <= 0 {
		return nil, dto.NotFound(dto.ErrWeighingNotFound)
	}
	existing, err := s.weighingRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, dto.NotFound(dto.ErrWeighingNotFound)
	}
	if len(body) == 0 {
		return nil, dto.BadRequest(dto.ErrUpdateFieldsRequired)
	}

	plate := existing.Plate
	vehicleID := existing.VehicleID
	weightKg := existing.WeightKg
	plateChanged := false

	if rawPlate, exists := body["plate"]; exists {
		str, ok := rawPlate.(string)
		if !ok {
			return nil, dto.BadRequest(dto.ErrWeighingInvalidPlate)
		}
		normalized := helper.NormalizeLicenseNumber(str)
		if normalized == "" || utf8.RuneCountInString(normalized) > 64 {
			return nil, dto.BadRequest(dto.ErrWeighingInvalidPlate)
		}
		plate = normalized
		plateChanged = true
	}

	if rawWeight, exists := body["weight_kg"]; exists {
		w, ok := helper.ParseExactInt(rawWeight)
		if !ok || w <= 0 || w > maxWeighingWeightKg {
			return nil, dto.BadRequest(dto.ErrWeighingInvalidWeight)
		}
		weightKg = w
	}

	if plateChanged && s.vehicleRepo != nil {
		matchedID, err := s.vehicleRepo.FindIDByNormalizedPlate(ctx, plate)
		if err != nil {
			return nil, err
		}
		vehicleID = matchedID
	}

	updated, err := s.weighingRepo.Update(ctx, id, plate, vehicleID, weightKg)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, dto.NotFound(dto.ErrWeighingNotFound)
	}
	if errors.Is(err, repository.ErrUniqueViolation) {
		return nil, dto.Conflict(dto.ErrWeighingDuplicate)
	}
	if err != nil {
		return nil, err
	}

	item := presentWeighing(*updated)
	return &item, nil
}

func presentWeighing(row repository.WeighingRow) dto.WeighingItem {
	var vehicleRef *dto.WeighingVehicleRef
	if row.VehicleID != nil {
		license := ""
		if row.VehicleLicenseNumber != nil {
			license = *row.VehicleLicenseNumber
		}
		status := ""
		if row.VehicleStatus != nil {
			status = *row.VehicleStatus
		}
		vehicleRef = &dto.WeighingVehicleRef{
			ID:            *row.VehicleID,
			LicenseNumber: license,
			Model:         row.VehicleModel,
			Type:          row.VehicleType,
			Volume:        row.VehicleVolume,
			NetWeight:     row.VehicleNetWeight,
			Status:        status,
		}
	}

	weighedAt := row.WeighedAt
	createdAt := row.CreatedAt
	return dto.WeighingItem{
		ID: row.ID,
		Polygon: &dto.PolygonRef{
			ID:   row.PolygonID,
			Name: row.PolygonName,
		},
		Vehicle:   vehicleRef,
		Plate:     row.Plate,
		WeightKg:  row.WeightKg,
		HasPhoto:  row.PhotoKey != nil && strings.TrimSpace(*row.PhotoKey) != "",
		WeighedAt: helper.FormatUTCTime(&weighedAt),
		CreatedAt: helper.FormatUTCTime(&createdAt),
	}
}

func (s *PolygonService) GetWeighingPhoto(ctx context.Context, id int64) (io.ReadCloser, int64, string, error) {
	if id <= 0 {
		return nil, 0, "", dto.NotFound(dto.ErrWeighingPhotoNotFound)
	}
	row, err := s.weighingRepo.FindByID(ctx, id)
	if err != nil {
		return nil, 0, "", err
	}
	if row == nil || row.PhotoKey == nil || strings.TrimSpace(*row.PhotoKey) == "" || s.photoStorage == nil {
		return nil, 0, "", dto.NotFound(dto.ErrWeighingPhotoNotFound)
	}
	reader, size, contentType, err := s.photoStorage.GetPhoto(ctx, *row.PhotoKey)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, 0, "", dto.NotFound(dto.ErrWeighingPhotoNotFound)
	}
	if err != nil {
		return nil, 0, "", err
	}
	return reader, size, contentType, nil
}

func (s *PolygonService) DeleteWeighing(ctx context.Context, id int64) error {
	if id <= 0 {
		return dto.NotFound(dto.ErrWeighingNotFound)
	}
	photoKey, err := s.weighingRepo.Delete(ctx, id)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return dto.NotFound(dto.ErrWeighingNotFound)
		}
		return err
	}
	if photoKey != nil && strings.TrimSpace(*photoKey) != "" && s.photoStorage != nil {
		if delErr := s.photoStorage.DeletePhoto(ctx, *photoKey); delErr != nil {
			slog.Warn("Не удалось удалить фото взвешивания из MinIO", "weighing_id", id, "photo_key", *photoKey, "error", delErr)
		}
	}
	return nil
}

func (s *PolygonService) ListActivity(
	ctx context.Context,
	page, pageSize int,
	polygonIDRaw, scaleStatusRaw, cameraStatusRaw, dateFromRaw, dateToRaw string,
) (*dto.PolygonActivityListResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	var filters repository.PolygonActivityFilters
	if id, ok := helper.ParsePositiveInt64(strings.TrimSpace(polygonIDRaw)); ok {
		filters.PolygonID = &id
	}

	switch strings.ToLower(strings.TrimSpace(scaleStatusRaw)) {
	case dto.ScaleStatusOK, dto.ScaleStatusMalfunction, dto.ScaleStatusOffline:
		filters.ScaleStatus = strings.ToLower(strings.TrimSpace(scaleStatusRaw))
	}

	switch strings.ToLower(strings.TrimSpace(cameraStatusRaw)) {
	case dto.CameraStatusOK, dto.CameraStatusOffline:
		filters.CameraStatus = strings.ToLower(strings.TrimSpace(cameraStatusRaw))
	}

	if sFrom := strings.TrimSpace(dateFromRaw); sFrom != "" {
		parsed, ok := helper.ParseStrictDate(sFrom, time.UTC)
		if !ok {
			return nil, dto.BadRequest(dto.ErrWeighingInvalidDate)
		}
		utc := parsed.UTC()
		filters.DateFromUTC = &utc
	}

	if sTo := strings.TrimSpace(dateToRaw); sTo != "" {
		parsed, ok := helper.ParseStrictDate(sTo, time.UTC)
		if !ok {
			return nil, dto.BadRequest(dto.ErrWeighingInvalidDate)
		}
		nextDayUTC := parsed.AddDate(0, 0, 1).UTC()
		filters.DateToExclusiveUTC = &nextDayUTC
	}

	res, err := s.polygonRepo.FindActivityPage(ctx, page, pageSize, filters)
	if err != nil {
		return nil, err
	}

	items := make([]dto.PolygonActivityItem, 0, len(res.Items))
	for _, row := range res.Items {
		createdAt := row.CreatedAt
		items = append(items, dto.PolygonActivityItem{
			ID: row.ID,
			Polygon: &dto.PolygonRef{
				ID:   row.PolygonID,
				Name: row.PolygonName,
			},
			ScaleStatus:  row.ScaleStatus,
			CameraStatus: row.CameraStatus,
			ScaleZeroKg:  row.ScaleZeroKg,
			CreatedAt:    helper.FormatUTCTime(&createdAt),
		})
	}

	return &dto.PolygonActivityListResponse{
		Items: items,
		Pagination: dto.Pagination{
			CurrentPage:  res.Page,
			TotalPages:   res.TotalPages,
			TotalItems:   res.Total,
			ItemsPerPage: res.Limit,
		},
	}, nil
}

func presentPolygon(p repository.Polygon, st repository.PolygonWeighingStats, now time.Time) dto.PolygonItem {
	isFresh := p.WeighGateLastSeenAt != nil && now.Sub(*p.WeighGateLastSeenAt) <= WeighGateOnlineTimeout
	isOnline := p.WeighGateOnline && isFresh

	camConnected := isOnline && p.WeighGateCameraStatus != nil && *p.WeighGateCameraStatus == dto.CameraStatusOK
	scaleMalfunction := isOnline && p.WeighGateScaleStatus != nil && *p.WeighGateScaleStatus == dto.ScaleStatusMalfunction
	scaleConnected := isOnline && p.WeighGateScaleStatus != nil &&
		(*p.WeighGateScaleStatus == dto.ScaleStatusOK || *p.WeighGateScaleStatus == dto.ScaleStatusMalfunction)

	var scaleZeroKg *int
	if scaleMalfunction && p.WeighGateScaleZeroKg != nil {
		v := *p.WeighGateScaleZeroKg
		scaleZeroKg = &v
	}

	return dto.PolygonItem{
		ID:                        p.ID,
		Name:                      p.Name,
		GpsLat:                    p.GpsLat,
		GpsLng:                    p.GpsLng,
		ContactName:               p.ContactName,
		ContactPhone:              p.ContactPhone,
		IsActive:                  p.IsActive,
		SortOrder:                 p.SortOrder,
		TodayWeighingsCount:       st.TodayCount,
		TotalWeighingsCount:       st.TotalCount,
		LastWeighedAt:             helper.FormatUTCTime(st.LastWeighedAt),
		WeighGateOnline:           isOnline,
		WeighGateCameraConnected:  camConnected,
		WeighGateScaleConnected:   scaleConnected,
		WeighGateScaleMalfunction: scaleMalfunction,
		WeighGateScaleZeroKg:      scaleZeroKg,
		WeighGateLastSeenAt:       helper.FormatUTCTime(p.WeighGateLastSeenAt),
	}
}

func optionalTrimmedString(raw any, maxRunes int) *string {
	str, ok := raw.(string)
	if !ok {
		return nil
	}
	trimmed := strings.TrimSpace(str)
	if trimmed == "" {
		return nil
	}
	trimmed = helper.TruncateRunes(trimmed, maxRunes)
	return &trimmed
}
