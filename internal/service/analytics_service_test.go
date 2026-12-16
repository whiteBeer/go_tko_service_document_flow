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
	dailyRecords    []repository.AnalyticsRecord
	machineryWorks  []repository.MachineryWorkRecord
	filledByPolygon map[int64]int
	minDate         *string
	maxDate         *string
	weeklyAgg       []repository.AnalyticsAggRow
	savedDaysIn     []repository.DaySaveInput
	savedReturn     int
}

func (m *mockAnalyticsRepo) FindByPolygonAndDateRange(context.Context, int64, string, string) ([]repository.AnalyticsRecord, error) {
	return m.dailyRecords, nil
}
func (m *mockAnalyticsRepo) FindMachineryWorksByPolygonAndDateRange(context.Context, int64, string, string) ([]repository.MachineryWorkRecord, error) {
	return m.machineryWorks, nil
}
func (m *mockAnalyticsRepo) CountFilledDaysByPolygon(context.Context, string, string) (map[int64]int, error) {
	return m.filledByPolygon, nil
}
func (m *mockAnalyticsRepo) FindMinMaxReportDates(context.Context) (*string, *string, error) {
	return m.minDate, m.maxDate, nil
}
func (m *mockAnalyticsRepo) AggregateWeeklyByPolygon(context.Context, string, string) ([]repository.AnalyticsAggRow, error) {
	return m.weeklyAgg, nil
}
func (m *mockAnalyticsRepo) SaveDays(_ context.Context, _ int64, days []repository.DaySaveInput, _ int64, _ time.Time) (int, error) {
	m.savedDaysIn = days
	return m.savedReturn, nil
}

type mockMachineryRepo struct {
	defaultsByPolygon map[int64][]repository.MachineryVehicle
	byID              map[int64]repository.MachineryVehicle
}

func (m *mockMachineryRepo) FindActiveDefaultsByPolygon(_ context.Context, polygonID int64) ([]repository.MachineryVehicle, error) {
	return m.defaultsByPolygon[polygonID], nil
}
func (m *mockMachineryRepo) FindByIDs(_ context.Context, ids []int64) (map[int64]repository.MachineryVehicle, error) {
	out := make(map[int64]repository.MachineryVehicle)
	for _, id := range ids {
		if v, ok := m.byID[id]; ok {
			out[id] = v
		}
	}
	return out, nil
}

func strPtr(s string) *string   { return &s }
func f64Ptr(v float64) *float64 { return &v }
func int64Ptr(v int64) *int64   { return &v }

func TestAnalyticsServiceWeekGridAndTotals(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	pRepo := &mockPolygonRepo{
		polygons: []repository.Polygon{{ID: 1, Name: "Полигон А", IsActive: true}},
		byID:     map[int64]*repository.Polygon{1: {ID: 1, Name: "Полигон А", IsActive: true}},
	}

	t.Run("week without saved machinery falls back to polygon defaults", func(t *testing.T) {
		aRepo := &mockAnalyticsRepo{
			filledByPolygon: map[int64]int{1: 2},
			dailyRecords: []repository.AnalyticsRecord{
				{
					PolygonID:           1,
					ReportDate:          "2026-12-07",
					GarbageTrucksVolume: strPtr("12.100"),
					Smoke:               strPtr("Склон"),
				},
				{
					PolygonID:           1,
					ReportDate:          "2026-12-08",
					GarbageTrucksVolume: strPtr("12.200"),
					Smoke:               strPtr("   "),
				},
			},
		}
		mRepo := &mockMachineryRepo{
			defaultsByPolygon: map[int64][]repository.MachineryVehicle{
				1: {{ID: 10, Name: "Бульдозер", IsActive: true, SortOrder: 1}},
			},
		}

		svc := NewAnalyticsService(pRepo, aRepo, mRepo, fixedClock{now: now})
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
		if len(resp.Metrics) != 12 {
			t.Fatalf("metrics len = %d, want 12 (without machinery_work)", len(resp.Metrics))
		}
		if len(resp.MachineryRows) != 1 || resp.MachineryRows[0].ID != 10 {
			t.Fatalf("expected prototype machinery row 10, got %+v", resp.MachineryRows)
		}
		if len(resp.Polygons) != 1 || resp.Polygons[0].FilledDays != 2 {
			t.Fatalf("expected polygon 1 filledDays=2, got %+v", resp.Polygons)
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
		if resp.Totals["smoke"] != "1" {
			t.Fatalf("smoke total = %q, want 1", resp.Totals["smoke"])
		}
	})

	t.Run("week with saved machinery returns saved order and ignores prototypes", func(t *testing.T) {
		aRepo := &mockAnalyticsRepo{
			machineryWorks: []repository.MachineryWorkRecord{
				{ReportDate: "2026-12-07", VehicleID: 2, VehicleName: "Трактор", IsActive: true, WorkSort: 1, Hours: "4.500"},
				{ReportDate: "2026-12-08", VehicleID: 5, VehicleName: "Погрузчик", IsActive: false, WorkSort: 0, Hours: "8.000"},
			},
		}
		mRepo := &mockMachineryRepo{
			defaultsByPolygon: map[int64][]repository.MachineryVehicle{
				1: {{ID: 10, Name: "Бульдозер", IsActive: true}},
			},
		}
		svc := NewAnalyticsService(pRepo, aRepo, mRepo, fixedClock{now: now})
		resp, err := svc.BuildWeekGrid(context.Background(), 1, "2026-12-07")
		if err != nil {
			t.Fatalf("BuildWeekGrid error: %v", err)
		}
		if len(resp.MachineryRows) != 2 || resp.MachineryRows[0].ID != 5 || resp.MachineryRows[1].ID != 2 {
			t.Fatalf("unexpected machinery rows order: %+v", resp.MachineryRows)
		}
		if resp.Days[0].MachineryValues["2"] != "4.5" || resp.Days[1].MachineryValues["5"] != "8" {
			t.Fatalf("unexpected machinery values: d0=%+v d1=%+v", resp.Days[0].MachineryValues, resp.Days[1].MachineryValues)
		}
	})
}

func TestAnalyticsServiceSaveWeekValidation(t *testing.T) {
	pRepo := &mockPolygonRepo{
		byID: map[int64]*repository.Polygon{1: {ID: 1, Name: "П1", IsActive: true}},
	}
	aRepo := &mockAnalyticsRepo{savedReturn: 1}
	mRepo := &mockMachineryRepo{
		byID: map[int64]repository.MachineryVehicle{
			2: {ID: 2, Name: "Трактор", IsActive: true},
			5: {ID: 5, Name: "Погрузчик", IsActive: true},
		},
	}
	svc := NewAnalyticsService(pRepo, aRepo, mRepo, fixedClock{now: time.Now().UTC()})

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

	t.Run("unknown machinery vehicle -> 400 tko_invalid_machinery_vehicle", func(t *testing.T) {
		_, err := svc.SaveWeek(context.Background(), map[string]any{
			"polygon_id": 1,
			"days":       map[string]any{"2026-12-07": map[string]any{}},
			"machinery_works": map[string]any{
				"2026-12-07": map[string]any{"999": "4"},
			},
		}, 5)
		assertAPIError(t, err, 400, dto.ErrTkoInvalidMachineryVehicle)
	})

	t.Run("valid payload with machinery sum, order, spaces and empty day", func(t *testing.T) {
		resp, err := svc.SaveWeek(context.Background(), map[string]any{
			"polygon_id": 1,
			"days": map[string]any{
				"2026-12-07": map[string]any{
					"garbage_trucks_volume": "1\u00a0234,5",
					"smoke":                 "  Склон  ",
				},
				"2026-12-08": map[string]any{
					"garbage_trucks_volume": "   ",
				},
				"2026-12-09": map[string]any{},
			},
			"machinery_works": map[string]any{
				"2026-12-07": map[string]any{"2": "4,25", "5": "8.5"},
				"2026-12-08": map[string]any{"2": "   "},
				"2026-12-09": map[string]any{"5": "0"},
			},
			"machinery_order": []any{5, 2},
		}, 5)
		if err != nil {
			t.Fatalf("SaveWeek error: %v", err)
		}
		if !resp.OK || resp.Saved != 1 {
			t.Fatalf("unexpected resp: %+v", resp)
		}
		if len(aRepo.savedDaysIn) != 3 {
			t.Fatalf("expected 3 validated days passed to repo, got %d", len(aRepo.savedDaysIn))
		}
		d0 := aRepo.savedDaysIn[0]
		if !d0.HasValue || *d0.Values["garbage_trucks_volume"] != "1234.500" || *d0.Values["smoke"] != "Склон" {
			t.Fatalf("unexpected day 0 values: %+v", d0)
		}
		if d0.MachinerySum == nil || *d0.MachinerySum != "12.750" {
			t.Fatalf("unexpected day 0 machinery sum: %v", d0.MachinerySum)
		}
		if len(d0.MachineryWorks) != 2 || d0.MachineryWorks[0].VehicleID != 5 || d0.MachineryWorks[0].SortOrder != 0 || d0.MachineryWorks[1].VehicleID != 2 || d0.MachineryWorks[1].SortOrder != 1 {
			t.Fatalf("unexpected day 0 machinery works: %+v", d0.MachineryWorks)
		}
		if aRepo.savedDaysIn[1].HasValue || aRepo.savedDaysIn[1].MachinerySum != nil {
			t.Fatalf("expected day 1 HasValue=false and MachinerySum=nil, got %+v", aRepo.savedDaysIn[1])
		}
		d2 := aRepo.savedDaysIn[2]
		if !d2.HasValue || d2.MachinerySum == nil || *d2.MachinerySum != "0.000" {
			t.Fatalf("expected day 2 with explicit 0 hours to have HasValue=true and sum 0.000, got %+v", d2)
		}
	})
}

func TestAnalyticsServiceCustomPeriodAndSummary(t *testing.T) {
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
				Smoke:               int64Ptr(3),
			},
		},
	}

	svc := NewAnalyticsService(pRepo, aRepo, &mockMachineryRepo{}, fixedClock{now: now})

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

	t.Run("summary paginates from latest week", func(t *testing.T) {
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

	t.Run("export xlsx summary and 404 when no polygon", func(t *testing.T) {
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

		emptySvc := NewAnalyticsService(&mockPolygonRepo{}, aRepo, &mockMachineryRepo{}, fixedClock{now: now})
		_, _, err = emptySvc.ExportXlsx(context.Background(), "day", "2026-11-30", 0)
		assertAPIError(t, err, 404, dto.ErrPolygonNotFound)
	})
}
