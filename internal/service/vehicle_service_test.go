package service

import (
	"context"
	"testing"
	"time"

	"go_tko_service/internal/client"
	"go_tko_service/internal/dto"
	"go_tko_service/internal/repository"
)

type mockVehicleRepo struct {
	byID       map[int64]*repository.Vehicle
	lastCreate repository.VehicleWriteInput
	lastUpdate repository.VehicleWriteInput
	importIn   struct {
		plates     []string
		polygonIDs []int64
	}
	importCreated int
	importSkipped int
	activePlates  []string
	plateMatchID  *int64
}

func (m *mockVehicleRepo) FindByID(_ context.Context, id int64) (*repository.Vehicle, error) {
	if v, ok := m.byID[id]; ok {
		cp := *v
		return &cp, nil
	}
	return nil, nil
}
func (m *mockVehicleRepo) FindPage(_ context.Context, page, limit int, _ repository.VehicleFilters) (*repository.VehiclePage, error) {
	items := make([]repository.Vehicle, 0, len(m.byID))
	for _, v := range m.byID {
		items = append(items, *v)
	}
	return &repository.VehiclePage{Items: items, Total: int64(len(items)), Page: page, Limit: limit, TotalPages: 1}, nil
}
func (m *mockVehicleRepo) Create(_ context.Context, in repository.VehicleWriteInput) (*repository.Vehicle, error) {
	m.lastCreate = in
	return &repository.Vehicle{
		ID:             50,
		LicenseNumber:  in.LicenseNumber,
		PolygonIDs:     in.PolygonIDs,
		Status:         in.Status,
		OrganizationID: in.OrganizationID,
		DriverID:       in.DriverID,
		CreatedByID:    &in.ActorID,
		UpdatedByID:    &in.ActorID,
		CreatedAt:      in.Now,
		UpdatedAt:      in.Now,
	}, nil
}
func (m *mockVehicleRepo) Update(_ context.Context, id int64, in repository.VehicleWriteInput) (*repository.Vehicle, error) {
	m.lastUpdate = in
	return &repository.Vehicle{
		ID:             id,
		LicenseNumber:  in.LicenseNumber,
		Model:          in.Model,
		PolygonIDs:     in.PolygonIDs,
		Status:         in.Status,
		OrganizationID: in.OrganizationID,
		DriverID:       in.DriverID,
		UpdatedByID:    &in.ActorID,
		UpdatedAt:      in.Now,
	}, nil
}
func (m *mockVehicleRepo) Delete(context.Context, int64) error { return nil }
func (m *mockVehicleRepo) ImportBulk(_ context.Context, plates []string, polygonIDs []int64, _ int64, _ time.Time) (int, int, error) {
	m.importIn.plates = plates
	m.importIn.polygonIDs = polygonIDs
	return m.importCreated, m.importSkipped, nil
}
func (m *mockVehicleRepo) FindActivePlates(context.Context, *int64) ([]string, error) {
	return m.activePlates, nil
}
func (m *mockVehicleRepo) FindIDByNormalizedPlate(context.Context, string) (*int64, error) {
	return m.plateMatchID, nil
}

type mockDirClient struct {
	orgs      map[int64]client.Organization
	users     map[int64]client.User
	err       error
	orgCalls  int
	userCalls int
}

func (m *mockDirClient) GetOrganizationsByIDs(_ context.Context, _ []int64) (map[int64]client.Organization, error) {
	m.orgCalls++
	if m.err != nil {
		return nil, m.err
	}
	return m.orgs, nil
}
func (m *mockDirClient) GetUsersByIDs(_ context.Context, _ []int64) (map[int64]client.User, error) {
	m.userCalls++
	if m.err != nil {
		return nil, m.err
	}
	return m.users, nil
}

func TestVehicleServiceReadSoftDegradation(t *testing.T) {
	orgID := int64(10)
	orgName := "Донснабкомплект"
	orgActive := true
	driverID := int64(20)
	authorID := int64(30)
	vRepo := &mockVehicleRepo{
		byID: map[int64]*repository.Vehicle{
			1: {
				ID:                   1,
				LicenseNumber:        "А123ВС180",
				PolygonIDs:           []int64{2, 1},
				Status:               dto.VehicleStatusActive,
				OrganizationID:       &orgID,
				OrganizationName:     &orgName,
				OrganizationIsActive: &orgActive,
				DriverID:             &driverID,
				CreatedByID:          &authorID,
				UpdatedByID:          &authorID,
			},
		},
	}
	pRepo := &mockPolygonRepo{
		polygons: []repository.Polygon{{ID: 1, Name: "Полигон 1"}, {ID: 2, Name: "Полигон 2"}},
	}
	oRepo := &mockOrgRepo{}
	// Справочник недоступен — но организация берётся из локальной таблицы без запроса в directory_service
	dir := &mockDirClient{err: client.ErrDirectoryUnavailable}

	svc := NewVehicleService(vRepo, pRepo, oRepo, dir, fixedClock{now: time.Now().UTC()})
	item, err := svc.Get(context.Background(), 1)
	if err != nil {
		t.Fatalf("Get must degrade gracefully, got error: %v", err)
	}

	if dir.orgCalls != 0 {
		t.Fatalf("expected 0 directory organization calls on read, got %d", dir.orgCalls)
	}
	if item.Organization == nil || item.Organization.ID != 10 || item.Organization.Name != "Донснабкомплект" || !item.Organization.IsActive {
		t.Fatalf("expected local org ref, got %+v", item.Organization)
	}
	if item.Driver == nil || item.Driver.ID != 20 || item.Driver.Lastname == nil || *item.Driver.Lastname != "#20" || item.Driver.Firstname != nil || item.Driver.Patronymic != nil {
		t.Fatalf("expected driver stub #20, got %+v", item.Driver)
	}
	if item.CreatedBy == nil || item.CreatedBy.ID != 30 || *item.CreatedBy.Lastname != "#30" || item.CreatedBy.Firstname != nil {
		t.Fatalf("expected created_by stub #30, got %+v", item.CreatedBy)
	}
	// polygon_ids отсортированы по возрастанию
	if len(item.PolygonIDs) != 2 || item.PolygonIDs[0] != 1 || item.PolygonIDs[1] != 2 {
		t.Fatalf("unexpected polygon_ids order: %v", item.PolygonIDs)
	}
}

func TestVehicleServiceWriteDirectoryValidation(t *testing.T) {
	orgID := int64(10)
	driverID := int64(20)
	vRepo := &mockVehicleRepo{
		byID: map[int64]*repository.Vehicle{
			1: {
				ID:             1,
				LicenseNumber:  "А123ВС180",
				Status:         dto.VehicleStatusActive,
				OrganizationID: &orgID,
				DriverID:       &driverID,
			},
		},
	}
	pRepo := &mockPolygonRepo{
		polygons: []repository.Polygon{{ID: 1, Name: "П1"}},
		byID:     map[int64]*repository.Polygon{1: {ID: 1, Name: "П1"}},
	}
	oRepo := &mockOrgRepo{
		byID: map[int64]*repository.Organization{
			10: {ID: 10, Name: "Неактивная", IsActive: false},
			11: {ID: 11, Name: "Активная", IsActive: true},
		},
	}

	t.Run("create rejects missing or inactive local organization and deleted driver", func(t *testing.T) {
		dir := &mockDirClient{
			users: map[int64]client.User{20: {ID: 20, Lastname: "Deleted", Deleted: true}},
		}
		svc := NewVehicleService(vRepo, pRepo, oRepo, dir, fixedClock{now: time.Now().UTC()})

		_, err := svc.Create(context.Background(), map[string]any{
			"license_number":  "в 111 аа 180",
			"organization_id": 999,
		}, 1)
		assertAPIError(t, err, 400, dto.ErrOrganizationNotFound)

		_, err = svc.Create(context.Background(), map[string]any{
			"license_number":  "в 111 аа 180",
			"organization_id": 10,
		}, 1)
		assertAPIError(t, err, 422, dto.ErrTkoOrganizationInactive)

		_, err = svc.Create(context.Background(), map[string]any{
			"license_number":  "в 111 аа 180",
			"organization_id": 11,
		}, 1)
		if err != nil {
			t.Fatalf("expected active local organization to succeed, got %v", err)
		}

		_, err = svc.Create(context.Background(), map[string]any{
			"license_number": "в 111 аа 180",
			"driver_id":      20,
		}, 1)
		assertAPIError(t, err, 400, dto.ErrUserNotFound)
	})

	t.Run("create returns 503 when directory unavailable for driver", func(t *testing.T) {
		dir := &mockDirClient{err: client.ErrDirectoryUnavailable}
		svc := NewVehicleService(vRepo, pRepo, oRepo, dir, fixedClock{now: time.Now().UTC()})

		_, err := svc.Create(context.Background(), map[string]any{
			"license_number": "В111АА180",
			"driver_id":      20,
		}, 1)
		assertAPIError(t, err, 503, dto.ErrDirectoryUnavailable)
	})

	t.Run("create rejects organization_id and driver_id > MaxInt32 with 400 without calling directory", func(t *testing.T) {
		dir := &mockDirClient{err: client.ErrDirectoryUnavailable}
		svc := NewVehicleService(vRepo, pRepo, oRepo, dir, fixedClock{now: time.Now().UTC()})

		_, err := svc.Create(context.Background(), map[string]any{
			"license_number":  "В111АА180",
			"organization_id": int64(2147483648), // math.MaxInt32 + 1
		}, 1)
		assertAPIError(t, err, 400, dto.ErrOrganizationNotFound)

		_, err = svc.Create(context.Background(), map[string]any{
			"license_number": "В111АА180",
			"driver_id":      int64(9000000000),
		}, 1)
		assertAPIError(t, err, 400, dto.ErrUserNotFound)

		if dir.orgCalls != 0 || dir.userCalls != 0 {
			t.Fatalf("expected 0 directory calls for int32 overflow IDs, got orgCalls=%d userCalls=%d", dir.orgCalls, dir.userCalls)
		}
	})

	t.Run("create without org/driver does NOT call directory for validation", func(t *testing.T) {
		dir := &mockDirClient{err: client.ErrDirectoryUnavailable}
		svc := NewVehicleService(vRepo, pRepo, oRepo, dir, fixedClock{now: time.Now().UTC()})

		item, err := svc.Create(context.Background(), map[string]any{
			"license_number": "в 111-аа 180",
		}, 1)
		if err != nil {
			t.Fatalf("expected create without org/driver to succeed even when directory is down, got %v", err)
		}
		if item.LicenseNumber != "В111АА180" {
			t.Fatalf("license_number = %q, want В111АА180", item.LicenseNumber)
		}
	})

	t.Run("patch unchanged inactive org and driver does NOT block editing unrelated fields", func(t *testing.T) {
		// Даже если org=10 неактивна и driver=20 удалён (или справочник недоступен), PATCH с теми же ID проходит
		dir := &mockDirClient{err: client.ErrDirectoryUnavailable}
		svc := NewVehicleService(vRepo, pRepo, oRepo, dir, fixedClock{now: time.Now().UTC()})

		updated, err := svc.Update(context.Background(), 1, map[string]any{
			"model":           "КАМАЗ-65115",
			"organization_id": 10,
			"driver_id":       20,
		}, 99)
		if err != nil {
			t.Fatalf("expected PATCH with unchanged org/driver to succeed, got %v", err)
		}
		if updated.Model == nil || *updated.Model != "КАМАЗ-65115" {
			t.Fatalf("unexpected model: %v", updated.Model)
		}
	})

	t.Run("import handles flat array, dedup and invalid entries", func(t *testing.T) {
		vRepo.importCreated = 2
		vRepo.importSkipped = 0
		svc := NewVehicleService(vRepo, pRepo, oRepo, &mockDirClient{}, fixedClock{now: time.Now().UTC()})

		res, err := svc.Import(context.Background(), []any{"в 666 ут 05", "В666УТ05", 123, "   ", "т337ех-180"}, 1)
		if err != nil {
			t.Fatalf("Import error: %v", err)
		}
		if res.Created != 2 || res.Invalid != 2 || res.Total != 5 {
			t.Fatalf("unexpected import result: %+v", res)
		}
		if len(vRepo.importIn.plates) != 2 || vRepo.importIn.plates[0] != "В666УТ05" || vRepo.importIn.plates[1] != "Т337ЕХ180" {
			t.Fatalf("unexpected normalized plates: %v", vRepo.importIn.plates)
		}
	})

	t.Run("create and patch validate and preserve net_weight", func(t *testing.T) {
		netWeight := 11250.5
		vRepo.byID[2] = &repository.Vehicle{
			ID:            2,
			LicenseNumber: "А222ВВ180",
			Status:        dto.VehicleStatusActive,
			NetWeight:     &netWeight,
		}
		svc := NewVehicleService(vRepo, pRepo, oRepo, &mockDirClient{}, fixedClock{now: time.Now().UTC()})

		if _, err := svc.Create(context.Background(), map[string]any{
			"license_number": "К111АА180",
			"net_weight":     "12345,5",
		}, 1); err != nil {
			t.Fatalf("expected valid net_weight, got %v", err)
		}
		if vRepo.lastCreate.NetWeight == nil || *vRepo.lastCreate.NetWeight != "12345.500" {
			t.Fatalf("lastCreate.NetWeight = %v, want 12345.500", vRepo.lastCreate.NetWeight)
		}

		_, err := svc.Create(context.Background(), map[string]any{
			"license_number": "К111АА180",
			"net_weight":     -10,
		}, 1)
		assertAPIError(t, err, 400, dto.ErrVehicleInvalidNumber)

		if _, err := svc.Update(context.Background(), 2, map[string]any{
			"model": "МАЗ",
		}, 1); err != nil {
			t.Fatalf("expected PATCH without net_weight to preserve it, got %v", err)
		}
		if vRepo.lastUpdate.NetWeight == nil || *vRepo.lastUpdate.NetWeight != "11250.500" {
			t.Fatalf("lastUpdate.NetWeight = %v, want 11250.500", vRepo.lastUpdate.NetWeight)
		}
	})
}
