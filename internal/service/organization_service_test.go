package service

import (
	"context"
	"testing"
	"time"

	"go_tko_service/internal/client"
	"go_tko_service/internal/dto"
	"go_tko_service/internal/repository"
)

type mockOrgRepo struct {
	byID      map[int64]*repository.Organization
	createErr error
	updateErr error
	deleteErr error
	lastSaved *repository.Organization
}

func (m *mockOrgRepo) FindAll(context.Context) ([]repository.Organization, error) {
	out := make([]repository.Organization, 0, len(m.byID))
	for _, o := range m.byID {
		out = append(out, *o)
	}
	return out, nil
}

func (m *mockOrgRepo) FindByID(_ context.Context, id int64) (*repository.Organization, error) {
	if o, ok := m.byID[id]; ok {
		cp := *o
		return &cp, nil
	}
	return nil, nil
}

func (m *mockOrgRepo) Create(_ context.Context, org *repository.Organization) (*repository.Organization, error) {
	if m.createErr != nil {
		return nil, m.createErr
	}
	cp := *org
	cp.ID = 100
	m.lastSaved = &cp
	return &cp, nil
}

func (m *mockOrgRepo) Update(_ context.Context, org *repository.Organization) (*repository.Organization, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	cp := *org
	m.lastSaved = &cp
	return &cp, nil
}

func (m *mockOrgRepo) Delete(_ context.Context, _ int64) error {
	return m.deleteErr
}

func TestOrganizationServiceValidationAndDskBinding(t *testing.T) {
	now := time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC)
	parentID := int64(20)

	t.Run("create validates name and INN", func(t *testing.T) {
		svc := NewOrganizationService(&mockOrgRepo{}, &mockDirClient{}, fixedClock{now: now})

		_, err := svc.Create(context.Background(), map[string]any{"name": "   "})
		assertAPIError(t, err, 400, dto.ErrTkoOrganizationNameRequired)

		_, err = svc.Create(context.Background(), map[string]any{"name": "ООО Тест", "inn": "12345"})
		assertAPIError(t, err, 400, dto.ErrTkoOrganizationInvalidINN)

		_, err = svc.Create(context.Background(), map[string]any{"name": "ООО Тест", "inn": "123456789a"})
		assertAPIError(t, err, 400, dto.ErrTkoOrganizationInvalidINN)

		item, err := svc.Create(context.Background(), map[string]any{
			"name":  "  ООО Вектор  ",
			"inn":   "7707083893",
			"phone": " +7 (949) 111-22-33 ",
		})
		if err != nil {
			t.Fatalf("unexpected create error: %v", err)
		}
		if item.Name != "ООО Вектор" || item.INN == nil || *item.INN != "7707083893" || !item.IsActive {
			t.Fatalf("unexpected item: %+v", item)
		}
	})

	t.Run("dsk_org_id enforces root org and falls back when directory is unavailable", func(t *testing.T) {
		dir := &mockDirClient{
			orgs: map[int64]client.Organization{
				20: {ID: 20, Name: "Донснабкомплект", ParentID: nil, Deleted: false},
				37: {ID: 37, Name: "Отдел главного механика", ParentID: &parentID, Deleted: false},
				99: {ID: 99, Name: "Удалённая", ParentID: nil, Deleted: true},
			},
		}
		svc := NewOrganizationService(&mockOrgRepo{}, dir, fixedClock{now: now})

		_, err := svc.Create(context.Background(), map[string]any{"name": "Отдел", "dsk_org_id": 37})
		assertAPIError(t, err, 422, dto.ErrTkoOrganizationDskNotRoot)

		_, err = svc.Create(context.Background(), map[string]any{"name": "Удалённая", "dsk_org_id": 99})
		assertAPIError(t, err, 404, dto.ErrOrganizationNotFound)

		_, err = svc.Create(context.Background(), map[string]any{"name": "Нет такой", "dsk_org_id": 777})
		assertAPIError(t, err, 404, dto.ErrOrganizationNotFound)

		item, err := svc.Create(context.Background(), map[string]any{"name": "Донснабкомплект", "dsk_org_id": 20})
		if err != nil || item.DskOrgID == nil || *item.DskOrgID != 20 {
			t.Fatalf("expected root dsk_org_id=20 to succeed, item=%+v err=%v", item, err)
		}

		// Если directory_service недоступен, сохранение с dsk_org_id не блокируется (предупреждение в лог)
		svcDown := NewOrganizationService(&mockOrgRepo{}, &mockDirClient{err: client.ErrDirectoryUnavailable}, fixedClock{now: now})
		item2, err := svcDown.Create(context.Background(), map[string]any{"name": "Филиал", "dsk_org_id": 11})
		if err != nil || item2.DskOrgID == nil || *item2.DskOrgID != 11 {
			t.Fatalf("expected fallback when directory is unavailable, item=%+v err=%v", item2, err)
		}
	})

	t.Run("update unlinks dsk_org_id and skips directory when dsk_org_id unchanged", func(t *testing.T) {
		dsk20 := int64(20)
		repo := &mockOrgRepo{
			byID: map[int64]*repository.Organization{
				1: {ID: 1, Name: "ДСК", DskOrgID: &dsk20, IsActive: true},
			},
		}
		dir := &mockDirClient{err: client.ErrDirectoryUnavailable}
		svc := NewOrganizationService(repo, dir, fixedClock{now: now})

		// Неизменённый dsk_org_id не вызывает directory_service
		_, err := svc.Update(context.Background(), 1, map[string]any{"name": "ДСК Новое", "dsk_org_id": 20})
		if err != nil {
			t.Fatalf("unexpected update error: %v", err)
		}
		if dir.orgCalls != 0 {
			t.Fatalf("expected 0 directory calls when dsk_org_id unchanged, got %d", dir.orgCalls)
		}

		// Сброс dsk_org_id в null
		updated, err := svc.Update(context.Background(), 1, map[string]any{"dsk_org_id": nil})
		if err != nil {
			t.Fatalf("unexpected unlink error: %v", err)
		}
		if updated.DskOrgID != nil {
			t.Fatalf("expected dsk_org_id=nil, got %v", *updated.DskOrgID)
		}
	})

	t.Run("conflict and delete errors map to expected API codes", func(t *testing.T) {
		svcDupName := NewOrganizationService(&mockOrgRepo{createErr: repository.ErrOrgNameExists}, nil, fixedClock{now: now})
		_, err := svcDupName.Create(context.Background(), map[string]any{"name": "Дубль"})
		assertAPIError(t, err, 409, dto.ErrTkoOrganizationNameExists)

		svcDupDsk := NewOrganizationService(&mockOrgRepo{createErr: repository.ErrOrgDskIDExists}, nil, fixedClock{now: now})
		_, err = svcDupDsk.Create(context.Background(), map[string]any{"name": "Дубль ДСК", "dsk_org_id": 20})
		assertAPIError(t, err, 409, dto.ErrTkoOrganizationDskIDExists)

		svcHasVehicles := NewOrganizationService(&mockOrgRepo{deleteErr: repository.ErrOrgHasVehicles}, nil, fixedClock{now: now})
		assertAPIError(t, svcHasVehicles.Delete(context.Background(), 1), 409, dto.ErrTkoOrganizationHasVehicles)

		svcMissing := NewOrganizationService(&mockOrgRepo{deleteErr: repository.ErrNotFound}, nil, fixedClock{now: now})
		assertAPIError(t, svcMissing.Delete(context.Background(), 999), 404, dto.ErrOrganizationNotFound)
	})
}
