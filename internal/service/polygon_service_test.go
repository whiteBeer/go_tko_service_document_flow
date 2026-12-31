package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/repository"
)

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type mockPolygonRepo struct {
	polygons            []repository.Polygon
	byID                map[int64]*repository.Polygon
	createErr           error
	updateErr           error
	reordered           []dto.PolygonReorderEntry
	hbCalled            bool
	hbOnline            bool
	hbScaleStatus       string
	hbCameraStatus      string
	hbScaleZeroKg       *int
	hbSeenAt            time.Time
	expiredCutoff       time.Time
	expiredNow          time.Time
	expiredCount        int
	lastActivityFilters repository.PolygonActivityFilters
	activityRows        []repository.PolygonActivityRow
}

func (m *mockPolygonRepo) FindAll(context.Context) ([]repository.Polygon, error) {
	return m.polygons, nil
}
func (m *mockPolygonRepo) FindActive(context.Context) ([]repository.Polygon, error) {
	var out []repository.Polygon
	for _, p := range m.polygons {
		if p.IsActive {
			out = append(out, p)
		}
	}
	return out, nil
}
func (m *mockPolygonRepo) FindByID(_ context.Context, id int64) (*repository.Polygon, error) {
	if p, ok := m.byID[id]; ok {
		cp := *p
		return &cp, nil
	}
	return nil, nil
}
func (m *mockPolygonRepo) CountByIDs(_ context.Context, ids []int64) (int, error) {
	cnt := 0
	for _, id := range ids {
		if _, ok := m.byID[id]; ok {
			cnt++
		}
	}
	return cnt, nil
}
func (m *mockPolygonRepo) Create(_ context.Context, p *repository.Polygon) (*repository.Polygon, error) {
	if m.createErr != nil {
		return nil, m.createErr
	}
	cp := *p
	cp.ID = 100
	cp.SortOrder = len(m.polygons) + 1
	return &cp, nil
}
func (m *mockPolygonRepo) Update(_ context.Context, p *repository.Polygon) (*repository.Polygon, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	cp := *p
	return &cp, nil
}
func (m *mockPolygonRepo) Reorder(_ context.Context, entries []dto.PolygonReorderEntry) error {
	m.reordered = entries
	return nil
}
func (m *mockPolygonRepo) RecordWeighGateHeartbeat(
	_ context.Context,
	_ int64,
	online bool,
	scaleStatus, cameraStatus string,
	scaleZeroKg *int,
	seenAt time.Time,
) error {
	m.hbCalled = true
	m.hbOnline = online
	m.hbScaleStatus = scaleStatus
	m.hbCameraStatus = cameraStatus
	m.hbScaleZeroKg = scaleZeroKg
	m.hbSeenAt = seenAt
	return nil
}
func (m *mockPolygonRepo) ExpireStaleWeighGates(_ context.Context, cutoffUTC, nowUTC time.Time) (int, error) {
	m.expiredCutoff = cutoffUTC
	m.expiredNow = nowUTC
	return m.expiredCount, nil
}
func (m *mockPolygonRepo) FindActivityPage(_ context.Context, page, limit int, f repository.PolygonActivityFilters) (*repository.PolygonActivityPage, error) {
	m.lastActivityFilters = f
	items := m.activityRows
	if items == nil {
		items = []repository.PolygonActivityRow{}
	}
	return &repository.PolygonActivityPage{
		Items:      items,
		Total:      int64(len(items)),
		Page:       page,
		Limit:      limit,
		TotalPages: 1,
	}, nil
}

type mockWeighingRepo struct {
	stats       map[int64]repository.PolygonWeighingStats
	byID        map[int64]*repository.WeighingRow
	lastFilters repository.WeighingFilters
	updateErr   error
	deleteErr   error
	deletePhoto *string
	dupID       int64
	dupFound    bool
	createdID   int64
	createErr   error
	updatedRow  struct {
		id        int64
		plate     string
		vehicleID *int64
		weightKg  int
	}
	createdRow struct {
		polygonID int64
		vehicleID *int64
		plate     string
		weightKg  int
		weighedAt time.Time
		photoKey  *string
	}
}

func (m *mockWeighingRepo) GetPolygonStats(context.Context, time.Time) (map[int64]repository.PolygonWeighingStats, error) {
	return m.stats, nil
}
func (m *mockWeighingRepo) GetSinglePolygonStats(_ context.Context, pid int64, _ time.Time) (repository.PolygonWeighingStats, error) {
	return m.stats[pid], nil
}
func (m *mockWeighingRepo) FindByID(_ context.Context, id int64) (*repository.WeighingRow, error) {
	if row, ok := m.byID[id]; ok {
		cp := *row
		return &cp, nil
	}
	return nil, nil
}
func (m *mockWeighingRepo) FindPage(_ context.Context, page, limit int, f repository.WeighingFilters) (*repository.WeighingPage, error) {
	m.lastFilters = f
	return &repository.WeighingPage{
		Items:      []repository.WeighingRow{},
		Page:       page,
		Limit:      limit,
		TotalPages: 1,
	}, nil
}
func (m *mockWeighingRepo) Update(_ context.Context, id int64, plate string, vehicleID *int64, weightKg int) (*repository.WeighingRow, error) {
	if m.updateErr != nil {
		return nil, m.updateErr
	}
	row, ok := m.byID[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	m.updatedRow.id = id
	m.updatedRow.plate = plate
	m.updatedRow.vehicleID = vehicleID
	m.updatedRow.weightKg = weightKg
	cp := *row
	cp.Plate = plate
	cp.VehicleID = vehicleID
	cp.WeightKg = weightKg
	return &cp, nil
}
func (m *mockWeighingRepo) Delete(context.Context, int64) (*string, error) {
	if m.deleteErr != nil {
		return nil, m.deleteErr
	}
	return m.deletePhoto, nil
}
func (m *mockWeighingRepo) FindDuplicateID(context.Context, int64, string, int, time.Time) (int64, bool, error) {
	return m.dupID, m.dupFound, nil
}
func (m *mockWeighingRepo) CreateAndMarkOnline(
	_ context.Context,
	polygonID int64,
	vehicleID *int64,
	plate string,
	weightKg int,
	weighedAtUTC time.Time,
	photoKey *string,
	_ time.Time,
) (int64, error) {
	if m.createErr != nil {
		return 0, m.createErr
	}
	m.createdRow.polygonID = polygonID
	m.createdRow.vehicleID = vehicleID
	m.createdRow.plate = plate
	m.createdRow.weightKg = weightKg
	m.createdRow.weighedAt = weighedAtUTC
	m.createdRow.photoKey = photoKey
	return m.createdID, nil
}

type mockPhotoStorage struct {
	objects     map[string][]byte
	contentType string
	uploadErr   error
	getErr      error
	deletedKeys []string
}

func (m *mockPhotoStorage) UploadPhoto(_ context.Context, key string, data []byte, contentType string) error {
	if m.uploadErr != nil {
		return m.uploadErr
	}
	if m.objects == nil {
		m.objects = map[string][]byte{}
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	m.objects[key] = cp
	m.contentType = contentType
	return nil
}

func (m *mockPhotoStorage) GetPhoto(_ context.Context, key string) (io.ReadCloser, int64, string, error) {
	if m.getErr != nil {
		return nil, 0, "", m.getErr
	}
	data, ok := m.objects[key]
	if !ok {
		return nil, 0, "", repository.ErrNotFound
	}
	ct := m.contentType
	if ct == "" {
		ct = "image/jpeg"
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), ct, nil
}

func (m *mockPhotoStorage) DeletePhoto(_ context.Context, key string) error {
	m.deletedKeys = append(m.deletedKeys, key)
	delete(m.objects, key)
	return nil
}

func TestPolygonServiceListOnlineTimeoutAndPasswordVisibility(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	fresh := now.Add(-300 * time.Second)
	stale := now.Add(-301 * time.Second)
	camOK := dto.CameraStatusOK
	scaleOK := dto.ScaleStatusOK
	scaleMalfunction := dto.ScaleStatusMalfunction
	zeroKg := 240

	pRepo := &mockPolygonRepo{
		polygons: []repository.Polygon{
			{ID: 1, Name: "Fresh", IsActive: true, WeighGateOnline: true, WeighGateCameraStatus: &camOK, WeighGateScaleStatus: &scaleOK, WeighGateLastSeenAt: &fresh},
			{ID: 2, Name: "Stale", IsActive: true, WeighGateOnline: true, WeighGateCameraStatus: &camOK, WeighGateScaleStatus: &scaleOK, WeighGateLastSeenAt: &stale},
			{ID: 3, Name: "Drift", IsActive: true, WeighGateOnline: true, WeighGateCameraStatus: &camOK, WeighGateScaleStatus: &scaleMalfunction, WeighGateScaleZeroKg: &zeroKg, WeighGateLastSeenAt: &fresh},
		},
	}
	wRepo := &mockWeighingRepo{
		stats: map[int64]repository.PolygonWeighingStats{
			1: {TodayCount: 5, TotalCount: 100},
		},
	}
	svc := NewPolygonService(pRepo, wRepo, nil, nil, "  secret-key  ", fixedClock{now: now})

	// Non-admin не получает weigh_gate_password
	respNonAdmin, err := svc.List(context.Background(), false)
	if err != nil {
		t.Fatalf("List non-admin error: %v", err)
	}
	if respNonAdmin.WeighGatePassword != "" {
		t.Fatalf("non-admin received password %q, want empty", respNonAdmin.WeighGatePassword)
	}

	// Admin получает обрезанный пароль
	respAdmin, err := svc.List(context.Background(), true)
	if err != nil {
		t.Fatalf("List admin error: %v", err)
	}
	if respAdmin.WeighGatePassword != "secret-key" {
		t.Fatalf("admin password = %q, want secret-key", respAdmin.WeighGatePassword)
	}

	// Проверка 300s (5 мин) таймаута
	if !respAdmin.Items[0].WeighGateOnline || !respAdmin.Items[0].WeighGateCameraConnected || !respAdmin.Items[0].WeighGateScaleConnected || respAdmin.Items[0].WeighGateScaleMalfunction {
		t.Fatalf("polygon 1 (300s) should be online with camera & ok scale: %+v", respAdmin.Items[0])
	}
	if respAdmin.Items[1].WeighGateOnline || respAdmin.Items[1].WeighGateCameraConnected || respAdmin.Items[1].WeighGateScaleConnected || respAdmin.Items[1].WeighGateScaleMalfunction {
		t.Fatalf("polygon 2 (301s) should be offline: %+v", respAdmin.Items[1])
	}
	if !respAdmin.Items[2].WeighGateOnline || !respAdmin.Items[2].WeighGateScaleConnected || !respAdmin.Items[2].WeighGateScaleMalfunction || respAdmin.Items[2].WeighGateScaleZeroKg == nil || *respAdmin.Items[2].WeighGateScaleZeroKg != 240 {
		t.Fatalf("polygon 3 should expose scale malfunction + zero kg: %+v", respAdmin.Items[2])
	}
}

func TestPolygonServiceListActivityFilters(t *testing.T) {
	createdAt := time.Date(2026, 12, 31, 10, 15, 0, 0, time.UTC)
	zeroKg := -150
	pRepo := &mockPolygonRepo{
		activityRows: []repository.PolygonActivityRow{
			{
				ID:           7,
				PolygonID:    2,
				PolygonName:  "Полигон №2",
				ScaleStatus:  dto.ScaleStatusMalfunction,
				CameraStatus: dto.CameraStatusOK,
				ScaleZeroKg:  &zeroKg,
				CreatedAt:    createdAt,
			},
		},
	}
	svc := NewPolygonService(pRepo, &mockWeighingRepo{}, nil, nil, "", fixedClock{now: createdAt})

	resp, err := svc.ListActivity(context.Background(), 1, 25, "2", "malfunction", "ok", "2026-12-30", "2026-12-31")
	if err != nil {
		t.Fatalf("ListActivity error: %v", err)
	}
	if len(resp.Items) != 1 || resp.Items[0].ScaleStatus != dto.ScaleStatusMalfunction || resp.Items[0].ScaleZeroKg == nil || *resp.Items[0].ScaleZeroKg != -150 {
		t.Fatalf("unexpected activity items: %+v", resp.Items)
	}
	if pRepo.lastActivityFilters.PolygonID == nil || *pRepo.lastActivityFilters.PolygonID != 2 ||
		pRepo.lastActivityFilters.ScaleStatus != dto.ScaleStatusMalfunction ||
		pRepo.lastActivityFilters.CameraStatus != dto.CameraStatusOK {
		t.Fatalf("unexpected filters: %+v", pRepo.lastActivityFilters)
	}

	_, err = svc.ListActivity(context.Background(), 1, 25, "", "", "", "bad-date", "")
	assertAPIError(t, err, 400, dto.ErrWeighingInvalidDate)
}

func TestPolygonServiceCreateUpdateAndReorderValidation(t *testing.T) {
	lat := 48.0
	lng := 37.8
	pRepo := &mockPolygonRepo{
		byID: map[int64]*repository.Polygon{
			1: {ID: 1, Name: "Старый", GpsLat: &lat, GpsLng: &lng, IsActive: true},
		},
	}
	wRepo := &mockWeighingRepo{stats: map[int64]repository.PolygonWeighingStats{}}
	svc := NewPolygonService(pRepo, wRepo, nil, nil, "", fixedClock{now: time.Now().UTC()})

	t.Run("create requires name", func(t *testing.T) {
		_, err := svc.Create(context.Background(), map[string]any{"name": "   "})
		assertAPIError(t, err, 400, dto.ErrPolygonNameRequired)
	})

	t.Run("create rejects half coordinates", func(t *testing.T) {
		_, err := svc.Create(context.Background(), map[string]any{"name": "Новый", "gps_lat": "48,1"})
		assertAPIError(t, err, 400, dto.ErrPolygonInvalidCoordinates)
	})

	t.Run("create duplicate name -> 409", func(t *testing.T) {
		pRepo.createErr = repository.ErrUniqueViolation
		defer func() { pRepo.createErr = nil }()
		_, err := svc.Create(context.Background(), map[string]any{"name": "Дубль"})
		assertAPIError(t, err, 409, dto.ErrPolygonNameExists)
	})

	t.Run("patch empty body -> 400 update_fields_required", func(t *testing.T) {
		_, err := svc.Update(context.Background(), 1, map[string]any{})
		assertAPIError(t, err, 400, dto.ErrUpdateFieldsRequired)
	})

	t.Run("patch clearing only lng while lat remains -> 400 invalid coordinates", func(t *testing.T) {
		_, err := svc.Update(context.Background(), 1, map[string]any{"gps_lng": nil})
		assertAPIError(t, err, 400, dto.ErrPolygonInvalidCoordinates)
	})

	t.Run("reorder validation", func(t *testing.T) {
		// Пустой массив
		assertAPIError(t, svc.Reorder(context.Background(), map[string]any{"order": []any{}}), 400, dto.ErrPolygonReorderInvalid)
		// Дубликат ID
		assertAPIError(t, svc.Reorder(context.Background(), map[string]any{
			"order": []any{
				map[string]any{"id": 1, "position": 0},
				map[string]any{"id": 1, "position": 1},
			},
		}), 400, dto.ErrPolygonReorderInvalid)
		// Отрицательная позиция
		assertAPIError(t, svc.Reorder(context.Background(), map[string]any{
			"order": []any{map[string]any{"id": 1, "position": -1}},
		}), 400, dto.ErrPolygonReorderInvalid)
		// Валидный порядок
		if err := svc.Reorder(context.Background(), map[string]any{
			"order": []any{
				map[string]any{"id": 2, "position": 0},
				map[string]any{"id": 1, "position": 1},
			},
		}); err != nil {
			t.Fatalf("expected valid reorder to succeed, got %v", err)
		}
		if len(pRepo.reordered) != 2 || pRepo.reordered[0].ID != 2 || pRepo.reordered[1].Position != 1 {
			t.Fatalf("unexpected reordered slice: %+v", pRepo.reordered)
		}
	})

	t.Run("list weighings converts dates to UTC bounds", func(t *testing.T) {
		_, err := svc.ListWeighings(context.Background(), 1, 25, "", "2026-12-10", "2026-12-11", "", "")
		if err != nil {
			t.Fatalf("ListWeighings error: %v", err)
		}
		// 2026-12-10 00:00 UTC; 2026-12-11 inclusive -> < 2026-12-12 00:00 UTC
		wantFrom := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
		wantTo := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
		if !wRepo.lastFilters.DateFromUTC.Equal(wantFrom) || !wRepo.lastFilters.DateToExclusiveUTC.Equal(wantTo) {
			t.Fatalf("got bounds [%v, %v), want [%v, %v)", wRepo.lastFilters.DateFromUTC, wRepo.lastFilters.DateToExclusiveUTC, wantFrom, wantTo)
		}

		// Некорректная дата
		_, err = svc.ListWeighings(context.Background(), 1, 25, "", "2026-02-30", "", "", "")
		assertAPIError(t, err, 400, dto.ErrWeighingInvalidDate)

		// Фильтр has_vehicle
		_, err = svc.ListWeighings(context.Background(), 1, 25, "", "", "", "", "true")
		if err != nil || wRepo.lastFilters.HasVehicle == nil || !*wRepo.lastFilters.HasVehicle {
			t.Fatalf("expected HasVehicle=true, got err=%v val=%v", err, wRepo.lastFilters.HasVehicle)
		}
		_, err = svc.ListWeighings(context.Background(), 1, 25, "", "", "", "", "false")
		if err != nil || wRepo.lastFilters.HasVehicle == nil || *wRepo.lastFilters.HasVehicle {
			t.Fatalf("expected HasVehicle=false, got err=%v val=%v", err, wRepo.lastFilters.HasVehicle)
		}
	})
}

func TestPolygonServiceUpdateWeighing(t *testing.T) {
	matchedVehicleID := int64(42)
	initialVehicleID := int64(7)
	wRepo := &mockWeighingRepo{
		byID: map[int64]*repository.WeighingRow{
			10: {
				ID:          10,
				PolygonID:   1,
				PolygonName: "Полигон 1",
				VehicleID:   &initialVehicleID,
				Plate:       "UNKNOWN",
				WeightKg:    15000,
			},
		},
	}
	vRepo := &mockVehicleRepo{plateMatchID: &matchedVehicleID}
	svc := NewPolygonService(&mockPolygonRepo{}, wRepo, vRepo, nil, "", fixedClock{now: time.Now().UTC()})

	t.Run("not found and empty body", func(t *testing.T) {
		_, err := svc.UpdateWeighing(context.Background(), 999, map[string]any{"weight_kg": 18000})
		assertAPIError(t, err, 404, dto.ErrWeighingNotFound)

		_, err = svc.UpdateWeighing(context.Background(), 10, map[string]any{})
		assertAPIError(t, err, 400, dto.ErrUpdateFieldsRequired)
	})

	t.Run("invalid plate and weight", func(t *testing.T) {
		_, err := svc.UpdateWeighing(context.Background(), 10, map[string]any{"plate": "   "})
		assertAPIError(t, err, 400, dto.ErrWeighingInvalidPlate)

		_, err = svc.UpdateWeighing(context.Background(), 10, map[string]any{"weight_kg": 0})
		assertAPIError(t, err, 400, dto.ErrWeighingInvalidWeight)

		_, err = svc.UpdateWeighing(context.Background(), 10, map[string]any{"weight_kg": -100})
		assertAPIError(t, err, 400, dto.ErrWeighingInvalidWeight)

		_, err = svc.UpdateWeighing(context.Background(), 10, map[string]any{"weight_kg": 12.5})
		assertAPIError(t, err, 400, dto.ErrWeighingInvalidWeight)
	})

	t.Run("updates plate (normalized + rematches vehicle) and weight_kg", func(t *testing.T) {
		item, err := svc.UpdateWeighing(context.Background(), 10, map[string]any{
			"plate":     " т 337 ех-180 ",
			"weight_kg": 21500,
		})
		if err != nil {
			t.Fatalf("UpdateWeighing error: %v", err)
		}
		if item.Plate != "Т337ЕХ180" || item.WeightKg != 21500 {
			t.Fatalf("got plate=%q weight=%d, want Т337ЕХ180 / 21500", item.Plate, item.WeightKg)
		}
		if wRepo.updatedRow.vehicleID == nil || *wRepo.updatedRow.vehicleID != 42 {
			t.Fatalf("expected rematched vehicleID=42, got %v", wRepo.updatedRow.vehicleID)
		}
	})

	t.Run("partial weight update preserves existing vehicle_id", func(t *testing.T) {
		vRepo.plateMatchID = nil
		_, err := svc.UpdateWeighing(context.Background(), 10, map[string]any{"weight_kg": 19200})
		if err != nil {
			t.Fatalf("UpdateWeighing error: %v", err)
		}
		if wRepo.updatedRow.plate != "UNKNOWN" || wRepo.updatedRow.vehicleID == nil || *wRepo.updatedRow.vehicleID != 7 {
			t.Fatalf("expected preserved plate/vehicleID, got plate=%q vid=%v", wRepo.updatedRow.plate, wRepo.updatedRow.vehicleID)
		}
	})

	t.Run("duplicate unique constraint -> 409", func(t *testing.T) {
		wRepo.updateErr = repository.ErrUniqueViolation
		defer func() { wRepo.updateErr = nil }()
		_, err := svc.UpdateWeighing(context.Background(), 10, map[string]any{"weight_kg": 15000})
		assertAPIError(t, err, 409, dto.ErrWeighingDuplicate)
	})
}

func TestPolygonServiceWeighingPhotoAndDeleteCleanup(t *testing.T) {
	photoKey := "polygons/1/2026-12-30/10_abc.jpg"
	wRepo := &mockWeighingRepo{
		byID: map[int64]*repository.WeighingRow{
			10: {ID: 10, PolygonID: 1, PolygonName: "П1", Plate: "UNKNOWN", WeightKg: 15000, PhotoKey: &photoKey},
			11: {ID: 11, PolygonID: 1, PolygonName: "П1", Plate: "А111АА180", WeightKg: 16000},
		},
		deletePhoto: &photoKey,
	}
	storage := &mockPhotoStorage{
		objects:     map[string][]byte{photoKey: {0xFF, 0xD8, 0xFF, 0xE0}},
		contentType: "image/jpeg",
	}
	svc := NewPolygonService(&mockPolygonRepo{}, wRepo, nil, storage, "", fixedClock{now: time.Now().UTC()})

	reader, size, ct, err := svc.GetWeighingPhoto(context.Background(), 10)
	if err != nil {
		t.Fatalf("GetWeighingPhoto error: %v", err)
	}
	body, _ := io.ReadAll(reader)
	_ = reader.Close()
	if size != 4 || ct != "image/jpeg" || len(body) != 4 {
		t.Fatalf("got size=%d ct=%q len=%d", size, ct, len(body))
	}

	_, _, _, err = svc.GetWeighingPhoto(context.Background(), 11)
	assertAPIError(t, err, 404, dto.ErrWeighingPhotoNotFound)

	if err := svc.DeleteWeighing(context.Background(), 10); err != nil {
		t.Fatalf("DeleteWeighing error: %v", err)
	}
	if len(storage.deletedKeys) != 1 || storage.deletedKeys[0] != photoKey {
		t.Fatalf("expected deleted MinIO key %q, got %v", photoKey, storage.deletedKeys)
	}
}

func assertAPIError(t *testing.T, err error, wantStatus int, wantCode string) {
	t.Helper()
	var apiErr *dto.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *dto.APIError(%d, %s), got %v", wantStatus, wantCode, err)
	}
	if apiErr.Status != wantStatus || apiErr.Code != wantCode {
		t.Fatalf("got APIError(%d, %s), want (%d, %s)", apiErr.Status, apiErr.Code, wantStatus, wantCode)
	}
}
