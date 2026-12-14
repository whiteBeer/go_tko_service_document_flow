package dto

// MetricDef описывает одну метрику суточной отчётности ТКО (1-в-1 с TkoMetrics::METRICS).
type MetricDef struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Name  string `json:"name"`
	Unit  string `json:"unit"`
	Type  string `json:"type"` // "num" | "text"
}

// TkoMetrics — единый справочник из 13 метрик ТКО.
var TkoMetrics = []MetricDef{
	{Key: "garbage_trucks_volume", Label: "Мусоровозы (м³)", Name: "Мусоровозы", Unit: "м³", Type: "num"},
	{Key: "garbage_trucks_weight", Label: "Вес ТКО мусоровозы (тонны)", Name: "Вес ТКО мусоровозы", Unit: "т", Type: "num"},
	{Key: "containers_volume", Label: "Контейнеры (м³)", Name: "Контейнеры", Unit: "м³", Type: "num"},
	{Key: "scrap_trucks_volume", Label: "Ломовозы (м³)", Name: "Ломовозы", Unit: "м³", Type: "num"},
	{Key: "containers_scrap_weight", Label: "Вес ТКО конт., ломов (тонны)", Name: "Вес ТКО конт., ломов", Unit: "т", Type: "num"},
	{Key: "vegetation_volume", Label: "Растительные (м³)", Name: "Растительные", Unit: "м³", Type: "num"},
	{Key: "construction_volume", Label: "Строительные (тонны)", Name: "Строительные", Unit: "м³", Type: "num"},
	{Key: "terminal_volume", Label: "Терминал (рубли)", Name: "Терминал", Unit: "руб.", Type: "num"},
	{Key: "machinery_work", Label: "Работа техники (часы)", Name: "Работа техники", Unit: "дн.", Type: "text"},
	{Key: "smoke", Label: "Задымление (случаи)", Name: "Задымление", Unit: "дн.", Type: "text"},
	{Key: "fire_without_mchs", Label: "Возгорание (случаи)", Name: "Пожар без вызова МЧС", Unit: "дн.", Type: "text"},
	{Key: "fire_with_mchs", Label: "Пожар с вызовом МЧС (случаи)", Name: "Пожар с вызовом МЧС", Unit: "дн.", Type: "text"},
	{Key: "irrigation", Label: "Орошение (случаи)", Name: "Орошение", Unit: "дн.", Type: "text"},
}

var TkoDOW = [7]string{"Пн", "Вт", "Ср", "Чт", "Пт", "Сб", "Вс"}

var TkoMonths = [12]string{
	"Январь", "Февраль", "Март", "Апрель", "Май", "Июнь",
	"Июль", "Август", "Сентябрь", "Октябрь", "Ноябрь", "Декабрь",
}

type AnalyticsDay struct {
	Date   string            `json:"date"`
	Dow    string            `json:"dow"`
	Short  string            `json:"short"`
	Values map[string]string `json:"values"`
}

// AnalyticsWeekGridResponse — ответ GET /spa/api/tko/analytics (+ обратно совместимое поле totals).
type AnalyticsWeekGridResponse struct {
	Polygons          []PolygonRef      `json:"polygons"`
	SelectedPolygonID *int64            `json:"selectedPolygonId"`
	Week              string            `json:"week"`
	WeekLabel         string            `json:"weekLabel"`
	PrevWeek          string            `json:"prevWeek"`
	NextWeek          string            `json:"nextWeek"`
	Metrics           []MetricDef       `json:"metrics"`
	Days              []AnalyticsDay    `json:"days"`
	Totals            map[string]string `json:"totals"`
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

type AnalyticsViewColumn struct {
	Key      string            `json:"key"`
	Label    string            `json:"label"`
	Sublabel string            `json:"sublabel"`
	Values   map[string]string `json:"values"`
}

// AnalyticsPeriodViewResponse — ответ GET /spa/api/tko/analytics/view/weeks и /view/months.
type AnalyticsPeriodViewResponse struct {
	Polygons          []PolygonRef          `json:"polygons"`
	SelectedPolygonID *int64                `json:"selectedPolygonId"`
	Period            string                `json:"period"`
	PeriodLabel       string                `json:"periodLabel"`
	PrevPeriod        string                `json:"prevPeriod"`
	NextPeriod        string                `json:"nextPeriod"`
	Metrics           []MetricDef           `json:"metrics"`
	Columns           []AnalyticsViewColumn `json:"columns"`
	Totals            map[string]string     `json:"totals"`
}
