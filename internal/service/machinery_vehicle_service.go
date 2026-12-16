package service

import (
	"context"
	"errors"
	"strings"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

type machineryVehicleStore interface {
	FindAll(ctx context.Context) ([]repository.MachineryVehicle, error)
	FindByID(ctx context.Context, id int64) (*repository.MachineryVehicle, error)
	FindByIDs(ctx context.Context, ids []int64) (map[int64]repository.MachineryVehicle, error)
	Create(ctx context.Context, v *repository.MachineryVehicle) (*repository.MachineryVehicle, error)
	Update(ctx context.Context, v *repository.MachineryVehicle, syncDefaultPolygons bool) (*repository.MachineryVehicle, error)
	SetPolygonDefaults(ctx context.Context, polygonID int64, vehicleIDs []int64) error
	Delete(ctx context.Context, id int64) error
}

type machineryPolygonLookup interface {
	FindByID(ctx context.Context, id int64) (*repository.Polygon, error)
	CountByIDs(ctx context.Context, ids []int64) (int, error)
}

type MachineryVehicleService struct {
	repo        machineryVehicleStore
	polygonRepo machineryPolygonLookup
	clock       helper.Clock
}

func NewMachineryVehicleService(
	repo machineryVehicleStore,
	polygonRepo machineryPolygonLookup,
	clock helper.Clock,
) *MachineryVehicleService {
	return &MachineryVehicleService{
		repo:        repo,
		polygonRepo: polygonRepo,
		clock:       clock,
	}
}

func (s *MachineryVehicleService) List(ctx context.Context) (*dto.TkoMachineryVehiclesListResponse, error) {
	items, err := s.repo.FindAll(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]dto.TkoMachineryVehicleItem, 0, len(items))
	for _, v := range items {
		out = append(out, presentMachineryVehicle(v))
	}
	return &dto.TkoMachineryVehiclesListResponse{Items: out}, nil
}

func (s *MachineryVehicleService) Create(ctx context.Context, body map[string]any) (*dto.TkoMachineryVehicleItem, error) {
	rawName, ok := body["name"].(string)
	if !ok {
		return nil, dto.BadRequest(dto.ErrMachineryVehicleNameRequired)
	}
	name := helper.TruncateRunes(strings.TrimSpace(rawName), 255)
	if name == "" {
		return nil, dto.BadRequest(dto.ErrMachineryVehicleNameRequired)
	}

	isActive := true
	if rawActive, exists := body["is_active"]; exists {
		isActive = helper.ParseBoolFlexible(rawActive, true)
	}

	sortOrder := 0
	if rawSort, exists := body["sort_order"]; exists && !isEmptyOrNil(rawSort) {
		parsed, ok := helper.ParseExactInt(rawSort)
		if !ok {
			return nil, dto.BadRequest(dto.ErrMachineryVehicleInvalidSort)
		}
		sortOrder = parsed
	}

	var defaultPolygonIDs []int64
	if rawPolys, exists := body["default_polygon_ids"]; exists && rawPolys != nil {
		ids, ok := parseUniquePositiveIDs(rawPolys)
		if !ok {
			return nil, dto.BadRequest(dto.ErrVehicleInvalidPolygons)
		}
		if err := s.validatePolygonIDs(ctx, ids); err != nil {
			return nil, err
		}
		defaultPolygonIDs = ids
	}

	now := s.clock.Now()
	created, err := s.repo.Create(ctx, &repository.MachineryVehicle{
		Name:              name,
		IsActive:          isActive,
		SortOrder:         sortOrder,
		DefaultPolygonIDs: defaultPolygonIDs,
		CreatedAt:         now,
		UpdatedAt:         now,
	})
	if errors.Is(err, repository.ErrMachineryVehicleNameExists) {
		return nil, dto.Conflict(dto.ErrMachineryVehicleNameExists)
	}
	if err != nil {
		return nil, err
	}

	item := presentMachineryVehicle(*created)
	return &item, nil
}

func (s *MachineryVehicleService) Update(ctx context.Context, id int64, body map[string]any) (*dto.TkoMachineryVehicleItem, error) {
	if id <= 0 {
		return nil, dto.NotFound(dto.ErrMachineryVehicleNotFound)
	}
	existing, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, dto.NotFound(dto.ErrMachineryVehicleNotFound)
	}
	if len(body) == 0 {
		return nil, dto.BadRequest(dto.ErrUpdateFieldsRequired)
	}

	if rawName, exists := body["name"]; exists {
		str, ok := rawName.(string)
		if !ok {
			return nil, dto.BadRequest(dto.ErrMachineryVehicleNameRequired)
		}
		name := helper.TruncateRunes(strings.TrimSpace(str), 255)
		if name == "" {
			return nil, dto.BadRequest(dto.ErrMachineryVehicleNameRequired)
		}
		existing.Name = name
	}

	if rawActive, exists := body["is_active"]; exists {
		existing.IsActive = helper.ParseBoolFlexible(rawActive, existing.IsActive)
	}

	if rawSort, exists := body["sort_order"]; exists {
		if isEmptyOrNil(rawSort) {
			existing.SortOrder = 0
		} else {
			parsed, ok := helper.ParseExactInt(rawSort)
			if !ok {
				return nil, dto.BadRequest(dto.ErrMachineryVehicleInvalidSort)
			}
			existing.SortOrder = parsed
		}
	}

	syncDefaults := false
	if rawPolys, exists := body["default_polygon_ids"]; exists {
		syncDefaults = true
		if rawPolys == nil {
			existing.DefaultPolygonIDs = []int64{}
		} else {
			ids, ok := parseUniquePositiveIDs(rawPolys)
			if !ok {
				return nil, dto.BadRequest(dto.ErrVehicleInvalidPolygons)
			}
			if err := s.validatePolygonIDs(ctx, ids); err != nil {
				return nil, err
			}
			existing.DefaultPolygonIDs = ids
		}
	}

	existing.UpdatedAt = s.clock.Now()

	updated, err := s.repo.Update(ctx, existing, syncDefaults)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, dto.NotFound(dto.ErrMachineryVehicleNotFound)
	}
	if errors.Is(err, repository.ErrMachineryVehicleNameExists) {
		return nil, dto.Conflict(dto.ErrMachineryVehicleNameExists)
	}
	if err != nil {
		return nil, err
	}

	item := presentMachineryVehicle(*updated)
	return &item, nil
}

func (s *MachineryVehicleService) SetPolygonDefaults(ctx context.Context, polygonID int64, body map[string]any) error {
	if polygonID <= 0 {
		return dto.NotFound(dto.ErrPolygonNotFound)
	}
	if s.polygonRepo != nil {
		poly, err := s.polygonRepo.FindByID(ctx, polygonID)
		if err != nil {
			return err
		}
		if poly == nil {
			return dto.NotFound(dto.ErrPolygonNotFound)
		}
	}

	rawIDs, exists := body["vehicle_ids"]
	if !exists || rawIDs == nil {
		return dto.BadRequest(dto.ErrTkoInvalidMachineryVehicle)
	}
	vehicleIDs, ok := parseUniquePositiveIDs(rawIDs)
	if !ok {
		return dto.BadRequest(dto.ErrTkoInvalidMachineryVehicle)
	}

	if len(vehicleIDs) > 0 {
		found, err := s.repo.FindByIDs(ctx, vehicleIDs)
		if err != nil {
			return err
		}
		if len(found) != len(vehicleIDs) {
			return dto.BadRequest(dto.ErrTkoInvalidMachineryVehicle)
		}
	}

	return s.repo.SetPolygonDefaults(ctx, polygonID, vehicleIDs)
}

func (s *MachineryVehicleService) Delete(ctx context.Context, id int64) error {
	if id <= 0 {
		return dto.NotFound(dto.ErrMachineryVehicleNotFound)
	}
	err := s.repo.Delete(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return dto.NotFound(dto.ErrMachineryVehicleNotFound)
	}
	if errors.Is(err, repository.ErrMachineryVehicleHasWorks) {
		return dto.Conflict(dto.ErrMachineryVehicleHasWorks)
	}
	return err
}

func (s *MachineryVehicleService) validatePolygonIDs(ctx context.Context, ids []int64) error {
	if len(ids) == 0 || s.polygonRepo == nil {
		return nil
	}
	count, err := s.polygonRepo.CountByIDs(ctx, ids)
	if err != nil {
		return err
	}
	if count != len(ids) {
		return dto.BadRequest(dto.ErrVehicleInvalidPolygons)
	}
	return nil
}

func parseUniquePositiveIDs(raw any) ([]int64, bool) {
	slice, ok := raw.([]any)
	if !ok {
		return nil, false
	}
	out := make([]int64, 0, len(slice))
	seen := make(map[int64]struct{}, len(slice))
	for _, el := range slice {
		id, okID := helper.ParsePositiveInt64(el)
		if !okID {
			return nil, false
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out, true
}

func presentMachineryVehicle(v repository.MachineryVehicle) dto.TkoMachineryVehicleItem {
	createdAt := v.CreatedAt
	updatedAt := v.UpdatedAt
	polyIDs := v.DefaultPolygonIDs
	if polyIDs == nil {
		polyIDs = []int64{}
	}
	return dto.TkoMachineryVehicleItem{
		ID:                v.ID,
		Name:              v.Name,
		IsActive:          v.IsActive,
		SortOrder:         v.SortOrder,
		DefaultPolygonIDs: polyIDs,
		WorksCount:        v.WorksCount,
		CreatedAt:         helper.FormatUTCTime(&createdAt),
		UpdatedAt:         helper.FormatUTCTime(&updatedAt),
	}
}
