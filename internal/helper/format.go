package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxNumericValue = 100_000_000_000.0 // NUMERIC(14, 3): строго меньше 1e11

// NormalizeLicenseNumber убирает все Unicode-пробелы и дефисы и приводит госномер к верхнему регистру.
func NormalizeLicenseNumber(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if unicode.IsSpace(r) || r == '-' {
			continue
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// EscapeLike экранирует спецсимволы ILIKE (\, %, _) для использования с ESCAPE '\'.
func EscapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// TruncateRunes обрезает строку до max рун (UTF-8 безопасно).
func TruncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max])
}

// NormalizeNumberString убирает хвостовые нули после точки ("12.300" -> "12.3", "10.000" -> "10").
func NormalizeNumberString(raw string) string {
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, ".") {
		raw = strings.TrimRight(raw, "0")
		raw = strings.TrimRight(raw, ".")
	}
	if raw == "-0" {
		return "0"
	}
	return raw
}

// Round3 округляет float64 до 3 знаков после запятой и устраняет -0.
func Round3(v float64) float64 {
	r := math.Round(v*1000) / 1000
	if r == 0 {
		return 0
	}
	return r
}

// FormatSumFloat форматирует сумму NUMERIC(14,3) без артефактов float64 и хвостовых нулей.
func FormatSumFloat(v float64) string {
	return NormalizeNumberString(strconv.FormatFloat(Round3(v), 'f', 3, 64))
}

// stripSpacesAndComma убирает все Unicode-пробелы (включая NBSP \u00a0) и меняет запятую на точку.
func stripSpacesAndComma(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if unicode.IsSpace(r) {
			continue
		}
		if r == ',' {
			b.WriteByte('.')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// isUnsignedDecimal проверяет строку вида "123", "123.45", ".5".
func isUnsignedDecimal(s string) bool {
	if s == "" {
		return false
	}
	dots := 0
	digits := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			digits++
		} else if c == '.' {
			dots++
			if dots > 1 {
				return false
			}
		} else {
			return false
		}
	}
	return digits > 0
}

// isSignedDecimal проверяет строку вида "-123.45" или "123.45" (для GPS и Excel).
func isSignedDecimal(s string) bool {
	if s == "" {
		return false
	}
	if s[0] == '-' || s[0] == '+' {
		s = s[1:]
	}
	return isUnsignedDecimal(s)
}

// ParseTkoNumber разбирает числовую метрику из формы ввода ТКО.
// Пустая строка -> (nil, true). Иначе проверяет диапазон 0 <= rounded < 1e11 и возвращает строку "0.000".
func ParseTkoNumber(raw string) (*string, bool) {
	cleaned := stripSpacesAndComma(strings.TrimSpace(raw))
	if cleaned == "" {
		return nil, true
	}
	if !isUnsignedDecimal(cleaned) {
		return nil, false
	}
	num, err := strconv.ParseFloat(cleaned, 64)
	if err != nil || math.IsNaN(num) || math.IsInf(num, 0) || num < 0 || num >= MaxNumericValue {
		return nil, false
	}
	rounded := Round3(num)
	if rounded >= MaxNumericValue {
		return nil, false
	}
	formatted := strconv.FormatFloat(rounded, 'f', 3, 64)
	return &formatted, true
}

// ParseVehicleDecimal разбирает числовое поле ТС (volume, net_weight, compaction_ratio, fuel_consumption_norm).
// Принимает nil, string, int/float/json.Number (включая научную нотацию JS вида 1e-7). Возвращает "0.000" или nil.
func ParseVehicleDecimal(raw any) (*string, bool) {
	if raw == nil {
		return nil, true
	}

	var num float64
	switch v := raw.(type) {
	case string:
		cleaned := stripSpacesAndComma(strings.TrimSpace(v))
		if cleaned == "" {
			return nil, true
		}
		if !isUnsignedDecimal(cleaned) {
			return nil, false
		}
		parsed, err := strconv.ParseFloat(cleaned, 64)
		if err != nil {
			return nil, false
		}
		num = parsed
	case json.Number:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(v.String()), 64)
		if err != nil {
			return nil, false
		}
		num = parsed
	case float64:
		num = v
	case int:
		num = float64(v)
	case int64:
		num = float64(v)
	default:
		return nil, false
	}

	if math.IsNaN(num) || math.IsInf(num, 0) || num < 0 || num >= MaxNumericValue {
		return nil, false
	}
	rounded := Round3(num)
	if rounded >= MaxNumericValue {
		return nil, false
	}
	formatted := strconv.FormatFloat(rounded, 'f', 3, 64)
	return &formatted, true
}

// ParseGPSCoord разбирает координату GPS (float, int, json.Number, строка с точкой/запятой, пустая строка или null).
func ParseGPSCoord(raw any) (*float64, bool) {
	if raw == nil {
		return nil, true
	}
	switch v := raw.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
		res := v
		return &res, true
	case int:
		res := float64(v)
		return &res, true
	case int64:
		res := float64(v)
		return &res, true
	case json.Number:
		num, err := strconv.ParseFloat(strings.TrimSpace(v.String()), 64)
		if err != nil || math.IsNaN(num) || math.IsInf(num, 0) {
			return nil, false
		}
		return &num, true
	case string:
		cleaned := strings.ReplaceAll(strings.TrimSpace(v), ",", ".")
		if cleaned == "" {
			return nil, true
		}
		if !isSignedDecimal(cleaned) {
			return nil, false
		}
		num, err := strconv.ParseFloat(cleaned, 64)
		if err != nil || math.IsNaN(num) || math.IsInf(num, 0) {
			return nil, false
		}
		return &num, true
	default:
		return nil, false
	}
}

// ValidateGPSPair проверяет парность и допустимые границы координат (lat ∈ [-90, 90], lng ∈ [-180, 180]).
func ValidateGPSPair(lat, lng *float64) bool {
	if lat == nil && lng == nil {
		return true
	}
	if lat == nil || lng == nil {
		return false
	}
	if math.IsNaN(*lat) || math.IsInf(*lat, 0) || math.IsNaN(*lng) || math.IsInf(*lng, 0) {
		return false
	}
	return *lat >= -90 && *lat <= 90 && *lng >= -180 && *lng <= 180
}

// ParsePositiveInt64 разбирает положительное целое из JSON (число без дробной части или строка из цифр).
func ParsePositiveInt64(raw any) (int64, bool) {
	switch v := raw.(type) {
	case int:
		return int64(v), v > 0
	case int64:
		return v, v > 0
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v != math.Trunc(v) || v > float64(math.MaxInt64) {
			return 0, false
		}
		return int64(v), true
	case json.Number:
		s := strings.TrimSpace(v.String())
		if !isAllDigits(s) {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil && n > 0
	case string:
		s := strings.TrimSpace(v)
		if !isAllDigits(s) {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 64)
		return n, err == nil && n > 0
	default:
		return 0, false
	}
}

// ParseNonNegativeInt разбирает целое >= 0 (например, position для reorder).
func ParseNonNegativeInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, v >= 0
	case int64:
		return int(v), v >= 0 && v <= math.MaxInt32
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v != math.Trunc(v) || v > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	case json.Number:
		s := strings.TrimSpace(v.String())
		if !isAllDigits(s) {
			return 0, false
		}
		n, err := strconv.ParseInt(s, 10, 32)
		return int(n), err == nil && n >= 0
	default:
		return 0, false
	}
}

// ParseExactInt разбирает строгое целое число (в т.ч. из строки, как в WeighGateController::weighings).
func ParseExactInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, true
	case int64:
		if v < math.MinInt32 || v > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) || v < math.MinInt32 || v > math.MaxInt32 {
			return 0, false
		}
		return int(v), true
	case json.Number:
		s := strings.TrimSpace(v.String())
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return 0, false
		}
		return int(n), strconv.FormatInt(n, 10) == s
	case string:
		s := strings.TrimSpace(v)
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil {
			return 0, false
		}
		return int(n), strconv.FormatInt(n, 10) == s
	default:
		return 0, false
	}
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ParseBoolFlexible повторяет filter_var(..., FILTER_VALIDATE_BOOLEAN) из Symfony.
func ParseBoolFlexible(raw any, def bool) bool {
	if raw == nil {
		return def
	}
	switch v := raw.(type) {
	case bool:
		return v
	case int:
		if v == 1 {
			return true
		}
		if v == 0 {
			return false
		}
		return def
	case float64:
		if v == 1 {
			return true
		}
		if v == 0 {
			return false
		}
		return def
	case json.Number:
		switch strings.TrimSpace(v.String()) {
		case "1":
			return true
		case "0":
			return false
		default:
			return def
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "on", "yes":
			return true
		case "0", "false", "off", "no", "":
			return false
		default:
			return def
		}
	default:
		return def
	}
}

// ParseWeighedAt разбирает дату/время взвешивания от weigh-gate, приводит к UTC и усекает до секунд.
func ParseWeighedAt(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, errors.New("empty weighedAt")
	}

	// Форматы с явным часовым поясом
	layoutsWithTZ := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999-0700",
		"2006-01-02T15:04:05-0700",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05-0700",
	}
	for _, layout := range layoutsWithTZ {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Truncate(time.Second), nil
		}
	}

	// Наивные форматы без смещения трактуем как UTC
	naiveLayouts := []string{
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	}
	for _, layout := range naiveLayouts {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UTC().Truncate(time.Second), nil
		}
	}

	return time.Time{}, fmt.Errorf("invalid weighedAt: %q", raw)
}

// ParseStrictDate разбирает строгую календарную дату YYYY-MM-DD в заданной локации.
func ParseStrictDate(raw string, loc *time.Location) (time.Time, bool) {
	if len(raw) != 10 {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("2006-01-02", raw, loc)
	if err != nil {
		return time.Time{}, false
	}
	if t.Format("2006-01-02") != raw {
		return time.Time{}, false
	}
	return t, true
}

// FormatUTCTime форматирует метку времени в ISO-8601 UTC ("2006-01-02T15:04:05Z").
func FormatUTCTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05Z")
	return &s
}

// TodayStartUTC возвращает начало сегодняшних суток (00:00:00) в UTC.
func TodayStartUTC(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// TodayDateUTC возвращает календарную дату «сегодня» (00:00:00) в UTC.
func TodayDateUTC(now time.Time) time.Time {
	u := now.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// WeekStartOf возвращает начало 7-дневной недели, стартующей с дня start, содержащей дату d.
func WeekStartOf(d time.Time, start time.Weekday) time.Time {
	offset := (int(d.Weekday()) - int(start) + 7) % 7
	base := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location())
	return base.AddDate(0, 0, -offset)
}

// ResolveWeekStart возвращает начало недели (стартующей с дня start) для переданной даты YYYY-MM-DD (или текущей недели в UTC).
func ResolveWeekStart(week string, now time.Time, start time.Weekday) time.Time {
	base := TodayDateUTC(now)
	if s := strings.TrimSpace(week); s != "" {
		if parsed, ok := ParseStrictDate(s, time.UTC); ok {
			base = parsed
		}
	}
	return WeekStartOf(base, start)
}

// MondayOf возвращает понедельник календарной недели (Пн–Вс), содержащей дату d.
func MondayOf(d time.Time) time.Time {
	return WeekStartOf(d, time.Monday)
}

// ResolveMonday возвращает понедельник недели для переданной даты YYYY-MM-DD (или текущей недели в UTC).
func ResolveMonday(week string, now time.Time) time.Time {
	return ResolveWeekStart(week, now, time.Monday)
}

// ResolveMonthStart возвращает первое число месяца для YYYY-MM-DD / YYYY-MM (или текущего месяца в UTC).
func ResolveMonthStart(month string, now time.Time) time.Time {
	base := TodayDateUTC(now)
	if s := strings.TrimSpace(month); s != "" {
		if parsed, ok := ParseStrictDate(s, time.UTC); ok {
			base = parsed
		} else if len(s) == 7 {
			if parsed, err := time.ParseInLocation("2006-01", s, time.UTC); err == nil && parsed.Format("2006-01") == s {
				base = parsed
			}
		}
	}
	return time.Date(base.Year(), base.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// ResolveYearStart возвращает 1 января года для YYYY-MM-DD / YYYY (или текущего года в UTC).
func ResolveYearStart(year string, now time.Time) time.Time {
	base := TodayDateUTC(now)
	if s := strings.TrimSpace(year); s != "" {
		if parsed, ok := ParseStrictDate(s, time.UTC); ok {
			base = parsed
		} else if len(s) == 4 && isAllDigits(s) {
			if y, err := strconv.Atoi(s); err == nil && y >= 1970 && y <= 9999 {
				base = time.Date(y, time.January, 1, 0, 0, 0, 0, time.UTC)
			}
		}
	}
	return time.Date(base.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
}

// CalendarDaysInclusive возвращает число календарных дней между start и end включительно.
func CalendarDaysInclusive(start, end time.Time) int {
	s := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	e := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
	return int((e.Unix()-s.Unix())/86400) + 1
}

var cyrillicToLatin = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e",
	'ж': "zh", 'з': "z", 'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m",
	'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u",
	'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch",
	'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
}

// AsciiSlug формирует безопасный ASCII-slug для заголовка Content-Disposition.
func AsciiSlug(value string) string {
	var b strings.Builder
	prevDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if mapped, ok := cyrillicToLatin[r]; ok {
			if mapped != "" {
				b.WriteString(mapped)
				prevDash = false
			}
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
			continue
		}
		if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "polygon"
	}
	return res
}
