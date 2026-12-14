package service

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"

	"go_tko_service/internal/client"
	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

type organizationStore interface {
	FindAll(ctx context.Context) ([]repository.Organization, error)
	FindByID(ctx context.Context, id int64) (*repository.Organization, error)
	Create(ctx context.Context, org *repository.Organization) (*repository.Organization, error)
	Update(ctx context.Context, org *repository.Organization) (*repository.Organization, error)
	Delete(ctx context.Context, id int64) error
}

type OrganizationService struct {
	orgRepo   organizationStore
	dirClient client.DirectoryClient
	clock     helper.Clock
}

func NewOrganizationService(
	orgRepo organizationStore,
	dirClient client.DirectoryClient,
	clock helper.Clock,
) *OrganizationService {
	return &OrganizationService{
		orgRepo:   orgRepo,
		dirClient: dirClient,
		clock:     clock,
	}
}

func (s *OrganizationService) List(ctx context.Context) (*dto.TkoOrganizationsListResponse, error) {
	orgs, err := s.orgRepo.FindAll(ctx)
	if err != nil {
		return nil, err
	}

	items := make([]dto.TkoOrganizationItem, 0, len(orgs))
	for _, o := range orgs {
		items = append(items, presentOrganization(o))
	}

	return &dto.TkoOrganizationsListResponse{Items: items}, nil
}

func (s *OrganizationService) Create(ctx context.Context, body map[string]any) (*dto.TkoOrganizationItem, error) {
	rawName, ok := body["name"].(string)
	if !ok {
		return nil, dto.BadRequest(dto.ErrTkoOrganizationNameRequired)
	}
	name := helper.TruncateRunes(strings.TrimSpace(rawName), 255)
	if name == "" {
		return nil, dto.BadRequest(dto.ErrTkoOrganizationNameRequired)
	}

	inn, ok := parseOptionalINN(body["inn"])
	if !ok {
		return nil, dto.BadRequest(dto.ErrTkoOrganizationInvalidINN)
	}

	phone := optionalTrimmedString(body["phone"], 100)

	isActive := true
	if rawActive, exists := body["is_active"]; exists {
		isActive = helper.ParseBoolFlexible(rawActive, true)
	}

	var dskOrgID *int64
	if rawDsk, exists := body["dsk_org_id"]; exists && !isEmptyOrNil(rawDsk) {
		parsedID, ok := helper.ParsePositiveInt64(rawDsk)
		if !ok || parsedID > math.MaxInt32 {
			return nil, dto.BadRequest(dto.ErrOrganizationNotFound)
		}
		if err := s.validateDskOrg(ctx, parsedID); err != nil {
			return nil, err
		}
		dskOrgID = &parsedID
	}

	now := s.clock.Now()
	created, err := s.orgRepo.Create(ctx, &repository.Organization{
		Name:      name,
		DskOrgID:  dskOrgID,
		INN:       inn,
		Phone:     phone,
		IsActive:  isActive,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if errors.Is(err, repository.ErrOrgNameExists) {
		return nil, dto.Conflict(dto.ErrTkoOrganizationNameExists)
	}
	if errors.Is(err, repository.ErrOrgDskIDExists) {
		return nil, dto.Conflict(dto.ErrTkoOrganizationDskIDExists)
	}
	if err != nil {
		return nil, err
	}

	item := presentOrganization(*created)
	return &item, nil
}

func (s *OrganizationService) Update(ctx context.Context, id int64, body map[string]any) (*dto.TkoOrganizationItem, error) {
	if id <= 0 {
		return nil, dto.NotFound(dto.ErrOrganizationNotFound)
	}
	existing, err := s.orgRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, dto.NotFound(dto.ErrOrganizationNotFound)
	}
	if len(body) == 0 {
		return nil, dto.BadRequest(dto.ErrUpdateFieldsRequired)
	}

	if rawName, exists := body["name"]; exists {
		str, ok := rawName.(string)
		if !ok {
			return nil, dto.BadRequest(dto.ErrTkoOrganizationNameRequired)
		}
		name := helper.TruncateRunes(strings.TrimSpace(str), 255)
		if name == "" {
			return nil, dto.BadRequest(dto.ErrTkoOrganizationNameRequired)
		}
		existing.Name = name
	}

	if rawINN, exists := body["inn"]; exists {
		inn, ok := parseOptionalINN(rawINN)
		if !ok {
			return nil, dto.BadRequest(dto.ErrTkoOrganizationInvalidINN)
		}
		existing.INN = inn
	}

	if rawPhone, exists := body["phone"]; exists {
		existing.Phone = optionalTrimmedString(rawPhone, 100)
	}

	if rawActive, exists := body["is_active"]; exists {
		existing.IsActive = helper.ParseBoolFlexible(rawActive, existing.IsActive)
	}

	if rawDsk, exists := body["dsk_org_id"]; exists {
		if isEmptyOrNil(rawDsk) {
			existing.DskOrgID = nil
		} else {
			parsedID, ok := helper.ParsePositiveInt64(rawDsk)
			if !ok || parsedID > math.MaxInt32 {
				return nil, dto.BadRequest(dto.ErrOrganizationNotFound)
			}
			unchanged := existing.DskOrgID != nil && *existing.DskOrgID == parsedID
			if !unchanged {
				if err := s.validateDskOrg(ctx, parsedID); err != nil {
					return nil, err
				}
			}
			existing.DskOrgID = &parsedID
		}
	}

	existing.UpdatedAt = s.clock.Now()

	updated, err := s.orgRepo.Update(ctx, existing)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, dto.NotFound(dto.ErrOrganizationNotFound)
	}
	if errors.Is(err, repository.ErrOrgNameExists) {
		return nil, dto.Conflict(dto.ErrTkoOrganizationNameExists)
	}
	if errors.Is(err, repository.ErrOrgDskIDExists) {
		return nil, dto.Conflict(dto.ErrTkoOrganizationDskIDExists)
	}
	if err != nil {
		return nil, err
	}

	item := presentOrganization(*updated)
	return &item, nil
}

func (s *OrganizationService) Delete(ctx context.Context, id int64) error {
	if id <= 0 {
		return dto.NotFound(dto.ErrOrganizationNotFound)
	}
	err := s.orgRepo.Delete(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return dto.NotFound(dto.ErrOrganizationNotFound)
	}
	if errors.Is(err, repository.ErrOrgHasVehicles) {
		return dto.Conflict(dto.ErrTkoOrganizationHasVehicles)
	}
	return err
}

func (s *OrganizationService) validateDskOrg(ctx context.Context, dskOrgID int64) error {
	if dskOrgID <= 0 || dskOrgID > math.MaxInt32 {
		return dto.BadRequest(dto.ErrOrganizationNotFound)
	}
	if s.dirClient == nil {
		slog.Warn("directory_service не настроен при проверке dsk_org_id, пропускаем валидацию", "dsk_org_id", dskOrgID)
		return nil
	}
	orgs, err := s.dirClient.GetOrganizationsByIDs(ctx, []int64{dskOrgID})
	if err != nil {
		slog.Warn("directory_service недоступен при проверке dsk_org_id, пропускаем валидацию", "dsk_org_id", dskOrgID, "error", err)
		return nil
	}
	org, found := orgs[dskOrgID]
	if !found || org.Deleted {
		return dto.NotFound(dto.ErrOrganizationNotFound)
	}
	if org.ParentID != nil {
		return dto.Unprocessable(dto.ErrTkoOrganizationDskNotRoot)
	}
	return nil
}

func parseOptionalINN(raw any) (*string, bool) {
	if raw == nil {
		return nil, true
	}
	str, ok := raw.(string)
	if !ok {
		return nil, false
	}
	trimmed := strings.TrimSpace(str)
	if trimmed == "" {
		return nil, true
	}
	if len(trimmed) != 10 && len(trimmed) != 12 {
		return nil, false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < '0' || trimmed[i] > '9' {
			return nil, false
		}
	}
	return &trimmed, true
}

func presentOrganization(o repository.Organization) dto.TkoOrganizationItem {
	createdAt := o.CreatedAt
	updatedAt := o.UpdatedAt
	return dto.TkoOrganizationItem{
		ID:            o.ID,
		Name:          o.Name,
		DskOrgID:      o.DskOrgID,
		INN:           o.INN,
		Phone:         o.Phone,
		IsActive:      o.IsActive,
		VehiclesCount: o.VehiclesCount,
		CreatedAt:     helper.FormatUTCTime(&createdAt),
		UpdatedAt:     helper.FormatUTCTime(&updatedAt),
	}
}
