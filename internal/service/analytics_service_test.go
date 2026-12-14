package service

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/repository"
)

type mockAnalyticsRepo struct {
	dailyRecords []repository.AnalyticsRecord
	minDate      *string
	maxDate      *string
	weeklyAgg    []repository.AnalyticsAggRow
	byBucket     map[string]repository.AnalyticsAggRow
	savedDaysIn  []repository.DaySaveInput
	savedReturn  int
}

func (m *mockAnalyticsRepo) FindByPolygonAndDateRange(context.Context, int64, string, string) ([]repository.AnalyticsRecord, error) {
	return m.dailyRecords, nil
}
func (m *mockAnalyticsRepo) FindMinMaxReportDates(context.Context) (*string, *string, error) {
	return m.minDate, m.maxDate, nil
}
func (m *mockAnalyticsRepo) AggregateWeeklyByPolygon(context.Context, string, string) ([]repository.AnalyticsAggRow, error) {
	return m.weeklyAgg, nil
}
func (m *mockAnalyticsRepo) AggregateByPolygon(context.Context, int64, string, string, string) (map[string]repository.AnalyticsAggRow, error) {
	return m.byBucket, nil
}
func (m *mockAnalyticsRepo) SaveDays(_ context.Context, _ int64, days []repository.DaySaveInput, _ int64, _ time.Time) (int, error) {
	m.savedDaysIn = days
	return m.savedReturn, nil
}

func strPtr(s string) *string    { return &s }
func f64Ptr(v float64) *float64  { return &v }
func int64Ptr(v int64) *int64    { return &v }

func TestAnalyticsServiceWeekGridAndTotals(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pRepo := &mockPolygonRepo{
		polygons: []repository.Polygon{{ID: 1, Name: "Полигон А", IsActive: true}},
		byID:     map[int64]*repository.Polygon{1: {ID: 1, Name: "Полигон А", IsActive: true}},
	}
	aRepo := &mockAnalyticsRepo{
		dailyRecords: []repository.AnalyticsRecord{
			{
				PolygonID:           1,
				ReportDate:          "2026-12-07",
				GarbageTrucksVolume: strPtr("12.100"),
				MachineryWork:       strPtr("Трактор: 8 ч"),
			},
			{
				PolygonID:           1,
				ReportDate:          "2026-12-08",
				GarbageTrucksVolume: strPtr("12.200"),
				MachineryWork:       strPtr("Бульдозер: 4 ч"),
				Smoke:               strPtr("   "),
			},
		},
	}

	svc := NewAnalyticsService(pRepo, aRepo, fixedClock{now: now})
	resp, err := svc.BuildWeekGrid(context.Background(), 0, "2026-12-09")
	if err != nil {
		t.Fatalf("BuildWeekGrid error: %v", err)
	}
	if resp.Week != "2026-12-07" || resp.PrevWeek != "2026-11-30" || resp.NextWeek != "2026-12-14" {
		t.Fatalf("unexpected week bounds: %+v", resp)
	}
	if len(resp.Days) != 7 {
		t.Fatalf("days len = %d, want 7", len(resp.Days))
	}
	if resp.Days[0].Values["garbage_trucks_volume"] != "12.1" {
		t.Fatalf("day 0 value = %q, want 12.1", resp.Days[0].Values["garbage_trucks_volume"])
	}
	if resp.Totals["garbage_trucks_volume"] != "24.3" {
		t.Fatalf("totals garbage_trucks_volume = %q, want 24.3", resp.Totals["garbage_trucks_volume"])
	}
	if resp.Totals["containers_volume"] != "0" {
		t.Fatalf("empty num metric total = %q, want 0", resp.Totals["containers_volume"])
	}
	if resp.Totals["machinery_work"] != "2" {
		t.Fatalf("machinery_work total = %q, want 2", resp.Totals["machinery_work"])
	}
	if resp.Totals["smoke"] != "0" {
		t.Fatalf("whitespace-only smoke total = %q, want 0", resp.Totals["smoke"])
	}
}

func TestAnalyticsServiceSaveWeekValidation(t *testing.T) {
	pRepo := &mockPolygonRepo{
		byID: map[int64]*repository.Polygon{1: {ID: 1, Name: "П1", IsActive: true}},
	}
	aRepo := &mockAnalyticsRepo{savedReturn: 1}
	svc := NewAnalyticsService(pRepo, aRepo, fixedClock{now: time.Now().UTC()})

	t.Run("empty days -> 400 tko_empty_payload", func(t *testing.T) {
		_, err := svc.SaveWeek(context.Background(), map[string]any{"polygon_id": 1, "days": map[string]any{}}, 5)
		assertAPIError(t, err, 400, dto.ErrTkoEmptyPayload)
	})

	t.Run("unknown polygon -> 404 polygon_not_found", func(t *testing.T) {
		_, err := svc.SaveWeek(context.Background(), map[string]any{
			"polygon_id": 999,
			"days":       map[string]any{"2026-12-07": map[string]any{}},
		}, 5)
		assertAPIError(t, err, 404, dto.ErrPolygonNotFound)
	})

	t.Run("invalid date -> 400 tko_invalid_date with date field", func(t *testing.T) {
		_, err := svc.SaveWeek(context.Background(), map[string]any{
			"polygon_id": 1,
			"days":       map[string]any{"2026-02-30": map[string]any{}},
		}, 5)
		assertAPIError(t, err, 400, dto.ErrTkoInvalidDate)
		apiErr := err.(*dto.APIError)
		if apiErr.Extra["date"] != "2026-02-30" {
			t.Fatalf("expected date extra, got %+v", apiErr.Extra)
		}
	})

	t.Run("invalid number -> 400 tko_invalid_number with date/metric/value", func(t *testing.T) {
		_, err := svc.SaveWeek(context.Background(), map[string]any{
			"polygon_id": 1,
			"days": map[string]any{
				"2026-12-07": map[string]any{"garbage_trucks_volume": "-5"},
			},
		}, 5)
		assertAPIError(t, err, 400, dto.ErrTkoInvalidNumber)
		apiErr := err.(*dto.APIError)
		if apiErr.Extra["date"] != "2026-12-07" || apiErr.Extra["metric"] != "garbage_trucks_volume" || apiErr.Extra["value"] != "-5" {
			t.Fatalf("unexpected extra: %+v", apiErr.Extra)
		}
	})

	t.Run("valid payload with spaces, NBSP and comma", func(t *testing.T) {
		resp, err := svc.SaveWeek(context.Background(), map[string]any{
			"polygon_id": 1,
			"days": map[string]any{
				"2026-12-07": map[string]any{
					"garbage_trucks_volume": "1\u00a0234,5",
					"machinery_work":        "  Трактор: 8 ч  ",
				},
				"2026-12-08": map[string]any{
					"garbage_trucks_volume": "   ",
				},
			},
		}, 5)
		if err != nil {
			t.Fatalf("SaveWeek error: %v", err)
		}
		if !resp.OK || resp.Saved != 1 {
			t.Fatalf("unexpected resp: %+v", resp)
		}
		if len(aRepo.savedDaysIn) != 2 {
			t.Fatalf("expected 2 validated days passed to repo, got %d", len(aRepo.savedDaysIn))
		}
		d0 := aRepo.savedDaysIn[0]
		if !d0.HasValue || *d0.Values["garbage_trucks_volume"] != "1234.500" || *d0.Values["machinery_work"] != "Трактор: 8 ч" {
			t.Fatalf("unexpected day 0 values: %+v", d0)
		}
		if aRepo.savedDaysIn[1].HasValue {
			t.Fatalf("expected day 1 HasValue=false")
		}
	})
}

func TestAnalyticsServiceCustomPeriodAndViewsAndSummary(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pRepo := &mockPolygonRepo{
		polygons: []repository.Polygon{
			{ID: 1, Name: "Полигон 1", IsActive: true},
			{ID: 2, Name: "Полигон 2", IsActive: true},
		},
		byID: map[int64]*repository.Polygon{
			1: {ID: 1, Name: "Полигон 1", IsActive: true},
		},
	}
	aRepo := &mockAnalyticsRepo{
		minDate: strPtr("2026-11-02"),
		maxDate: strPtr("2026-12-06"),
		weeklyAgg: []repository.AnalyticsAggRow{
			{
				Bucket:              "2026-11-30",
				PolygonID:           1,
				GarbageTrucksVolume: f64Ptr(100.5),
				MachineryWork:       int64Ptr(3),
			},
		},
		byBucket: map[string]repository.AnalyticsAggRow{
			"2026-11-30": {Bucket: "2026-11-30", GarbageTrucksVolume: f64Ptr(50), MachineryWork: int64Ptr(2)},
			"2026-12-01": {Bucket: "2026-12-01", GarbageTrucksVolume: f64Ptr(250.25), MachineryWork: int64Ptr(10)},
		},
	}

	svc := NewAnalyticsService(pRepo, aRepo, fixedClock{now: now})

	t.Run("custom period error codes", func(t *testing.T) {
		_, err := svc.BuildCustomPeriod(context.Background(), 1, "", "2026-12-10")
		assertAPIError(t, err, 400, dto.ErrStartAndEndDateRequired)

		_, err = svc.BuildCustomPeriod(context.Background(), 1, "bad", "2026-12-10")
		assertAPIError(t, err, 400, dto.ErrInvalidDateFormat)

		_, err = svc.BuildCustomPeriod(context.Background(), 1, "2026-12-12", "2026-12-10")
		assertAPIError(t, err, 400, dto.ErrInvalidDateRange)

		// 85 дней -> period_too_long + maxDays: 84
		_, err = svc.BuildCustomPeriod(context.Background(), 1, "2026-01-01", "2026-03-26")
		assertAPIError(t, err, 400, dto.ErrPeriodTooLong)
		if err.(*dto.APIError).Extra["maxDays"] != 84 {
			t.Fatalf("expected maxDays=84, got %+v", err.(*dto.APIError).Extra)
		}

		// 84 дня -> ok
		resp, err := svc.BuildCustomPeriod(context.Background(), 1, "2026-01-01", "2026-03-25")
		if err != nil || len(resp.Days) != 84 {
			t.Fatalf("expected 84 days, got len=%d err=%v", len(resp.Days), err)
		}
	})

	t.Run("view weeks spans boundary weeks for December 2026", func(t *testing.T) {
		// 2026-12-01 — вторник (понедельник 30.11); 2026-12-31 — четверг (понедельник 28.12) -> 5 недель
		resp, err := svc.BuildViewWeeks(context.Background(), 1, "2026-12-15")
		if err != nil {
			t.Fatalf("BuildViewWeeks error: %v", err)
		}
		if resp.Period != "2026-12-01" || resp.PeriodLabel != "Декабрь 2026" || resp.PrevPeriod != "2026-11-01" || resp.NextPeriod != "2027-01-01" {
			t.Fatalf("unexpected period fields: %+v", resp)
		}
		if len(resp.Columns) != 5 || resp.Columns[0].Key != "2026-11-30" || resp.Columns[4].Key != "2026-12-28" {
			t.Fatalf("unexpected week columns: %+v", resp.Columns)
		}
		if resp.Columns[0].Values["garbage_trucks_volume"] != "50" || resp.Totals["garbage_trucks_volume"] != "50" {
			t.Fatalf("unexpected values/totals: col0=%+v totals=%+v", resp.Columns[0].Values, resp.Totals)
		}
	})

	t.Run("view months has 12 months", func(t *testing.T) {
		resp, err := svc.BuildViewMonths(context.Background(), 1, "2026-06-10")
		if err != nil {
			t.Fatalf("BuildViewMonths error: %v", err)
		}
		if len(resp.Columns) != 12 || resp.PeriodLabel != "2026 год" || resp.Columns[11].Label != "Декабрь" {
			t.Fatalf("unexpected month view: %+v", resp)
		}
		if resp.Columns[11].Values["garbage_trucks_volume"] != "250.25" {
			t.Fatalf("Dec value = %q, want 250.25", resp.Columns[11].Values["garbage_trucks_volume"])
		}
	})

	t.Run("summary paginates from latest week", func(t *testing.T) {
		// min 2026-11-02 .. max 2026-12-06 -> 5 недель, limit=2 offset=0 -> последние 2 недели (2026-11-23, 2026-11-30)
		resp, err := svc.BuildSummary(context.Background(), 2, 0)
		if err != nil {
			t.Fatalf("BuildSummary error: %v", err)
		}
		if len(resp.AvailableWeeks) != 5 || len(resp.Weeks) != 2 {
			t.Fatalf("available=%d weeks=%d, want 5 and 2", len(resp.AvailableWeeks), len(resp.Weeks))
		}
		if resp.Weeks[1].StartDate != "2026-11-30" {
			t.Fatalf("latest week start = %s, want 2026-11-30", resp.Weeks[1].StartDate)
		}
		if resp.Weeks[1].Reports[0].ValueNumber == nil || *resp.Weeks[1].Reports[0].ValueNumber != 100.5 {
			t.Fatalf("unexpected report 0 parent value: %+v", resp.Weeks[1].Reports[0])
		}
	})

	t.Run("export xlsx all levels and 404 when no polygon", func(t *testing.T) {
		fname, raw, err := svc.ExportXlsx(context.Background(), "summary", "2026-11-30", 0)
		if err != nil {
			t.Fatalf("ExportXlsx summary error: %v", err)
		}
		if fname != "tko_svodka_2026-11-30.xlsx" {
			t.Fatalf("summary filename = %q", fname)
		}
		f, err := excelize.OpenReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("open summary xlsx: %v", err)
		}
		if f.GetSheetName(0) != "Сводка ТКО" {
			t.Fatalf("sheet = %q, want Сводка ТКО", f.GetSheetName(0))
		}
		a4, _ := f.GetCellValue("Сводка ТКО", "A4")
		b4, _ := f.GetCellValue("Сводка ТКО", "B4")
		c4, _ := f.GetCellValue("Сводка ТКО", "C4")
		if a4 != "Итого по всем" || b4 != "100.5" || c4 != "" {
			t.Fatalf("row 4 unexpected: A4=%q B4=%q C4=%q", a4, b4, c4)
		}
		_ = f.Close()

		// Non-summary без полигонов -> 404 polygon_not_found
		emptySvc := NewAnalyticsService(&mockPolygonRepo{}, aRepo, fixedClock{now: now})
		_, _, err = emptySvc.ExportXlsx(context.Background(), "day", "2026-11-30", 0)
		assertAPIError(t, err, 404, dto.ErrPolygonNotFound)
	})
}
