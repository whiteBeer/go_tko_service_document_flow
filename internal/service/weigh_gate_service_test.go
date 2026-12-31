package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/repository"
)

func TestWeighGateServiceRecordWeighing(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	matchedVehicle := int64(77)

	pRepo := &mockPolygonRepo{
		byID: map[int64]*repository.Polygon{1: {ID: 1, Name: "П1", IsActive: true}},
	}
	vRepo := &mockVehicleRepo{plateMatchID: &matchedVehicle}
	wRepo := &mockWeighingRepo{createdID: 555}
	storage := &mockPhotoStorage{}
	svc := NewWeighGateService(pRepo, vRepo, wRepo, storage, fixedClock{now: now})

	t.Run("creates weighing with truncated timestamp and matched vehicle", func(t *testing.T) {
		status, resp, err := svc.RecordWeighing(context.Background(), "1", map[string]any{
			"plate":     "т 337-ех 180",
			"weightKg":  json.Number("18420"),
			"weighedAt": "2026-12-11T11:15:59.987+03:00",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if status != 201 || !resp.OK || resp.Duplicate || resp.ID == nil || *resp.ID != 555 {
			t.Fatalf("unexpected response: status=%d resp=%+v", status, resp)
		}
		if wRepo.createdRow.plate != "Т337ЕХ180" || wRepo.createdRow.vehicleID == nil || *wRepo.createdRow.vehicleID != 77 {
			t.Fatalf("unexpected createdRow: %+v", wRepo.createdRow)
		}
		wantAt := time.Date(2026, 12, 11, 8, 15, 59, 0, time.UTC)
		if !wRepo.createdRow.weighedAt.Equal(wantAt) {
			t.Fatalf("weighedAt = %s, want %s", wRepo.createdRow.weighedAt, wantAt)
		}
	})

	t.Run("duplicate returns 200 with existing id", func(t *testing.T) {
		wRepo.dupFound = true
		wRepo.dupID = 555
		defer func() { wRepo.dupFound = false }()

		status, resp, err := svc.RecordWeighing(context.Background(), "1", map[string]any{
			"plate":     "Т337ЕХ180",
			"weightKg":  18420,
			"weighedAt": "2026-12-11T08:15:59Z",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if status != 200 || !resp.Duplicate || resp.ID == nil || *resp.ID != 555 {
			t.Fatalf("unexpected dup response: status=%d resp=%+v", status, resp)
		}
	})

	t.Run("invalid payload returns 422", func(t *testing.T) {
		_, _, err := svc.RecordWeighing(context.Background(), "1", map[string]any{
			"plate":     "Т337ЕХ180",
			"weightKg":  0,
			"weighedAt": "2026-12-11T08:15:59Z",
		})
		assertAPIError(t, err, 422, dto.ErrWeighGateInvalidPayload)

		_, _, err = svc.RecordWeighing(context.Background(), "1", map[string]any{
			"plate":     "Т337ЕХ180",
			"weightKg":  1000,
			"weighedAt": "not-a-date",
		})
		assertAPIError(t, err, 422, dto.ErrWeighGateInvalidPayload)
	})

	t.Run("missing or unknown polygon", func(t *testing.T) {
		_, _, err := svc.RecordWeighing(context.Background(), "", map[string]any{})
		assertAPIError(t, err, 400, dto.ErrWeighGatePolygonRequired)

		_, _, err = svc.RecordWeighing(context.Background(), "999", map[string]any{})
		assertAPIError(t, err, 404, dto.ErrPolygonNotFound)
	})

	t.Run("heartbeat updates online, camera, scale status and malfunction zero kg", func(t *testing.T) {
		err := svc.Heartbeat(context.Background(), "1", map[string]any{
			"online":           false,
			"cameraConnected":  true,
			"scaleConnected":   true,
			"scaleMalfunction": true,
			"scaleZeroKg":      250,
		})
		if err != nil {
			t.Fatalf("Heartbeat error: %v", err)
		}
		if !pRepo.hbCalled || pRepo.hbOnline || pRepo.hbCameraStatus != dto.CameraStatusOffline || pRepo.hbScaleStatus != dto.ScaleStatusOffline || pRepo.hbScaleZeroKg != nil {
			t.Fatalf("when online=false, statuses must be offline and zeroKg nil: online=%v cam=%s scale=%s zero=%v", pRepo.hbOnline, pRepo.hbCameraStatus, pRepo.hbScaleStatus, pRepo.hbScaleZeroKg)
		}

		err = svc.Heartbeat(context.Background(), "1", map[string]any{
			"online":           true,
			"cameraConnected":  true,
			"scaleConnected":   true,
			"scaleMalfunction": true,
			"scaleZeroKg":      -180,
		})
		if err != nil {
			t.Fatalf("Heartbeat malfunction error: %v", err)
		}
		if !pRepo.hbOnline || pRepo.hbCameraStatus != dto.CameraStatusOK || pRepo.hbScaleStatus != dto.ScaleStatusMalfunction || pRepo.hbScaleZeroKg == nil || *pRepo.hbScaleZeroKg != -180 {
			t.Fatalf("expected malfunction with -180 kg: online=%v cam=%s scale=%s zero=%v", pRepo.hbOnline, pRepo.hbCameraStatus, pRepo.hbScaleStatus, pRepo.hbScaleZeroKg)
		}

		pRepo.expiredCount = 2
		cnt, err := svc.ExpireStalePolygons(context.Background())
		if err != nil || cnt != 2 || !pRepo.expiredCutoff.Equal(now.Add(-WeighGateOnlineTimeout)) {
			t.Fatalf("ExpireStalePolygons got cnt=%d err=%v cutoff=%v", cnt, err, pRepo.expiredCutoff)
		}
	})

	t.Run("uploads valid jpeg photo to MinIO and degrades gracefully on errors", func(t *testing.T) {
		// Минимальный валидный JPEG-заголовок (достаточно для http.DetectContentType -> image/jpeg)
		jpegBytes := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
		b64 := base64.StdEncoding.EncodeToString(jpegBytes)

		status, _, err := svc.RecordWeighing(context.Background(), "1", map[string]any{
			"plate":       "UNKNOWN",
			"weightKg":    16340,
			"weighedAt":   "2026-12-11T08:15:59Z",
			"photoBase64": b64,
		})
		if err != nil || status != 201 {
			t.Fatalf("expected 201, got status=%d err=%v", status, err)
		}
		if wRepo.createdRow.photoKey == nil || len(storage.objects[*wRepo.createdRow.photoKey]) != len(jpegBytes) {
			t.Fatalf("expected uploaded photo in MinIO, photoKey=%v", wRepo.createdRow.photoKey)
		}

		// Ошибка MinIO не должна ломать запись взвешивания
		storage.uploadErr = errors.New("minio down")
		status, _, err = svc.RecordWeighing(context.Background(), "1", map[string]any{
			"plate":       "UNKNOWN",
			"weightKg":    16340,
			"weighedAt":   "2026-12-11T08:16:59Z",
			"photoBase64": b64,
		})
		storage.uploadErr = nil
		if err != nil || status != 201 {
			t.Fatalf("weighing must still succeed when MinIO fails: status=%d err=%v", status, err)
		}
		if wRepo.createdRow.photoKey != nil {
			t.Fatalf("expected nil photoKey when upload fails, got %q", *wRepo.createdRow.photoKey)
		}

		// При гонке дубликата (предпроверка не нашла, но INSERT вернул ErrUniqueViolation) загруженное фото удаляется
		wRepo.createErr = repository.ErrUniqueViolation
		prevDeletes := len(storage.deletedKeys)
		status, resp, err := svc.RecordWeighing(context.Background(), "1", map[string]any{
			"plate":       "UNKNOWN",
			"weightKg":    16340,
			"weighedAt":   "2026-12-11T08:17:59Z",
			"photoBase64": b64,
		})
		wRepo.createErr = nil
		if err != nil || status != 200 || !resp.Duplicate {
			t.Fatalf("expected 200 duplicate, got status=%d resp=%+v err=%v", status, resp, err)
		}
		if len(storage.deletedKeys) != prevDeletes+1 {
			t.Fatalf("expected orphan photo cleanup on unique violation, deletedKeys=%v", storage.deletedKeys)
		}
	})
}
