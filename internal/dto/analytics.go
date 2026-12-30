package dto

// MetricDef описывает одну метрику суточной отчётности ТКО.
type MetricDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	Type  string `json:"type"` // "num" | "text"
}

// TkoMetrics — единый справочник из 12 отображаемых метрик ТКО
// (machinery_work хранит сумму часов техники в БД, но в выдаче API пока не выводится).
var TkoMetrics = []MetricDef{
	{Key: "garbage_trucks_volume", Label: "Мусоровозы (м³)", Name: "Мусоровозы", Unit: "м³", Type: "num"},
	{Key: "garbage_trucks_weight", Label: "Вес ТКО мусоровозы (тонны)", Name: "Вес ТКО мусоровозы", Unit: "т", Type: "num"},
	{Key: "containers_volume", Label: "Контейнеры (м³)", Name: "Контейнеры", Unit: "м³", Type: "num"},
	{Key: "scrap_trucks_volume", Label: "Ломовозы (м³)", Name: "Ломовозы", Unit: "м³", Type: "num"},
	{Key: "containers_scrap_weight", Label: "Вес ТКО конт., ломов (тонны)", Name: "Вес ТКО конт., ломов", Unit: "т", Type: "num"},
	{Key: "vegetation_volume", Label: "Растительные (м³)", Name: "Растительные", Unit: "м³", Type: "num"},
	{Key: "construction_volume", Label: "Строительные (тонны)", Name: "Строительные", Unit: "м³", Type: "num"},
	{Key: "terminal_volume", Label: "Терминал (рубли)", Name: "Терминал", Unit: "руб.", Type: "num"},
	{Key: "smoke", Label: "Задымление (случаи)", Name: "Задымление", Unit: "дн.", Type: "text"},
	{Key: "fire_without_mchs", Label: "Возгорание (случаи)", Name: "Пожар без вызова МЧС", Unit: "дн.", Type: "text"},
	{Key: "fire_with_mchs", Label: "Пожар с вызовом МЧС (случаи)", Name: "Пожар с вызовом МЧС", Unit: "дн.", Type: "text"},
	{Key: "irrigation", Label: "Орошение (случаи)", Name: "Орошение", Unit: "дн.", Type: "text"},
}

// TkoSummaryMetrics — метрики для сводной аналитики (/spa/api/tko/analytics/summary):
// 8 числовых метрик + суммарные часы работы техники (machinery_work) + 4 текстовых события.
var TkoSummaryMetrics = []MetricDef{
	{Key: "garbage_trucks_volume", Label: "Мусоровозы (м³)", Name: "Мусоровозы", Unit: "м³", Type: "num"},
	{Key: "garbage_trucks_weight", Label: "Вес ТКО мусоровозы (тонны)", Name: "Вес ТКО мусоровозы", Unit: "т", Type: "num"},
	{Key: "containers_volume", Label: "Контейнеры (м³)", Name: "Контейнеры", Unit: "м³", Type: "num"},
	{Key: "scrap_trucks_volume", Label: "Ломовозы (м³)", Name: "Ломовозы", Unit: "м³", Type: "num"},
	{Key: "containers_scrap_weight", Label: "Вес ТКО конт., ломов (тонны)", Name: "Вес ТКО конт., ломов", Unit: "т", Type: "num"},
	{Key: "vegetation_volume", Label: "Растительные (м³)", Name: "Растительные", Unit: "м³", Type: "num"},
	{Key: "construction_volume", Label: "Строительные (тонны)", Name: "Строительные", Unit: "м³", Type: "num"},
	{Key: "terminal_volume", Label: "Терминал (рубли)", Name: "Терминал", Unit: "руб.", Type: "num"},
	{Key: "machinery_work", Label: "Работа техники (ч)", Name: "Работа техники", Unit: "ч", Type: "num"},
	{Key: "smoke", Label: "Задымление (случаи)", Name: "Задымление", Unit: "дн.", Type: "text"},
	{Key: "fire_without_mchs", Label: "Возгорание (случаи)", Name: "Пожар без вызова МЧС", Unit: "дн.", Type: "text"},
	{Key: "fire_with_mchs", Label: "Пожар с вызовом МЧС (случаи)", Name: "Пожар с вызовом МЧС", Unit: "дн.", Type: "text"},
	{Key: "irrigation", Label: "Орошение (случаи)", Name: "Орошение", Unit: "дн.", Type: "text"},
}

var TkoDOW = [7]string{"Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"}

// AnalyticsMachineryRow описывает строку вида техники в недельной сетке /tko-fill.
type AnalyticsMachineryRow struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	IsActive  bool   `json:"is_active"`
	SortOrder int    `json:"sort_order"`
}

type AnalyticsAuthorRef struct {
	ID         int64   `json:"id"`
	Lastname   *string `json:"lastname"`
	Firstname  *string `json:"firstname"`
	Patronymic *string `json:"patronymic,omitempty"`
}

type AnalyticsDay struct {
	Date            string              `json:"date"`
	Dow             string              `json:"dow"`
	Short           string              `json:"short"`
	Values          map[string]string   `json:"values"`
	MachineryValues map[string]string   `json:"machineryValues,omitempty"`
	CreatedBy       *AnalyticsAuthorRef `json:"createdBy,omitempty"`
	CreatedAt       *string             `json:"createdAt,omitempty"`
	UpdatedAt       *string             `json:"updatedAt,omitempty"`
}

// AnalyticsWeekGridResponse — ответ GET /spa/api/tko/analytics.
type AnalyticsWeekGridResponse struct {
	Polygons          []PolygonRef            `json:"polygons"`
	SelectedPolygonID *int64                  `json:"selectedPolygonId"`
	Week              string                  `json:"week"`
	WeekLabel         string                  `json:"weekLabel"`
	PrevWeek          string                  `json:"prevWeek"`
	NextWeek          string                  `json:"nextWeek"`
	Metrics           []MetricDef             `json:"metrics"`
	MachineryRows     []AnalyticsMachineryRow `json:"machineryRows"`
	Days              []AnalyticsDay          `json:"days"`
	Totals            map[string]string       `json:"totals"`
}

type AnalyticsSaveResponse struct {
	OK    bool `json:"ok"`
	Saved int  `json:"saved"`
}

type AnalyticsWeekBounds struct {
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

type AnalyticsReportChildNode struct {
	MetricKey   string   `json:"metric_key"`
	Name        string   `json:"name"`
	Unit        string   `json:"unit"`
	ValueNumber *float64 `json:"valueNumber"`
}

type AnalyticsReportNode struct {
	MetricKey   string                     `json:"metric_key"`
	Name        string                     `json:"name"`
	Unit        string                     `json:"unit"`
	ValueNumber *float64                   `json:"valueNumber"`
	Children    []AnalyticsReportChildNode `json:"children"`
}

type AnalyticsSummaryWeek struct {
	StartDate string                `json:"startDate"`
	EndDate   string                `json:"endDate"`
	Reports   []AnalyticsReportNode `json:"reports"`
}

// AnalyticsSummaryResponse — ответ GET /spa/api/tko/analytics/summary.
type AnalyticsSummaryResponse struct {
	AvailableWeeks []AnalyticsWeekBounds  `json:"availableWeeks"`
	Weeks          []AnalyticsSummaryWeek `json:"weeks"`
}

// AnalyticsWeekPolygonCount — количество активных полигонов с данными за неделю Пт–Чт.
type AnalyticsWeekPolygonCount struct {
	Week           string `json:"week"`
	FilledPolygons int    `json:"filledPolygons"`
	TotalPolygons  int    `json:"totalPolygons"`
}

// AnalyticsFilledPolygonsResponse — ответ GET /spa/api/tko/analytics/filled-polygons.
type AnalyticsFilledPolygonsResponse struct {
	Weeks []AnalyticsWeekPolygonCount `json:"weeks"`
}

type AnalyticsWeekRange struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Prev  string `json:"prev"`
	Next  string `json:"next"`
}

type AnalyticsWeekMetric struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Unit string `json:"unit"`
	Agg  string `json:"agg"` // "sum" | "daysCount"
}

type AnalyticsWeekPolygonRow struct {
	PolygonID int64               `json:"polygonId"`
	Name      string              `json:"name"`
	Values    map[string]*float64 `json:"values"`
}

// AnalyticsWeekSummaryResponse — ответ GET /spa/api/tko/analytics/week.
type AnalyticsWeekSummaryResponse struct {
	Week    AnalyticsWeekRange        `json:"week"`
	Metrics []AnalyticsWeekMetric     `json:"metrics"`
	Rows    []AnalyticsWeekPolygonRow `json:"rows"`
	Totals  map[string]*float64       `json:"totals"`
}

// AnalyticsCustomPeriodResponse — ответ GET /spa/api/tko/analytics/custom-period.
type AnalyticsCustomPeriodResponse struct {
	Polygons          []PolygonRef   `json:"polygons"`
	SelectedPolygonID *int64         `json:"selectedPolygonId"`
	StartDate         string         `json:"startDate"`
	EndDate           string         `json:"endDate"`
	PeriodLabel       string         `json:"periodLabel"`
	Metrics           []MetricDef    `json:"metrics"`
	Days              []AnalyticsDay `json:"days"`
}
