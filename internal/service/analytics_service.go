package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"go_tko_service/internal/dto"
	"go_tko_service/internal/helper"
	"go_tko_service/internal/repository"
)

const (
	summaryDefaultLimit = 3
	summaryMaxLimit     = 12
	customPeriodMaxDays = 84
)

type analyticsPolygonStore interface {
	FindActive(ctx context.Context) ([]repository.Polygon, error)
	FindByID(ctx context.Context, id int64) (*repository.Polygon, error)
}

type analyticsStore interface {
	FindByPolygonAndDateRange(ctx context.Context, polygonID int64, fromDate, toDate string) ([]repository.AnalyticsRecord, error)
	FindMinMaxReportDates(ctx context.Context) (*string, *string, error)
	AggregateWeeklyByPolygon(ctx context.Context, fromDate, toDate string) ([]repository.AnalyticsAggRow, error)
	AggregateByPolygon(ctx context.Context, polygonID int64, fromDate, toDate, unit string) (map[string]repository.AnalyticsAggRow, error)
	SaveDays(ctx context.Context, polygonID int64, days []repository.DaySaveInput, actorID int64, now time.Time) (int, error)
}

type AnalyticsService struct {
	polygonRepo   analyticsPolygonStore
	analyticsRepo analyticsStore
	clock         helper.Clock
}

func NewAnalyticsService(
	polygonRepo analyticsPolygonStore,
	analyticsRepo analyticsStore,
	clock helper.Clock,
) *AnalyticsService {
	return &AnalyticsService{
		polygonRepo:   polygonRepo,
		analyticsRepo: analyticsRepo,
		clock:         clock,
	}
}

// BuildWeekGrid строит недельную сетку по полигону + итоги за неделю (GET /spa/api/tko/analytics).
func (s *AnalyticsService) BuildWeekGrid(ctx context.Context, polygonID int64, week string) (*dto.AnalyticsWeekGridResponse, error) {
	polygons, selected, err := s.resolveActivePolygons(ctx, polygonID)
	if err != nil {
		return nil, err
	}

	monday := helper.ResolveMonday(week, s.clock.Now())
	sunday := monday.AddDate(0, 0, 6)

	days, totals, err := s.buildDaysAndTotals(ctx, selected, monday)
	if err != nil {
		return nil, err
	}

	var selectedID *int64
	if selected != nil {
		id := selected.ID
		selectedID = &id
	}

	return &dto.AnalyticsWeekGridResponse{
		Polygons:          toPolygonRefs(polygons),
		SelectedPolygonID: selectedID,
		Week:              monday.Format("2006-01-02"),
		WeekLabel:         fmt.Sprintf("%s — %s", monday.Format("02.01"), sunday.Format("02.01")),
		PrevWeek:          monday.AddDate(0, 0, -7).Format("2006-01-02"),
		NextWeek:          monday.AddDate(0, 0, 7).Format("2006-01-02"),
		Metrics:           dto.TkoMetrics,
		Days:              days,
		Totals:            totals,
	}, nil
}

// SaveWeek валидирует и транзакционно сохраняет форму ввода ТКО (PUT /spa/api/tko/analytics).
func (s *AnalyticsService) SaveWeek(ctx context.Context, body map[string]any, actorID int64) (*dto.AnalyticsSaveResponse, error) {
	rawDays, ok := body["days"].(map[string]any)
	if !ok || len(rawDays) == 0 {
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

	// Сортируем ключи дат для детерминированной валидации и порядка сохранения
	dateKeys := make([]string, 0, len(rawDays))
	for dateStr := range rawDays {
		dateKeys = append(dateKeys, dateStr)
	}
	sort.Strings(dateKeys)

	validated := make([]repository.DaySaveInput, 0, len(dateKeys))

	for _, dateStr := range dateKeys {
		if _, validDate := helper.ParseStrictDate(dateStr, time.UTC); !validDate {
			return nil, dto.NewAPIErrorWithExtra(400, dto.ErrTkoInvalidDate, map[string]any{"date": dateStr})
		}

		dayMap, ok := rawDays[dateStr].(map[string]any)
		if !ok {
			continue
		}

		values := make(map[string]*string, len(dto.TkoMetrics))
		hasValue := false

		for _, metric := range dto.TkoMetrics {
			rawVal := dayMap[metric.Key]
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

		validated = append(validated, repository.DaySaveInput{
			ReportDate: dateStr,
			HasValue:   hasValue,
			Values:     values,
		})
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

// BuildCustomPeriod возвращает суточную сетку за произвольный период (макс. 84 дня).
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

// BuildViewWeeks строит понедельный обзор месяца (GET /spa/api/tko/analytics/view/weeks).
func (s *AnalyticsService) BuildViewWeeks(ctx context.Context, polygonID int64, monthRaw string) (*dto.AnalyticsPeriodViewResponse, error) {
	polygons, selected, err := s.resolveActivePolygons(ctx, polygonID)
	if err != nil {
		return nil, err
	}

	month := helper.ResolveMonthStart(monthRaw, s.clock.Now())
	columns, totals, err := s.buildWeekColumns(ctx, selected, month)
	if err != nil {
		return nil, err
	}

	var selectedID *int64
	if selected != nil {
		id := selected.ID
		selectedID = &id
	}

	return &dto.AnalyticsPeriodViewResponse{
		Polygons:          toPolygonRefs(polygons),
		SelectedPolygonID: selectedID,
		Period:            month.Format("2006-01-02"),
		PeriodLabel:       monthLabel(month),
		PrevPeriod:        month.AddDate(0, -1, 0).Format("2006-01-02"),
		NextPeriod:        month.AddDate(0, 1, 0).Format("2006-01-02"),
		Metrics:           dto.TkoMetrics,
		Columns:           columns,
		Totals:            totals,
	}, nil
}

// BuildViewMonths строит помесячный обзор года (GET /spa/api/tko/analytics/view/months).
func (s *AnalyticsService) BuildViewMonths(ctx context.Context, polygonID int64, yearRaw string) (*dto.AnalyticsPeriodViewResponse, error) {
	polygons, selected, err := s.resolveActivePolygons(ctx, polygonID)
	if err != nil {
		return nil, err
	}

	yearStart := helper.ResolveYearStart(yearRaw, s.clock.Now())
	columns, totals, err := s.buildMonthColumns(ctx, selected, yearStart)
	if err != nil {
		return nil, err
	}

	var selectedID *int64
	if selected != nil {
		id := selected.ID
		selectedID = &id
	}

	return &dto.AnalyticsPeriodViewResponse{
		Polygons:          toPolygonRefs(polygons),
		SelectedPolygonID: selectedID,
		Period:            yearStart.Format("2006-01-02"),
		PeriodLabel:       yearStart.Format("2006") + " год",
		PrevPeriod:        yearStart.AddDate(-1, 0, 0).Format("2006-01-02"),
		NextPeriod:        yearStart.AddDate(1, 0, 0).Format("2006-01-02"),
		Metrics:           dto.TkoMetrics,
		Columns:           columns,
		Totals:            totals,
	}, nil
}

// ExportXlsx формирует .xlsx файл для уровней day|week|month|summary (GET /spa/api/tko/analytics/export).
func (s *AnalyticsService) ExportXlsx(
	ctx context.Context,
	level, period string,
	polygonID int64,
) (string, []byte, error) {
	if level == "summary" {
		polygons, err := s.polygonRepo.FindActive(ctx)
		if err != nil {
			return "", nil, err
		}
		monday := helper.ResolveMonday(period, s.clock.Now())
		sunday := monday.AddDate(0, 0, 6)

		summaryRows, totalsRow, err := s.buildSummaryStringRows(ctx, polygons, monday, sunday)
		if err != nil {
			return "", nil, err
		}

		headers := make([]string, 0, len(dto.TkoMetrics)+1)
		headers = append(headers, "Полигон")
		for _, m := range dto.TkoMetrics {
			headers = append(headers, metricHeader(m))
		}

		sheetRows := make([][]string, 0, len(summaryRows)+1)
		totalLine := make([]string, 0, len(dto.TkoMetrics)+1)
		totalLine = append(totalLine, "Итого по всем")
		for _, m := range dto.TkoMetrics {
			totalLine = append(totalLine, blankZeroTotal(totalsRow[m.Key]))
		}
		sheetRows = append(sheetRows, totalLine)

		for _, r := range summaryRows {
			line := make([]string, 0, len(dto.TkoMetrics)+1)
			line = append(line, r.Name)
			for _, m := range dto.TkoMetrics {
				line = append(line, r.Values[m.Key])
			}
			sheetRows = append(sheetRows, line)
		}

		caption := fmt.Sprintf("Все полигоны — период %s — %s", monday.Format("02.01.2006"), sunday.Format("02.01.2006"))
		filename := fmt.Sprintf("tko_svodka_%s.xlsx", monday.Format("2006-01-02"))
		data, err := helper.BuildXlsx("Сводка ТКО", caption, headers, sheetRows)
		return filename, data, err
	}

	_, selected, err := s.resolveActivePolygons(ctx, polygonID)
	if err != nil {
		return "", nil, err
	}
	if selected == nil {
		return "", nil, dto.NotFound(dto.ErrPolygonNotFound)
	}

	var (
		colLabels   []string
		colValues   []map[string]string
		totals      map[string]string
		periodLabel string
		suffix      string
	)

	switch level {
	case "week":
		month := helper.ResolveMonthStart(period, s.clock.Now())
		columns, t, err := s.buildWeekColumns(ctx, selected, month)
		if err != nil {
			return "", nil, err
		}
		totals = t
		for _, c := range columns {
			colLabels = append(colLabels, c.Label+" "+c.Sublabel)
			colValues = append(colValues, c.Values)
		}
		periodLabel = monthLabel(month)
		suffix = "nedeli_" + month.Format("2006-01")

	case "month":
		yearStart := helper.ResolveYearStart(period, s.clock.Now())
		columns, t, err := s.buildMonthColumns(ctx, selected, yearStart)
		if err != nil {
			return "", nil, err
		}
		totals = t
		for _, c := range columns {
			colLabels = append(colLabels, c.Label+" "+c.Sublabel)
			colValues = append(colValues, c.Values)
		}
		periodLabel = yearStart.Format("2006") + " год"
		suffix = "mesyacy_" + yearStart.Format("2006")

	default:
		monday := helper.ResolveMonday(period, s.clock.Now())
		days, t, err := s.buildDaysAndTotals(ctx, selected, monday)
		if err != nil {
			return "", nil, err
		}
		totals = t
		for _, d := range days {
			colLabels = append(colLabels, d.Dow+" "+d.Short)
			colValues = append(colValues, d.Values)
		}
		periodLabel = fmt.Sprintf("период %s — %s", monday.Format("02.01.2006"), monday.AddDate(0, 0, 6).Format("02.01.2006"))
		suffix = "dni_" + monday.Format("2006-01-02")
	}

	headers := make([]string, 0, len(colLabels)+2)
	headers = append(headers, "Метрика")
	headers = append(headers, colLabels...)
	headers = append(headers, "Итого")

	sheetRows := make([][]string, 0, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		row := make([]string, 0, len(colValues)+2)
		row = append(row, metricHeader(m))
		for _, cv := range colValues {
			row = append(row, cv[m.Key])
		}
		row = append(row, blankZeroTotal(totals[m.Key]))
		sheetRows = append(sheetRows, row)
	}

	caption := fmt.Sprintf("Полигон «%s» — %s", selected.Name, periodLabel)
	filename := fmt.Sprintf("tko_%s_%s.xlsx", helper.AsciiSlug(selected.Name), suffix)
	data, err := helper.BuildXlsx("Аналитика ТКО", caption, headers, sheetRows)
	return filename, data, err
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
	monday time.Time,
) ([]dto.AnalyticsDay, map[string]string, error) {
	byDate := make(map[string]repository.AnalyticsRecord)
	if polygon != nil {
		records, err := s.analyticsRepo.FindByPolygonAndDateRange(
			ctx,
			polygon.ID,
			monday.Format("2006-01-02"),
			monday.AddDate(0, 0, 6).Format("2006-01-02"),
		)
		if err != nil {
			return nil, nil, err
		}
		for _, rec := range records {
			byDate[rec.ReportDate] = rec
		}
	}

	days := make([]dto.AnalyticsDay, 0, 7)
	sums := make(map[string]float64, len(dto.TkoMetrics))
	counts := make(map[string]int, len(dto.TkoMetrics))

	for i := 0; i < 7; i++ {
		date := monday.AddDate(0, 0, i)
		key := date.Format("2006-01-02")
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

		days = append(days, dto.AnalyticsDay{
			Date:   key,
			Dow:    dto.TkoDOW[i],
			Short:  date.Format("02.01"),
			Values: values,
		})
	}

	totals := make(map[string]string, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		if m.Type == "num" {
			totals[m.Key] = helper.FormatSumFloat(sums[m.Key])
		} else {
			totals[m.Key] = strconv.Itoa(counts[m.Key])
		}
	}

	return days, totals, nil
}

func (s *AnalyticsService) buildWeekColumns(
	ctx context.Context,
	polygon *repository.Polygon,
	month time.Time,
) ([]dto.AnalyticsViewColumn, map[string]string, error) {
	monthEnd := month.AddDate(0, 1, -1)
	firstMonday := helper.MondayOf(month)
	lastMonday := helper.MondayOf(monthEnd)

	columns := make([]dto.AnalyticsViewColumn, 0, 6)
	for cursor := firstMonday; !cursor.After(lastMonday); cursor = cursor.AddDate(0, 0, 7) {
		weekEnd := cursor.AddDate(0, 0, 6)
		columns = append(columns, dto.AnalyticsViewColumn{
			Key:      cursor.Format("2006-01-02"),
			Label:    cursor.Format("02.01"),
			Sublabel: "— " + weekEnd.Format("02.01"),
		})
	}

	var buckets map[string]repository.AnalyticsAggRow
	if polygon != nil {
		var err error
		buckets, err = s.analyticsRepo.AggregateByPolygon(
			ctx,
			polygon.ID,
			firstMonday.Format("2006-01-02"),
			lastMonday.AddDate(0, 0, 6).Format("2006-01-02"),
			"week",
		)
		if err != nil {
			return nil, nil, err
		}
	}

	return fillViewColumns(columns, buckets), computeColumnTotals(columns, buckets), nil
}

func (s *AnalyticsService) buildMonthColumns(
	ctx context.Context,
	polygon *repository.Polygon,
	yearStart time.Time,
) ([]dto.AnalyticsViewColumn, map[string]string, error) {
	yearEnd := yearStart.AddDate(1, 0, -1)

	columns := make([]dto.AnalyticsViewColumn, 0, 12)
	for i := 0; i < 12; i++ {
		ms := yearStart.AddDate(0, i, 0)
		columns = append(columns, dto.AnalyticsViewColumn{
			Key:      ms.Format("2006-01-02"),
			Label:    dto.TkoMonths[i],
			Sublabel: ms.Format("2006"),
		})
	}

	var buckets map[string]repository.AnalyticsAggRow
	if polygon != nil {
		var err error
		buckets, err = s.analyticsRepo.AggregateByPolygon(
			ctx,
			polygon.ID,
			yearStart.Format("2006-01-02"),
			yearEnd.Format("2006-01-02"),
			"month",
		)
		if err != nil {
			return nil, nil, err
		}
	}

	return fillViewColumns(columns, buckets), computeColumnTotals(columns, buckets), nil
}

type summaryExportRow struct {
	Name   string
	Values map[string]string
}

func (s *AnalyticsService) buildSummaryStringRows(
	ctx context.Context,
	polygons []repository.Polygon,
	monday, sunday time.Time,
) ([]summaryExportRow, map[string]string, error) {
	aggRows, err := s.analyticsRepo.AggregateWeeklyByPolygon(
		ctx,
		monday.Format("2006-01-02"),
		sunday.Format("2006-01-02"),
	)
	if err != nil {
		return nil, nil, err
	}

	byPolygon := make(map[int64]repository.AnalyticsAggRow, len(aggRows))
	for _, row := range aggRows {
		byPolygon[row.PolygonID] = row
	}

	totals := make(map[string]float64, len(dto.TkoMetrics))
	rows := make([]summaryExportRow, 0, len(polygons))

	for _, poly := range polygons {
		agg, hasRow := byPolygon[poly.ID]
		values := make(map[string]string, len(dto.TkoMetrics))
		for _, m := range dto.TkoMetrics {
			if hasRow {
				if valPtr := agg.MetricFloat(m.Key); valPtr != nil {
					totals[m.Key] += *valPtr
					values[m.Key] = helper.FormatSumFloat(*valPtr)
					continue
				}
			}
			values[m.Key] = ""
		}
		rows = append(rows, summaryExportRow{Name: poly.Name, Values: values})
	}

	totalsRow := make(map[string]string, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		totalsRow[m.Key] = helper.FormatSumFloat(totals[m.Key])
	}

	return rows, totalsRow, nil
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
	series := make([]dto.AnalyticsReportNode, 0, len(dto.TkoMetrics))

	for _, m := range dto.TkoMetrics {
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

func fillViewColumns(columns []dto.AnalyticsViewColumn, buckets map[string]repository.AnalyticsAggRow) []dto.AnalyticsViewColumn {
	out := make([]dto.AnalyticsViewColumn, len(columns))
	for i, col := range columns {
		bucket, hasBucket := buckets[col.Key]
		values := make(map[string]string, len(dto.TkoMetrics))
		for _, m := range dto.TkoMetrics {
			if hasBucket {
				if valPtr := bucket.MetricFloat(m.Key); valPtr != nil {
					values[m.Key] = helper.FormatSumFloat(*valPtr)
					continue
				}
			}
			values[m.Key] = ""
		}
		col.Values = values
		out[i] = col
	}
	return out
}

func computeColumnTotals(columns []dto.AnalyticsViewColumn, buckets map[string]repository.AnalyticsAggRow) map[string]string {
	sums := make(map[string]float64, len(dto.TkoMetrics))
	for _, col := range columns {
		bucket, hasBucket := buckets[col.Key]
		if !hasBucket {
			continue
		}
		for _, m := range dto.TkoMetrics {
			if valPtr := bucket.MetricFloat(m.Key); valPtr != nil {
				sums[m.Key] += *valPtr
			}
		}
	}

	totals := make(map[string]string, len(dto.TkoMetrics))
	for _, m := range dto.TkoMetrics {
		totals[m.Key] = helper.FormatSumFloat(sums[m.Key])
	}
	return totals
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

func monthLabel(month time.Time) string {
	return dto.TkoMonths[int(month.Month())-1] + " " + month.Format("2006")
}

func metricHeader(m dto.MetricDef) string {
	return fmt.Sprintf("%s, %s", m.Name, m.Unit)
}

func blankZeroTotal(val string) string {
	if val == "0" {
		return ""
	}
	return val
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
