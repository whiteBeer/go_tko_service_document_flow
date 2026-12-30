package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"go_tko_service/internal/client"
	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

const (
	summaryDefaultLimit = 3
	summaryMaxLimit     = 26
	customPeriodMaxDays = 182
	exportPeriodMaxDays = 31
)

type analyticsPolygonStore interface {
	FindAll(ctx context.Context) ([]repository.Polygon, error)
	FindActive(ctx context.Context) ([]repository.Polygon, error)
	FindByID(ctx context.Context, id int64) (*repository.Polygon, error)
}

type analyticsMachineryStore interface {
	FindActiveDefaultsByPolygon(ctx context.Context, polygonID int64) ([]repository.MachineryVehicle, error)
	FindByIDs(ctx context.Context, ids []int64) (map[int64]repository.MachineryVehicle, error)
}

type analyticsStore interface {
	FindByPolygonAndDateRange(ctx context.Context, polygonID int64, fromDate, toDate string) ([]repository.AnalyticsRecord, error)
	FindByDateRange(ctx context.Context, fromDate, toDate string) ([]repository.AnalyticsRecord, error)
	FindMachineryWorksByPolygonAndDateRange(ctx context.Context, polygonID int64, fromDate, toDate string) ([]repository.MachineryWorkRecord, error)
	FindMachineryWorksByDateRange(ctx context.Context, fromDate, toDate string) ([]repository.MachineryWorkRecord, error)
	CountFilledDaysByPolygon(ctx context.Context, fromDate, toDate string) (map[int64]int, error)
	FindFilledDaysByPolygon(ctx context.Context, fromDate, toDate string) ([]repository.FilledDayRecord, error)
	FindMinMaxReportDates(ctx context.Context) (*string, *string, error)
	AggregateWeeklyByPolygon(ctx context.Context, fromDate, toDate string) ([]repository.AnalyticsAggRow, error)
	SaveDays(ctx context.Context, polygonID int64, days []repository.DaySaveInput, actorID int64, now time.Time) (int, error)
}

type AnalyticsService struct {
	polygonRepo   analyticsPolygonStore
	analyticsRepo analyticsStore
	machineryRepo analyticsMachineryStore
	dirClient     client.DirectoryClient
	clock         helper.Clock
}

func NewAnalyticsService(
	polygonRepo analyticsPolygonStore,
	analyticsRepo analyticsStore,
	machineryRepo analyticsMachineryStore,
	dirClient client.DirectoryClient,
	clock helper.Clock,
) *AnalyticsService {
	return &AnalyticsService{
		polygonRepo:   polygonRepo,
		analyticsRepo: analyticsRepo,
		machineryRepo: machineryRepo,
		dirClient:     dirClient,
		clock:         clock,
	}
}

// BuildWeekGrid строит недельную сетку по полигону + строки работы техники + итоги за неделю (GET /spa/api/tko/analytics).
// Если includeAuthor=true (ROLE_ADMIN), дополнительно подтягивает автора создания дня из directory_service.
// startWeekday задаёт день начала 7-дневной недели (по умолчанию time.Monday, для /tko-fill — time.Friday).
func (s *AnalyticsService) BuildWeekGrid(
	ctx context.Context,
	polygonID int64,
	week string,
	includeAuthor bool,
	startWeekday time.Weekday,
) (*dto.AnalyticsWeekGridResponse, error) {
	polygons, selected, err := s.resolveActivePolygons(ctx, polygonID)
	if err != nil {
		return nil, err
	}

	weekStart := helper.ResolveWeekStart(week, s.clock.Now(), startWeekday)
	weekEnd := weekStart.AddDate(0, 0, 6)

	days, machineryRows, totals, err := s.buildDaysAndTotals(ctx, selected, weekStart, includeAuthor)
	if err != nil {
		return nil, err
	}

	filledByPolygon, err := s.analyticsRepo.CountFilledDaysByPolygon(
		ctx,
		weekStart.Format("2006-01-02"),
		weekEnd.Format("2006-01-02"),
	)
	if err != nil {
		return nil, err
	}

	polygonRefs := toPolygonRefs(polygons)
	for i := range polygonRefs {
		polygonRefs[i].FilledDays = filledByPolygon[polygonRefs[i].ID]
	}

	var selectedID *int64
	if selected != nil {
		id := selected.ID
		selectedID = &id
	}

	return &dto.AnalyticsWeekGridResponse{
		Polygons:          polygonRefs,
		SelectedPolygonID: selectedID,
		Week:              weekStart.Format("2006-01-02"),
		WeekLabel:         fmt.Sprintf("%s — %s", weekStart.Format("02.01"), weekEnd.Format("02.01")),
		PrevWeek:          weekStart.AddDate(0, 0, -7).Format("2006-01-02"),
		NextWeek:          weekStart.AddDate(0, 0, 7).Format("2006-01-02"),
		Metrics:           dto.TkoMetrics,
		MachineryRows:     machineryRows,
		Days:              days,
		Totals:            totals,
	}, nil
}

// BuildWeekFilledPolygons возвращает по каждой неделе Пт–Чт количество активных полигонов с данными
// и общее число активных полигонов (GET /spa/api/tko/analytics/filled-polygons).
func (s *AnalyticsService) BuildWeekFilledPolygons(
	ctx context.Context,
	startDateRaw, endDateRaw string,
) (*dto.AnalyticsFilledPolygonsResponse, error) {
	startStr := strings.TrimSpace(startDateRaw)
	endStr := strings.TrimSpace(endDateRaw)
	if startStr == "" || endStr == "" {
		return nil, dto.BadRequest(dto.ErrStartAndEndDateRequired)
	}

	startDate, okStart := helper.ParseStrictDate(startStr, time.UTC)
	endDate, okEnd := helper.ParseStrictDate(endStr, time.UTC)
	if !okStart || !okEnd {
		return nil, dto.BadRequest(dto.ErrInvalidDateFormat)
	}

	if startDate.After(endDate) {
		return nil, dto.BadRequest(dto.ErrInvalidDateRange)
	}

	periodDays := helper.CalendarDaysInclusive(startDate, endDate)
	if periodDays > customPeriodMaxDays {
		return nil, dto.NewAPIErrorWithExtra(400, dto.ErrPeriodTooLong, map[string]any{
			"maxDays": customPeriodMaxDays,
		})
	}

	polygons, err := s.polygonRepo.FindActive(ctx)
	if err != nil {
		return nil, err
	}

	activeIDs := make(map[int64]struct{}, len(polygons))
	for _, polygon := range polygons {
		activeIDs[polygon.ID] = struct{}{}
	}

	firstWeek := helper.WeekStartOf(startDate, time.Friday)
	lastWeek := helper.WeekStartOf(endDate, time.Friday)
	queryEnd := lastWeek.AddDate(0, 0, 6)

	filledDays, err := s.analyticsRepo.FindFilledDaysByPolygon(
		ctx,
		firstWeek.Format("2006-01-02"),
		queryEnd.Format("2006-01-02"),
	)
	if err != nil {
		return nil, err
	}

	filledByWeek := make(map[string]map[int64]struct{})
	for _, rec := range filledDays {
		if _, ok := activeIDs[rec.PolygonID]; !ok {
			continue
		}
		reportDate, ok := helper.ParseStrictDate(rec.ReportDate, time.UTC)
		if !ok {
			continue
		}
		weekKey := helper.WeekStartOf(reportDate, time.Friday).Format("2006-01-02")
		if filledByWeek[weekKey] == nil {
			filledByWeek[weekKey] = make(map[int64]struct{})
		}
		filledByWeek[weekKey][rec.PolygonID] = struct{}{}
	}

	weeks := make([]dto.AnalyticsWeekPolygonCount, 0)
	for cursor := firstWeek; !cursor.After(lastWeek); cursor = cursor.AddDate(0, 0, 7) {
		weekKey := cursor.Format("2006-01-02")
		weeks = append(weeks, dto.AnalyticsWeekPolygonCount{
			Week:           weekKey,
			FilledPolygons: len(filledByWeek[weekKey]),
			TotalPolygons:  len(polygons),
		})
	}

	return &dto.AnalyticsFilledPolygonsResponse{Weeks: weeks}, nil
}

// SaveWeek валидирует и транзакционно сохраняет форму ввода ТКО и часы по видам техники (PUT /spa/api/tko/analytics).
func (s *AnalyticsService) SaveWeek(ctx context.Context, body map[string]any, actorID int64) (*dto.AnalyticsSaveResponse, error) {
	rawDays, _ := body["days"].(map[string]any)
	rawMachineryWorks, hasMachineryWorks := body["machinery_works"].(map[string]any)
	if !hasMachineryWorks && body["machinery_works"] != nil {
		return nil, dto.BadRequest(dto.ErrTkoEmptyPayload)
	}
	if len(rawDays) == 0 && len(rawMachineryWorks) == 0 {
		return nil, dto.BadRequest(dto.ErrTkoEmptyPayload)
	}

	polygonID, ok := helper.ParsePositiveInt64(body["polygon_id"])
	if !ok {
		return nil, dto.NotFound(dto.ErrPolygonNotFound)
	}
	polygon, err := s.polygonRepo.FindByID(ctx, polygonID)
	if err != nil {
		return nil, err
	}
	if polygon == nil {
		return nil, dto.NotFound(dto.ErrPolygonNotFound)
	}

	orderByVehicleID := make(map[int64]int)
	if rawOrder, exists := body["machinery_order"]; exists && rawOrder != nil {
		orderSlice, ok := rawOrder.([]any)
		if !ok {
			return nil, dto.BadRequest(dto.ErrTkoInvalidMachineryVehicle)
		}
		for _, rawID := range orderSlice {
			vid, okID := helper.ParsePositiveInt64(rawID)
			if !okID {
				return nil, dto.BadRequest(dto.ErrTkoInvalidMachineryVehicle)
			}
			if _, seen := orderByVehicleID[vid]; !seen {
				orderByVehicleID[vid] = len(orderByVehicleID)
			}
		}
	}

	// Собираем и сортируем все уникальные даты из days и machinery_works
	dateSet := make(map[string]struct{}, len(rawDays)+len(rawMachineryWorks))
	for dateStr := range rawDays {
		dateSet[dateStr] = struct{}{}
	}
	for dateStr := range rawMachineryWorks {
		dateSet[dateStr] = struct{}{}
	}
	dateKeys := make([]string, 0, len(dateSet))
	for dateStr := range dateSet {
		dateKeys = append(dateKeys, dateStr)
	}
	sort.Strings(dateKeys)

	referencedVehicleSet := make(map[int64]struct{})
	validated := make([]repository.DaySaveInput, 0, len(dateKeys))

	for _, dateStr := range dateKeys {
		if _, validDate := helper.ParseStrictDate(dateStr, time.UTC); !validDate {
			return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidDate, map[string]any{"date": dateStr})
		}

		dayMap, _ := rawDays[dateStr].(map[string]any)
		dayMachMap, hasDayMach := rawMachineryWorks[dateStr].(map[string]any)
		if dayMap == nil && !hasDayMach {
			continue
		}

		values := make(map[string]*string, len(dto.TkoMetrics))
		hasValue := false

		for _, metric := range dto.TkoMetrics {
			var rawVal any
			if dayMap != nil {
				rawVal = dayMap[metric.Key]
			}
			strVal, okStr := rawMetricToString(rawVal)
			if !okStr {
				return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidNumber, map[string]any{
					"date":   dateStr,
					"metric": metric.Key,
					"value":  fmt.Sprint(rawVal),
				})
			}

			trimmed := strings.TrimSpace(strVal)
			if trimmed == "" {
				values[metric.Key] = nil
				continue
			}

			if metric.Type == "num" {
				parsed, validNum := helper.ParseTkoNumber(trimmed)
				if !validNum {
					return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidNumber, map[string]any{
						"date":   dateStr,
						"metric": metric.Key,
						"value":  trimmed,
					})
				}
				values[metric.Key] = parsed
				if parsed != nil {
					hasValue = true
				}
			} else {
				valCopy := trimmed
				values[metric.Key] = &valCopy
				hasValue = true
			}
		}

		var dayMachWorks []repository.MachineryWorkSaveInput
		var machSumFloat float64

		if hasDayMach && len(dayMachMap) > 0 {
			vidKeys := make([]string, 0, len(dayMachMap))
			for k := range dayMachMap {
				vidKeys = append(vidKeys, k)
			}
			sort.Strings(vidKeys)

			for _, vidStr := range vidKeys {
				vid, okID := helper.ParsePositiveInt64(vidStr)
				if !okID {
					return nil, dto.BadRequest(dto.ErrTkoInvalidMachineryVehicle)
				}
				rawVal := dayMachMap[vidStr]
				strVal, okStr := rawMetricToString(rawVal)
				if !okStr {
					return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidNumber, map[string]any{
						"date":                 dateStr,
						"metric":               fmt.Sprintf("machinery_%d", vid),
						"machinery_vehicle_id": vid,
						"value":                fmt.Sprint(rawVal),
					})
				}
				trimmed := strings.TrimSpace(strVal)
				if trimmed == "" {
					continue
				}
				parsed, validNum := helper.ParseTkoNumber(trimmed)
				if !validNum || parsed == nil {
					return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidNumber, map[string]any{
						"date":                 dateStr,
						"metric":               fmt.Sprintf("machinery_%d", vid),
						"machinery_vehicle_id": vid,
						"value":                trimmed,
					})
				}
				num, err := strconv.ParseFloat(*parsed, 64)
				if err != nil {
					return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidNumber, map[string]any{
						"date":                 dateStr,
						"metric":               fmt.Sprintf("machinery_%d", vid),
						"machinery_vehicle_id": vid,
						"value":                trimmed,
					})
				}

				sortOrder, hasOrder := orderByVehicleID[vid]
				if !hasOrder {
					sortOrder = len(orderByVehicleID)
					orderByVehicleID[vid] = sortOrder
				}

				referencedVehicleSet[vid] = struct{}{}
				dayMachWorks = append(dayMachWorks, repository.MachineryWorkSaveInput{
					VehicleID: vid,
					Hours:     *parsed,
					SortOrder: sortOrder,
				})
				machSumFloat += num
				hasValue = true
			}
		}

		sort.Slice(dayMachWorks, func(i, j int) bool {
			if dayMachWorks[i].SortOrder != dayMachWorks[j].SortOrder {
				return dayMachWorks[i].SortOrder < dayMachWorks[j].SortOrder
			}
			return dayMachWorks[i].VehicleID < dayMachWorks[j].VehicleID
		})

		var machinerySum *string
		if len(dayMachWorks) > 0 {
			rounded := helper.Round3(machSumFloat)
			if rounded >= helper.MaxNumericValue {
				return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidNumber, map[string]any{
					"date":   dateStr,
					"metric": "machinery_work",
				})
			}
			formatted := strconv.FormatFloat(rounded, 'f', 3, 64)
			machinerySum = &formatted
		}

		validated = append(validated, repository.DaySaveInput{
			ReportDate:     dateStr,
			HasValue:       hasValue,
			Values:         values,
			MachineryWorks: dayMachWorks,
			MachinerySum:   machinerySum,
		})
	}

	// Проверяем, что все переданные виды техники существуют в справочнике
	if len(referencedVehicleSet) > 0 && s.machineryRepo != nil {
		ids := make([]int64, 0, len(referencedVehicleSet))
		for id := range referencedVehicleSet {
			ids = append(ids, id)
		}
		found, err := s.machineryRepo.FindByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		if len(found) != len(ids) {
			return nil, dto.BadRequest(dto.ErrTkoInvalidMachineryVehicle)
		}
	}

	saved, err := s.analyticsRepo.SaveDays(ctx, polygon.ID, validated, actorID, s.clock.Now())
	if err != nil {
		return nil, err
	}

	return &dto.AnalyticsSaveResponse{
		OK:    true,
		Saved: saved,
	}, nil
}

// BuildSummary возвращает календарь недель + агрегаты по неделям с разбивкой по полигонам (GET /spa/api/tko/analytics/summary).
func (s *AnalyticsService) BuildSummary(ctx context.Context, limit, offset int) (*dto.AnalyticsSummaryResponse, error) {
	if limit < 1 {
		limit = summaryDefaultLimit
	} else if limit > summaryMaxLimit {
		limit = summaryMaxLimit
	}
	if offset < 0 {
		offset = 0
	}

	availableWeeks, err := s.findAvailableWeeks(ctx)
	if err != nil {
		return nil, err
	}

	polygons, err := s.polygonRepo.FindActive(ctx)
	if err != nil {
		return nil, err
	}

	pageWeeks := paginateWeeks(availableWeeks, limit, offset)
	if len(pageWeeks) == 0 || len(polygons) == 0 {
		return &dto.AnalyticsSummaryResponse{
			AvailableWeeks: availableWeeks,
			Weeks:          []dto.AnalyticsSummaryWeek{},
		}, nil
	}

	rows, err := s.analyticsRepo.AggregateWeeklyByPolygon(
		ctx,
		pageWeeks[0].StartDate,
		pageWeeks[len(pageWeeks)-1].EndDate,
	)
	if err != nil {
		return nil, err
	}

	byWeekPolygon := make(map[string]map[int64]repository.AnalyticsAggRow)
	for _, row := range rows {
		if _, ok := byWeekPolygon[row.Bucket]; !ok {
			byWeekPolygon[row.Bucket] = make(map[int64]repository.AnalyticsAggRow)
		}
		byWeekPolygon[row.Bucket][row.PolygonID] = row
	}

	weeks := make([]dto.AnalyticsSummaryWeek, 0, len(pageWeeks))
	for _, w := range pageWeeks {
		polyRows := byWeekPolygon[w.StartDate]
		weeks = append(weeks, dto.AnalyticsSummaryWeek{
			StartDate: w.StartDate,
			EndDate:   w.EndDate,
			Reports:   buildSummarySeries(polyRows, polygons),
		})
	}

	return &dto.AnalyticsSummaryResponse{
		AvailableWeeks: availableWeeks,
		Weeks:          weeks,
	}, nil
}

// BuildWeekSummary возвращает недельную сводку по всем активным полигонам (GET /spa/api/tko/analytics/week).
func (s *AnalyticsService) BuildWeekSummary(ctx context.Context, week string) (*dto.AnalyticsWeekSummaryResponse, error) {
	polygons, err := s.polygonRepo.FindActive(ctx)
	if err != nil {
		return nil, err
	}

	monday := helper.ResolveMonday(week, s.clock.Now())
	sunday := monday.AddDate(0, 0, 6)

	aggRows, err := s.analyticsRepo.AggregateWeeklyByPolygon(
		ctx,
		monday.Format("2006-01-02"),
		sunday.Format("2006-01-02"),
	)
	if err != nil {
		return nil, err
	}

	byPolygon := make(map[int64]repository.AnalyticsAggRow, len(aggRows))
	for _, row := range aggRows {
		byPolygon[row.PolygonID] = row
	}

	totalsSum := make(map[string]float64, len(dto.TkoMetrics))
	totalsHas := make(map[string]bool, len(dto.TkoMetrics))

	rows := make([]dto.AnalyticsWeekPolygonRow, 0, len(polygons))
	for _, poly := range polygons {
		agg, hasRow := byPolygon[poly.ID]
		values := make(map[string]*float64, len(dto.TkoMetrics))

		for _, m := range dto.TkoMetrics {
			if !hasRow {
				values[m.Key] = nil
				continue
			}
			valPtr := agg.MetricFloat(m.Key)
			if valPtr != nil {
				rounded := helper.Round3(*valPtr)
				totalsSum[m.Key] += rounded
				totalsHas[m.Key] = true
				values[m.Key] = &rounded
			} else {
				values[m.Key] = nil
			}
		}

		rows = append(rows, dto.AnalyticsWeekPolygonRow{
			PolygonID: poly.ID,
			Name:      poly.Name,
			Values:    values,
		})
	}

	totals := make(map[string]*float64, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		if totalsHas[m.Key] {
			v := helper.Round3(totalsSum[m.Key])
			totals[m.Key] = &v
		} else {
			totals[m.Key] = nil
		}
	}

	metrics := make([]dto.AnalyticsWeekMetric, 0, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		aggType := "sum"
		if m.Type == "text" {
			aggType = "daysCount"
		}
		metrics = append(metrics, dto.AnalyticsWeekMetric{
			Key:  m.Key,
			Name: m.Name,
			Unit: m.Unit,
			Agg:  aggType,
		})
	}

	return &dto.AnalyticsWeekSummaryResponse{
		Week: dto.AnalyticsWeekRange{
			Start: monday.Format("2006-01-02"),
			End:   sunday.Format("2006-01-02"),
			Prev:  monday.AddDate(0, 0, -7).Format("2006-01-02"),
			Next:  monday.AddDate(0, 0, 7).Format("2006-01-02"),
		},
		Metrics: metrics,
		Rows:    rows,
		Totals:  totals,
	}, nil
}

// BuildCustomPeriod возвращает суточную сетку за произвольный период (макс. 182 дня).
func (s *AnalyticsService) BuildCustomPeriod(
	ctx context.Context,
	polygonID int64,
	startDateRaw, endDateRaw string,
) (*dto.AnalyticsCustomPeriodResponse, error) {
	startStr := strings.TrimSpace(startDateRaw)
	endStr := strings.TrimSpace(endDateRaw)
	if startStr == "" || endStr == "" {
		return nil, dto.BadRequest(dto.ErrStartAndEndDateRequired)
	}

	startDate, okStart := helper.ParseStrictDate(startStr, time.UTC)
	endDate, okEnd := helper.ParseStrictDate(endStr, time.UTC)
	if !okStart || !okEnd {
		return nil, dto.BadRequest(dto.ErrInvalidDateFormat)
	}

	if startDate.After(endDate) {
		return nil, dto.BadRequest(dto.ErrInvalidDateRange)
	}

	periodDays := helper.CalendarDaysInclusive(startDate, endDate)
	if periodDays > customPeriodMaxDays {
		return nil, dto.NewAPIErrorWithExtra(400, dto.ErrPeriodTooLong, map[string]any{
			"maxDays": customPeriodMaxDays,
		})
	}

	polygons, selected, err := s.resolveActivePolygons(ctx, polygonID)
	if err != nil {
		return nil, err
	}

	byDate := make(map[string]repository.AnalyticsRecord)
	if selected != nil {
		records, err := s.analyticsRepo.FindByPolygonAndDateRange(
			ctx, selected.ID, startDate.Format("2006-01-02"), endDate.Format("2006-01-02"),
		)
		if err != nil {
			return nil, err
		}
		for _, rec := range records {
			byDate[rec.ReportDate] = rec
		}
	}

	days := make([]dto.AnalyticsDay, 0, periodDays)
	for cursor := startDate; !cursor.After(endDate); cursor = cursor.AddDate(0, 0, 1) {
		key := cursor.Format("2006-01-02")
		rec, hasRec := byDate[key]
		dowIdx := (int(cursor.Weekday()) + 6) % 7

		values := make(map[string]string, len(dto.TkoMetrics))
		for _, m := range dto.TkoMetrics {
			var raw *string
			if hasRec {
				raw = rec.MetricRaw(m.Key)
			}
			values[m.Key] = formatDailyMetric(raw, m.Type)
		}

		days = append(days, dto.AnalyticsDay{
			Date:   key,
			Dow:    dto.TkoDOW[dowIdx],
			Short:  cursor.Format("02.01"),
			Values: values,
		})
	}

	var selectedID *int64
	if selected != nil {
		id := selected.ID
		selectedID = &id
	}

	return &dto.AnalyticsCustomPeriodResponse{
		Polygons:          toPolygonRefs(polygons),
		SelectedPolygonID: selectedID,
		StartDate:         startDate.Format("2006-01-02"),
		EndDate:           endDate.Format("2006-01-02"),
		PeriodLabel:       fmt.Sprintf("%s — %s", startDate.Format("02.01"), endDate.Format("02.01")),
		Metrics:           dto.TkoMetrics,
		Days:              days,
	}, nil
}

// ExportXlsx формирует сводный отчёт ТКО (.xlsx) по диапазону дат (до 31 календарного дня включительно),
// включая только заполненные полигоны (GET /spa/api/tko/analytics/export?startDate=&endDate=).
func (s *AnalyticsService) ExportXlsx(
	ctx context.Context,
	startDateRaw, endDateRaw string,
) (string, []byte, error) {
	startStr := strings.TrimSpace(startDateRaw)
	endStr := strings.TrimSpace(endDateRaw)
	if startStr == "" || endStr == "" {
		return "", nil, dto.BadRequest(dto.ErrStartAndEndDateRequired)
	}

	startDate, okStart := helper.ParseStrictDate(startStr, time.UTC)
	endDate, okEnd := helper.ParseStrictDate(endStr, time.UTC)
	if !okStart || !okEnd {
		return "", nil, dto.BadRequest(dto.ErrInvalidDateFormat)
	}

	if startDate.After(endDate) {
		return "", nil, dto.BadRequest(dto.ErrInvalidDateRange)
	}

	periodDays := helper.CalendarDaysInclusive(startDate, endDate)
	if periodDays > exportPeriodMaxDays {
		return "", nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoExportPeriodTooLong, map[string]any{
			"maxDays": exportPeriodMaxDays,
		})
	}

	polygons, err := s.polygonRepo.FindAll(ctx)
	if err != nil {
		return "", nil, err
	}

	records, err := s.analyticsRepo.FindByDateRange(ctx, startStr, endStr)
	if err != nil {
		return "", nil, err
	}

	works, err := s.analyticsRepo.FindMachineryWorksByDateRange(ctx, startStr, endStr)
	if err != nil {
		return "", nil, err
	}

	dates := make([]time.Time, 0, periodDays)
	dateIdx := make(map[string]int, periodDays)
	for i := 0; i < periodDays; i++ {
		d := startDate.AddDate(0, 0, i)
		dates = append(dates, d)
		dateIdx[d.Format("2006-01-02")] = i
	}

	numMetrics := make([]dto.MetricDef, 0, len(dto.TkoMetrics))
	metricLabels := make([]string, 0, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		if m.Type == "num" {
			numMetrics = append(numMetrics, m)
			metricLabels = append(metricLabels, m.Label)
		}
	}

	recordsByPolygon := make(map[int64][]repository.AnalyticsRecord)
	for _, rec := range records {
		recordsByPolygon[rec.PolygonID] = append(recordsByPolygon[rec.PolygonID], rec)
	}

	worksByPolygon := make(map[int64][]repository.MachineryWorkRecord)
	for _, w := range works {
		worksByPolygon[w.PolygonID] = append(worksByPolygon[w.PolygonID], w)
	}

	reportPolygons := make([]helper.TkoReportPolygon, 0, len(polygons))
	for _, poly := range polygons {
		polyRecords := recordsByPolygon[poly.ID]
		polyWorks := worksByPolygon[poly.ID]
		if len(polyRecords) == 0 && len(polyWorks) == 0 {
			continue
		}

		hasData := false
		metricValues := make([][]*float64, len(numMetrics))
		for mIdx := range numMetrics {
			metricValues[mIdx] = make([]*float64, periodDays)
		}

		for _, rec := range polyRecords {
			dIdx, ok := dateIdx[rec.ReportDate]
			if !ok {
				continue
			}
			for mIdx, m := range numMetrics {
				raw := rec.MetricRaw(m.Key)
				if raw == nil || *raw == "" {
					continue
				}
				num, err := strconv.ParseFloat(*raw, 64)
				if err != nil {
					continue
				}
				v := helper.Round3(num)
				metricValues[mIdx][dIdx] = &v
				hasData = true
			}
		}

		var machRows []helper.TkoReportMachineryRow
		if len(polyWorks) > 0 {
			type machMeta struct {
				vehicleID   int64
				name        string
				minWorkSort int
				vehicleSort int
				values      []*float64
			}
			byVehicle := make(map[int64]*machMeta)
			for _, w := range polyWorks {
				dIdx, ok := dateIdx[w.ReportDate]
				if !ok {
					continue
				}
				num, err := strconv.ParseFloat(w.Hours, 64)
				if err != nil {
					continue
				}
				meta, exists := byVehicle[w.VehicleID]
				if !exists {
					meta = &machMeta{
						vehicleID:   w.VehicleID,
						name:        w.VehicleName,
						minWorkSort: w.WorkSort,
						vehicleSort: w.VehicleSort,
						values:      make([]*float64, periodDays),
					}
					byVehicle[w.VehicleID] = meta
				} else if w.WorkSort < meta.minWorkSort {
					meta.minWorkSort = w.WorkSort
				}
				v := helper.Round3(num)
				meta.values[dIdx] = &v
				hasData = true
			}

			metas := make([]*machMeta, 0, len(byVehicle))
			for _, m := range byVehicle {
				metas = append(metas, m)
			}
			sort.Slice(metas, func(i, j int) bool {
				if metas[i].minWorkSort != metas[j].minWorkSort {
					return metas[i].minWorkSort < metas[j].minWorkSort
				}
				if metas[i].vehicleSort != metas[j].vehicleSort {
					return metas[i].vehicleSort < metas[j].vehicleSort
				}
				if metas[i].name != metas[j].name {
					return metas[i].name < metas[j].name
				}
				return metas[i].vehicleID < metas[j].vehicleID
			})

			machRows = make([]helper.TkoReportMachineryRow, 0, len(metas))
			for _, m := range metas {
				machRows = append(machRows, helper.TkoReportMachineryRow{
					Label:  fmt.Sprintf("%s (ч)", m.name),
					Values: m.values,
				})
			}
		}

		if !hasData {
			continue
		}

		reportPolygons = append(reportPolygons, helper.TkoReportPolygon{
			Name:         poly.Name,
			GpsLat:       poly.GpsLat,
			GpsLng:       poly.GpsLng,
			MetricValues: metricValues,
			Machinery:    machRows,
		})
	}

	if len(reportPolygons) == 0 {
		return "", nil, dto.BadRequest(dto.ErrTkoExportEmpty)
	}

	data, err := helper.BuildTkoReportXlsx(helper.TkoReportSpec{
		StartDate:             startDate,
		EndDate:               endDate,
		Dates:                 dates,
		MetricLabels:          metricLabels,
		MachinerySummaryLabel: "Работа техники (ч)",
		Polygons:              reportPolygons,
	})
	if err != nil {
		return "", nil, err
	}

	filename := fmt.Sprintf("tko_otchet_%s_%s.xlsx", startStr, endStr)
	return filename, data, nil
}

func (s *AnalyticsService) resolveActivePolygons(ctx context.Context, polygonID int64) ([]repository.Polygon, *repository.Polygon, error) {
	polygons, err := s.polygonRepo.FindActive(ctx)
	if err != nil {
		return nil, nil, err
	}

	var selected *repository.Polygon
	if polygonID > 0 {
		selected, err = s.polygonRepo.FindByID(ctx, polygonID)
		if err != nil {
			return nil, nil, err
		}
	}
	if selected == nil && len(polygons) > 0 {
		p := polygons[0]
		selected = &p
	}

	return polygons, selected, nil
}

func (s *AnalyticsService) buildDaysAndTotals(
	ctx context.Context,
	polygon *repository.Polygon,
	weekStart time.Time,
	includeAuthor bool,
) ([]dto.AnalyticsDay, []dto.AnalyticsMachineryRow, map[string]string, error) {
	byDate := make(map[string]repository.AnalyticsRecord)
	machineryByDate := make(map[string]map[string]string)
	machineryRows := make([]dto.AnalyticsMachineryRow, 0)

	if polygon != nil {
		fromDate := weekStart.Format("2006-01-02")
		toDate := weekStart.AddDate(0, 0, 6).Format("2006-01-02")

		records, err := s.analyticsRepo.FindByPolygonAndDateRange(ctx, polygon.ID, fromDate, toDate)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, rec := range records {
			byDate[rec.ReportDate] = rec
		}

		works, err := s.analyticsRepo.FindMachineryWorksByPolygonAndDateRange(ctx, polygon.ID, fromDate, toDate)
		if err != nil {
			return nil, nil, nil, err
		}

		if len(works) > 0 {
			type weekVehicleMeta struct {
				row         dto.AnalyticsMachineryRow
				minWorkSort int
				vehicleSort int
			}
			metaByID := make(map[int64]*weekVehicleMeta)
			for _, w := range works {
				if machineryByDate[w.ReportDate] == nil {
					machineryByDate[w.ReportDate] = make(map[string]string)
				}
				machineryByDate[w.ReportDate][strconv.FormatInt(w.VehicleID, 10)] = helper.NormalizeNumberString(w.Hours)

				if meta, exists := metaByID[w.VehicleID]; exists {
					if w.WorkSort < meta.minWorkSort {
						meta.minWorkSort = w.WorkSort
						meta.row.SortOrder = w.WorkSort
					}
				} else {
					metaByID[w.VehicleID] = &weekVehicleMeta{
						row: dto.AnalyticsMachineryRow{
							ID:        w.VehicleID,
							Name:      w.VehicleName,
							IsActive:  w.IsActive,
							SortOrder: w.WorkSort,
						},
						minWorkSort: w.WorkSort,
						vehicleSort: w.VehicleSort,
					}
				}
			}

			metas := make([]*weekVehicleMeta, 0, len(metaByID))
			for _, m := range metaByID {
				metas = append(metas, m)
			}
			sort.Slice(metas, func(i, j int) bool {
				if metas[i].minWorkSort != metas[j].minWorkSort {
					return metas[i].minWorkSort < metas[j].minWorkSort
				}
				if metas[i].vehicleSort != metas[j].vehicleSort {
					return metas[i].vehicleSort < metas[j].vehicleSort
				}
				if metas[i].row.Name != metas[j].row.Name {
					return metas[i].row.Name < metas[j].row.Name
				}
				return metas[i].row.ID < metas[j].row.ID
			})
			for _, m := range metas {
				machineryRows = append(machineryRows, m.row)
			}
		} else if s.machineryRepo != nil {
			defaults, err := s.machineryRepo.FindActiveDefaultsByPolygon(ctx, polygon.ID)
			if err != nil {
				return nil, nil, nil, err
			}
			for _, d := range defaults {
				machineryRows = append(machineryRows, dto.AnalyticsMachineryRow{
					ID:        d.ID,
					Name:      d.Name,
					IsActive:  d.IsActive,
					SortOrder: d.SortOrder,
				})
			}
		}
	}

	usersMap := make(map[int64]client.User)
	if includeAuthor && s.dirClient != nil && len(byDate) > 0 {
		authorIDs := make([]int64, 0, len(byDate))
		for _, rec := range byDate {
			if rec.CreatedByID != nil && *rec.CreatedByID > 0 {
				authorIDs = append(authorIDs, *rec.CreatedByID)
			}
		}
		if len(authorIDs) > 0 {
			if fetched, err := s.dirClient.GetUsersByIDs(ctx, authorIDs); err != nil {
				slog.Warn("directory_service недоступен при чтении авторов дней ТКО, используем заглушки", "error", err)
			} else {
				usersMap = fetched
			}
		}
	}

	days := make([]dto.AnalyticsDay, 0, 7)
	sums := make(map[string]float64, len(dto.TkoMetrics))
	counts := make(map[string]int, len(dto.TkoMetrics))

	for i := 0; i < 7; i++ {
		date := weekStart.AddDate(0, 0, i)
		key := date.Format("2006-01-02")
		dowIdx := (int(date.Weekday()) + 6) % 7
		rec, hasRec := byDate[key]

		values := make(map[string]string, len(dto.TkoMetrics))
		for _, m := range dto.TkoMetrics {
			var raw *string
			if hasRec {
				raw = rec.MetricRaw(m.Key)
			}
			if m.Type == "num" {
				valStr := formatDailyMetric(raw, "num")
				values[m.Key] = valStr
				if raw != nil && *raw != "" {
					if num, err := strconv.ParseFloat(*raw, 64); err == nil {
						sums[m.Key] += num
					}
				}
			} else {
				text := ""
				if raw != nil {
					text = *raw
				}
				values[m.Key] = text
				if strings.TrimSpace(text) != "" {
					counts[m.Key]++
				}
			}
		}

		machVals := make(map[string]string, len(machineryRows))
		for _, mr := range machineryRows {
			vidStr := strconv.FormatInt(mr.ID, 10)
			if byVid := machineryByDate[key]; byVid != nil {
				machVals[vidStr] = byVid[vidStr]
			} else {
				machVals[vidStr] = ""
			}
		}

		day := dto.AnalyticsDay{
			Date:            key,
			Dow:             dto.TkoDOW[dowIdx],
			Short:           date.Format("02.01"),
			Values:          values,
			MachineryValues: machVals,
		}
		if includeAuthor && hasRec {
			day.CreatedBy = resolveAnalyticsAuthorRef(rec.CreatedByID, usersMap)
			day.CreatedAt = helper.FormatUTCTime(rec.CreatedAt)
			day.UpdatedAt = helper.FormatUTCTime(rec.UpdatedAt)
		}
		days = append(days, day)
	}

	totals := make(map[string]string, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		if m.Type == "num" {
			totals[m.Key] = helper.FormatSumFloat(sums[m.Key])
		} else {
			totals[m.Key] = strconv.Itoa(counts[m.Key])
		}
	}

	return days, machineryRows, totals, nil
}

func (s *AnalyticsService) findAvailableWeeks(ctx context.Context) ([]dto.AnalyticsWeekBounds, error) {
	minDateStr, maxDateStr, err := s.analyticsRepo.FindMinMaxReportDates(ctx)
	if err != nil {
		return nil, err
	}
	if minDateStr == nil || maxDateStr == nil {
		return []dto.AnalyticsWeekBounds{}, nil
	}

	minDate, ok1 := helper.ParseStrictDate(*minDateStr, time.UTC)
	maxDate, ok2 := helper.ParseStrictDate(*maxDateStr, time.UTC)
	if !ok1 || !ok2 {
		return []dto.AnalyticsWeekBounds{}, nil
	}

	from := helper.MondayOf(minDate)
	to := helper.MondayOf(maxDate).AddDate(0, 0, 6)

	weeks := make([]dto.AnalyticsWeekBounds, 0)
	for cursor := from; !cursor.After(to); cursor = cursor.AddDate(0, 0, 7) {
		weeks = append(weeks, dto.AnalyticsWeekBounds{
			StartDate: cursor.Format("2006-01-02"),
			EndDate:   cursor.AddDate(0, 0, 6).Format("2006-01-02"),
		})
	}
	return weeks, nil
}

func buildSummarySeries(polyRows map[int64]repository.AnalyticsAggRow, polygons []repository.Polygon) []dto.AnalyticsReportNode {
	series := make([]dto.AnalyticsReportNode, 0, len(dto.TkoSummaryMetrics))

	for _, m := range dto.TkoSummaryMetrics {
		children := make([]dto.AnalyticsReportChildNode, 0, len(polygons))
		parentTotal := 0.0
		hasParent := false

		for _, poly := range polygons {
			var val *float64
			if agg, ok := polyRows[poly.ID]; ok {
				if rawVal := agg.MetricFloat(m.Key); rawVal != nil {
					rounded := helper.Round3(*rawVal)
					val = &rounded
					hasParent = true
					parentTotal += rounded
				}
			}

			children = append(children, dto.AnalyticsReportChildNode{
				MetricKey:   fmt.Sprintf("%s_%d", m.Key, poly.ID),
				Name:        poly.Name,
				Unit:        m.Unit,
				ValueNumber: val,
			})
		}

		var parentVal *float64
		if hasParent {
			rounded := helper.Round3(parentTotal)
			parentVal = &rounded
		}

		series = append(series, dto.AnalyticsReportNode{
			MetricKey:   m.Key,
			Name:        m.Name,
			Unit:        m.Unit,
			ValueNumber: parentVal,
			Children:    children,
		})
	}

	return series
}

func paginateWeeks(all []dto.AnalyticsWeekBounds, limit, offset int) []dto.AnalyticsWeekBounds {
	total := len(all)
	if total == 0 {
		return nil
	}
	endIndex := total - offset
	if endIndex <= 0 {
		return nil
	}
	startIndex := endIndex - limit
	if startIndex < 0 {
		startIndex = 0
	}
	return all[startIndex:endIndex]
}

func formatDailyMetric(raw *string, metricType string) string {
	if raw == nil {
		return ""
	}
	if metricType == "num" {
		return helper.NormalizeNumberString(*raw)
	}
	return *raw
}

func toPolygonRefs(polygons []repository.Polygon) []dto.PolygonRef {
	refs := make([]dto.PolygonRef, 0, len(polygons))
	for _, p := range polygons {
		refs = append(refs, dto.PolygonRef{ID: p.ID, Name: p.Name})
	}
	return refs
}

func resolveAnalyticsAuthorRef(id *int64, users map[int64]client.User) *dto.AnalyticsAuthorRef {
	if id == nil {
		return nil
	}
	if u, ok := users[*id]; ok {
		ln := u.Lastname
		fn := u.Firstname
		return &dto.AnalyticsAuthorRef{
			ID:         u.ID,
			Lastname:   &ln,
			Firstname:  &fn,
			Patronymic: u.Patronymic,
		}
	}
	stub := fmt.Sprintf("#%d", *id)
	return &dto.AnalyticsAuthorRef{ID: *id, Lastname: &stub}
}

func rawMetricToString(raw any) (string, bool) {
	if raw == nil {
		return "", true
	}
	switch v := raw.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case int:
		return strconv.Itoa(v), true
	case int64:
		return strconv.FormatInt(v, 10), true
	default:
		return "", false
	}
}
