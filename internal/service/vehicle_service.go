package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go_tko_service/internal/client"
	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

const vehicleImportLimit = 500

type vehicleStore interface {
	FindByID(ctx context.Context, id int64) (*repository.Vehicle, error)
	FindPage(ctx context.Context, page, limit int, f repository.VehicleFilters) (*repository.VehiclePage, error)
	Create(ctx context.Context, in repository.VehicleWriteInput) (*repository.Vehicle, error)
	Update(ctx context.Context, id int64, in repository.VehicleWriteInput) (*repository.Vehicle, error)
	Delete(ctx context.Context, id int64) error
	ImportBulk(ctx context.Context, plates []string, polygonIDs []int64, actorID int64, now time.Time) (int, int, error)
}

type vehiclePolygonLookup interface {
	FindAll(ctx context.Context) ([]repository.Polygon, error)
	CountByIDs(ctx context.Context, ids []int64) (int, error)
}

type vehicleOrganizationLookup interface {
	FindByID(ctx context.Context, id int64) (*repository.Organization, error)
}

type VehicleService struct {
	vehicleRepo vehicleStore
	polygonRepo vehiclePolygonLookup
	orgRepo     vehicleOrganizationLookup
	dirClient   client.DirectoryClient
	clock       helper.Clock
}

func NewVehicleService(
	vehicleRepo vehicleStore,
	polygonRepo vehiclePolygonLookup,
	orgRepo vehicleOrganizationLookup,
	dirClient client.DirectoryClient,
	clock helper.Clock,
) *VehicleService {
	return &VehicleService{
		vehicleRepo: vehicleRepo,
		polygonRepo: polygonRepo,
		orgRepo:     orgRepo,
		dirClient:   dirClient,
		clock:       clock,
	}
}

func (s *VehicleService) List(
	ctx context.Context,
	page, pageSize int,
	polygonIDRaw, orgIDRaw, statusRaw, searchRaw string,
) (*dto.VehiclesListResponse, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		pageSize = maxPageSize
	}

	status := strings.TrimSpace(statusRaw)
	if status != "" && !dto.IsValidVehicleStatus(status) {
		return nil, dto.BadRequest(dto.ErrVehicleInvalidStatus)
	}

	var filters repository.VehicleFilters
	if pid, ok := helper.ParsePositiveInt64(strings.TrimSpace(polygonIDRaw)); ok {
		filters.PolygonID = &pid
	}
	if oid, ok := helper.ParsePositiveInt64(strings.TrimSpace(orgIDRaw)); ok {
		filters.OrganizationID = &oid
	}
	filters.Status = status
	filters.Search = strings.TrimSpace(searchRaw)

	res, err := s.vehicleRepo.FindPage(ctx, page, pageSize, filters)
	if err != nil {
		return nil, err
	}

	items, err := s.presentVehicles(ctx, res.Items)
	if err != nil {
		return nil, err
	}

	return &dto.VehiclesListResponse{
		Items: items,
		Pagination: dto.Pagination{
			CurrentPage:  res.Page,
			TotalPages:   res.TotalPages,
			TotalItems:   res.Total,
			ItemsPerPage: res.Limit,
		},
	}, nil
}

func (s *VehicleService) Get(ctx context.Context, id int64) (*dto.VehicleItem, error) {
	if id <= 0 {
		return nil, dto.NotFound(dto.ErrVehicleNotFound)
	}
	v, err := s.vehicleRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, dto.NotFound(dto.ErrVehicleNotFound)
	}

	items, err := s.presentVehicles(ctx, []repository.Vehicle{*v})
	if err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (s *VehicleService) Create(ctx context.Context, body map[string]any, actorID int64) (*dto.VehicleItem, error) {
	in := repository.VehicleWriteInput{
		Status:         dto.VehicleStatusActive,
		PolygonIDs:     []int64{},
		UpdatePolygons: true,
		ActorID:        actorID,
		Now:            s.clock.Now(),
	}

	if err := s.applyBody(ctx, nil, &in, body, true); err != nil {
		return nil, err
	}

	created, err := s.vehicleRepo.Create(ctx, in)
	if errors.Is(err, repository.ErrUniqueViolation) {
		return nil, dto.Conflict(dto.ErrVehicleLicenseExists)
	}
	if errors.Is(err, repository.ErrForeignKeyViolation) {
		return nil, dto.BadRequest(dto.ErrOrganizationNotFound)
	}
	if err != nil {
		return nil, err
	}

	items, err := s.presentVehicles(ctx, []repository.Vehicle{*created})
	if err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (s *VehicleService) Update(ctx context.Context, id int64, body map[string]any, actorID int64) (*dto.VehicleItem, error) {
	if id <= 0 {
		return nil, dto.NotFound(dto.ErrVehicleNotFound)
	}
	existing, err := s.vehicleRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, dto.NotFound(dto.ErrVehicleNotFound)
	}
	if len(body) == 0 {
		return nil, dto.BadRequest(dto.ErrUpdateFieldsRequired)
	}

	in := repository.VehicleWriteInput{
		LicenseNumber:       existing.LicenseNumber,
		Model:               existing.Model,
		Type:                existing.Type,
		Volume:              floatPtrToNumericStr(existing.Volume),
		NetWeight:           floatPtrToNumericStr(existing.NetWeight),
		CompactionRatio:     floatPtrToNumericStr(existing.CompactionRatio),
		FuelConsumptionNorm: floatPtrToNumericStr(existing.FuelConsumptionNorm),
		PlannedWriteOff:     existing.PlannedWriteOff,
		OrganizationID:      existing.OrganizationID,
		DriverID:            existing.DriverID,
		Status:              existing.Status,
		PolygonIDs:          existing.PolygonIDs,
		UpdatePolygons:      false,
		ActorID:             actorID,
		Now:                 s.clock.Now(),
	}

	if err := s.applyBody(ctx, existing, &in, body, false); err != nil {
		return nil, err
	}

	updated, err := s.vehicleRepo.Update(ctx, id, in)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, dto.NotFound(dto.ErrVehicleNotFound)
	}
	if errors.Is(err, repository.ErrUniqueViolation) {
		return nil, dto.Conflict(dto.ErrVehicleLicenseExists)
	}
	if errors.Is(err, repository.ErrForeignKeyViolation) {
		return nil, dto.BadRequest(dto.ErrOrganizationNotFound)
	}
	if err != nil {
		return nil, err
	}

	items, err := s.presentVehicles(ctx, []repository.Vehicle{*updated})
	if err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (s *VehicleService) Delete(ctx context.Context, id int64) error {
	if id <= 0 {
		return dto.NotFound(dto.ErrVehicleNotFound)
	}
	if err := s.vehicleRepo.Delete(ctx, id); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return dto.NotFound(dto.ErrVehicleNotFound)
		}
		return err
	}
	return nil
}

// Import принимает либо JSON-массив строк ["А123ВС180", ...], либо объект {"plates": [...], "polygon_ids": [...]}.
func (s *VehicleService) Import(ctx context.Context, rawBody any, actorID int64) (*dto.VehiclesImportResponse, error) {
	var rawPlates []any
	var rawPolygonIDs any

	switch v := rawBody.(type) {
	case []any:
		rawPlates = v
		rawPolygonIDs = nil
	case map[string]any:
		platesSlice, ok := v["plates"].([]any)
		if !ok {
			return nil, dto.BadRequest(dto.ErrVehicleImportInvalid)
		}
		rawPlates = platesSlice
		rawPolygonIDs = v["polygon_ids"]
	default:
		return nil, dto.BadRequest(dto.ErrInvalidJSON)
	}

	if len(rawPlates) == 0 || len(rawPlates) > vehicleImportLimit {
		return nil, dto.BadRequest(dto.ErrVehicleImportInvalid)
	}

	polygonIDs, err := s.parseValidatedPolygonIDs(ctx, rawPolygonIDs)
	if err != nil {
		return nil, err
	}

	uniquePlates := make([]string, 0, len(rawPlates))
	seen := make(map[string]struct{}, len(rawPlates))
	invalid := 0
	intraBatchSkipped := 0

	for _, entry := range rawPlates {
		str, ok := entry.(string)
		if !ok {
			invalid++
			continue
		}
		normalized := helper.NormalizeLicenseNumber(str)
		if normalized == "" || utf8.RuneCountInString(normalized) > 64 {
			invalid++
			continue
		}
		if _, dup := seen[normalized]; dup {
			intraBatchSkipped++
			continue
		}
		seen[normalized] = struct{}{}
		uniquePlates = append(uniquePlates, normalized)
	}

	if len(uniquePlates) == 0 {
		return nil, dto.BadRequest(dto.ErrVehicleImportInvalid)
	}

	created, skipped, err := s.vehicleRepo.ImportBulk(ctx, uniquePlates, polygonIDs, actorID, s.clock.Now())
	if err != nil {
		return nil, err
	}

	return &dto.VehiclesImportResponse{
		Created: created,
		Skipped: skipped + intraBatchSkipped,
		Invalid: invalid,
		Total:   len(rawPlates),
	}, nil
}

func (s *VehicleService) applyBody(
	ctx context.Context,
	existing *repository.Vehicle,
	in *repository.VehicleWriteInput,
	body map[string]any,
	isCreate bool,
) error {
	if isCreate || hasKey(body, "license_number") {
		raw, ok := body["license_number"].(string)
		if !ok {
			return dto.BadRequest(dto.ErrVehicleLicenseRequired)
		}
		normalized := helper.NormalizeLicenseNumber(raw)
		if normalized == "" || utf8.RuneCountInString(normalized) > 64 {
			return dto.BadRequest(dto.ErrVehicleLicenseRequired)
		}
		in.LicenseNumber = normalized
	}

	if hasKey(body, "polygon_ids") {
		pids, err := s.parseValidatedPolygonIDs(ctx, body["polygon_ids"])
		if err != nil {
			return err
		}
		in.PolygonIDs = pids
		in.UpdatePolygons = true
	}

	if hasKey(body, "model") {
		in.Model = optionalTrimmedString(body["model"], 255)
	}

	if hasKey(body, "type") {
		in.Type = optionalTrimmedString(body["type"], 255)
	}

	if hasKey(body, "status") {
		rawStatus, ok := body["status"].(string)
		status := strings.TrimSpace(rawStatus)
		if !ok || !dto.IsValidVehicleStatus(status) {
			return dto.BadRequest(dto.ErrVehicleInvalidStatus)
		}
		in.Status = status
	}

	if hasKey(body, "volume") {
		val, ok := helper.ParseVehicleDecimal(body["volume"])
		if !ok {
			return dto.BadRequest(dto.ErrVehicleInvalidNumber)
		}
		in.Volume = val
	}
	if hasKey(body, "net_weight") {
		val, ok := helper.ParseVehicleDecimal(body["net_weight"])
		if !ok {
			return dto.BadRequest(dto.ErrVehicleInvalidNumber)
		}
		in.NetWeight = val
	}
	if hasKey(body, "compaction_ratio") {
		val, ok := helper.ParseVehicleDecimal(body["compaction_ratio"])
		if !ok {
			return dto.BadRequest(dto.ErrVehicleInvalidNumber)
		}
		in.CompactionRatio = val
	}
	if hasKey(body, "fuel_consumption_norm") {
		val, ok := helper.ParseVehicleDecimal(body["fuel_consumption_norm"])
		if !ok {
			return dto.BadRequest(dto.ErrVehicleInvalidNumber)
		}
		in.FuelConsumptionNorm = val
	}

	if hasKey(body, "planned_write_off") {
		rawDate := body["planned_write_off"]
		if rawDate == nil {
			in.PlannedWriteOff = nil
		} else if str, ok := rawDate.(string); ok {
			trimmed := strings.TrimSpace(str)
			if trimmed == "" {
				in.PlannedWriteOff = nil
			} else if _, valid := helper.ParseStrictDate(trimmed, time.UTC); !valid {
				return dto.BadRequest(dto.ErrVehicleInvalidDate)
			} else {
				in.PlannedWriteOff = &trimmed
			}
		} else {
			return dto.BadRequest(dto.ErrVehicleInvalidDate)
		}
	}

	if hasKey(body, "organization_id") {
		rawOrg := body["organization_id"]
		if isEmptyOrNil(rawOrg) {
			in.OrganizationID = nil
		} else {
			orgID, ok := helper.ParsePositiveInt64(rawOrg)
			if !ok || orgID > math.MaxInt32 {
				return dto.BadRequest(dto.ErrOrganizationNotFound)
			}
			// При PATCH: если ID организации не изменился, не блокируем редактирование прочих полей
			unchanged := existing != nil && existing.OrganizationID != nil && *existing.OrganizationID == orgID
			if !unchanged {
				if err := s.validateOrganization(ctx, orgID); err != nil {
					return err
				}
			}
			in.OrganizationID = &orgID
		}
	}

	if hasKey(body, "driver_id") {
		rawDriver := body["driver_id"]
		if isEmptyOrNil(rawDriver) {
			in.DriverID = nil
		} else {
			driverID, ok := helper.ParsePositiveInt64(rawDriver)
			if !ok || driverID > math.MaxInt32 {
				return dto.BadRequest(dto.ErrUserNotFound)
			}
			// При PATCH: если ID водителя не изменился, не блокируем сохранение
			unchanged := existing != nil && existing.DriverID != nil && *existing.DriverID == driverID
			if !unchanged {
				if err := s.validateUser(ctx, driverID); err != nil {
					return err
				}
			}
			in.DriverID = &driverID
		}
	}

	return nil
}

func (s *VehicleService) validateOrganization(ctx context.Context, orgID int64) error {
	if orgID <= 0 || orgID > math.MaxInt32 {
		return dto.BadRequest(dto.ErrOrganizationNotFound)
	}
	if s.orgRepo == nil {
		return dto.BadRequest(dto.ErrOrganizationNotFound)
	}
	org, err := s.orgRepo.FindByID(ctx, orgID)
	if err != nil {
		return err
	}
	if org == nil {
		return dto.BadRequest(dto.ErrOrganizationNotFound)
	}
	if !org.IsActive {
		return dto.Unprocessable(dto.ErrTkoOrganizationInactive)
	}
	return nil
}

func (s *VehicleService) validateUser(ctx context.Context, userID int64) error {
	if userID <= 0 || userID > math.MaxInt32 {
		return dto.BadRequest(dto.ErrUserNotFound)
	}
	if s.dirClient == nil {
		return dto.ServiceUnavailable(dto.ErrDirectoryUnavailable)
	}
	users, err := s.dirClient.GetUsersByIDs(ctx, []int64{userID})
	if err != nil {
		slog.Warn("directory_service недоступен при проверке водителя", "user_id", userID, "error", err)
		return dto.ServiceUnavailable(dto.ErrDirectoryUnavailable)
	}
	user, found := users[userID]
	if !found || user.Deleted {
		return dto.BadRequest(dto.ErrUserNotFound)
	}
	return nil
}

func (s *VehicleService) parseValidatedPolygonIDs(ctx context.Context, raw any) ([]int64, error) {
	if raw == nil {
		return []int64{}, nil
	}
	slice, ok := raw.([]any)
	if !ok {
		return nil, dto.BadRequest(dto.ErrVehicleInvalidPolygons)
	}

	seen := make(map[int64]struct{}, len(slice))
	ids := make([]int64, 0, len(slice))
	for _, entry := range slice {
		val, ok := helper.ParsePositiveInt64(entry)
		if !ok {
			return nil, dto.BadRequest(dto.ErrVehicleInvalidPolygons)
		}
		if _, dup := seen[val]; dup {
			continue
		}
		seen[val] = struct{}{}
		ids = append(ids, val)
	}

	slices.Sort(ids)

	if len(ids) > 0 {
		foundCount, err := s.polygonRepo.CountByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		if foundCount != len(ids) {
			return nil, dto.BadRequest(dto.ErrVehicleInvalidPolygons)
		}
	}
	return ids, nil
}

func (s *VehicleService) presentVehicles(ctx context.Context, vehicles []repository.Vehicle) ([]dto.VehicleItem, error) {
	if len(vehicles) == 0 {
		return []dto.VehicleItem{}, nil
	}

	polygons, err := s.polygonRepo.FindAll(ctx)
	if err != nil {
		return nil, err
	}
	polygonNameMap := make(map[int64]string, len(polygons))
	for _, p := range polygons {
		polygonNameMap[p.ID] = p.Name
	}

	// Собираем уникальные ID пользователей для батч-запроса в directory_service
	userIDs := make([]int64, 0)
	for _, v := range vehicles {
		if v.DriverID != nil {
			userIDs = append(userIDs, *v.DriverID)
		}
		if v.CreatedByID != nil {
			userIDs = append(userIDs, *v.CreatedByID)
		}
		if v.UpdatedByID != nil {
			userIDs = append(userIDs, *v.UpdatedByID)
		}
	}

	usersMap := make(map[int64]client.User)

	if s.dirClient != nil && len(userIDs) > 0 {
		if fetched, err := s.dirClient.GetUsersByIDs(ctx, userIDs); err != nil {
			slog.Warn("directory_service недоступен при чтении пользователей, используем заглушки", "error", err)
		} else {
			usersMap = fetched
		}
	}

	items := make([]dto.VehicleItem, 0, len(vehicles))
	for _, v := range vehicles {
		pids := v.PolygonIDs
		if pids == nil {
			pids = []int64{}
		}
		slices.Sort(pids)

		polyRefs := make([]dto.PolygonRef, 0, len(pids))
		for _, pid := range pids {
			if name, ok := polygonNameMap[pid]; ok {
				polyRefs = append(polyRefs, dto.PolygonRef{ID: pid, Name: name})
			}
		}

		createdAt := v.CreatedAt
		updatedAt := v.UpdatedAt

		items = append(items, dto.VehicleItem{
			ID:                  v.ID,
			LicenseNumber:       v.LicenseNumber,
			PolygonIDs:          pids,
			Polygons:            polyRefs,
			Model:               v.Model,
			Type:                v.Type,
			Volume:              v.Volume,
			NetWeight:           v.NetWeight,
			CompactionRatio:     v.CompactionRatio,
			FuelConsumptionNorm: v.FuelConsumptionNorm,
			PlannedWriteOff:     v.PlannedWriteOff,
			Status:              v.Status,
			StatusLabel:         dto.VehicleStatusLabel(v.Status),
			Organization:        resolveOrgRef(v),
			Driver:              resolveDriverRef(v.DriverID, usersMap),
			CreatedBy:           resolveAuthorRef(v.CreatedByID, usersMap),
			UpdatedBy:           resolveAuthorRef(v.UpdatedByID, usersMap),
			CreatedAt:           helper.FormatUTCTime(&createdAt),
			UpdatedAt:           helper.FormatUTCTime(&updatedAt),
		})
	}

	return items, nil
}

func resolveOrgRef(v repository.Vehicle) *dto.VehicleOrgRef {
	if v.OrganizationID == nil {
		return nil
	}
	name := fmt.Sprintf("#%d", *v.OrganizationID)
	if v.OrganizationName != nil {
		name = *v.OrganizationName
	}
	isActive := true
	if v.OrganizationIsActive != nil {
		isActive = *v.OrganizationIsActive
	}
	return &dto.VehicleOrgRef{
		ID:       *v.OrganizationID,
		Name:     name,
		IsActive: isActive,
	}
}

func resolveDriverRef(id *int64, users map[int64]client.User) *dto.VehicleDriverRef {
	if id == nil {
		return nil
	}
	if u, ok := users[*id]; ok {
		ln := u.Lastname
		fn := u.Firstname
		return &dto.VehicleDriverRef{
			ID:         u.ID,
			Lastname:   &ln,
			Firstname:  &fn,
			Patronymic: u.Patronymic,
		}
	}
	stub := fmt.Sprintf("#%d", *id)
	return &dto.VehicleDriverRef{ID: *id, Lastname: &stub, Firstname: nil, Patronymic: nil}
}

func resolveAuthorRef(id *int64, users map[int64]client.User) *dto.VehicleAuthorRef {
	if id == nil {
		return nil
	}
	if u, ok := users[*id]; ok {
		ln := u.Lastname
		fn := u.Firstname
		return &dto.VehicleAuthorRef{ID: u.ID, Lastname: &ln, Firstname: &fn}
	}
	stub := fmt.Sprintf("#%d", *id)
	return &dto.VehicleAuthorRef{ID: *id, Lastname: &stub, Firstname: nil}
}

func hasKey(m map[string]any, key string) bool {
	_, ok := m[key]
	return ok
}

func isEmptyOrNil(raw any) bool {
	if raw == nil {
		return true
	}
	if s, ok := raw.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func floatPtrToNumericStr(v *float64) *string {
	if v == nil {
		return nil
	}
	s := strconv.FormatFloat(helper.Round3(*v), 'f', 3, 64)
	return &s
}
