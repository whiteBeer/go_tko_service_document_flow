package helper

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

func TestNormalizeLicenseNumber(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{" а 123-вс\u00a0180 ", "А123ВС180"},
		{"в666ут-05", "В666УТ05"},
		{"\tT 337 EX  180\n", "T337EX180"},
		{"   ---   ", ""},
	}
	for _, tc := range tests {
		if got := NormalizeLicenseNumber(tc.in); got != tc.want {
			t.Errorf("NormalizeLicenseNumber(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseTkoNumber(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		wantOk bool
		isNil  bool
	}{
		{"", "", true, true},
		{"   \u00a0 ", "", true, true},
		{"1 234,5", "1234.500", true, false},
		{"1\u00a0234,567", "1234.567", true, false},
		{"0", "0.000", true, false},
		{"99999999999.999", "99999999999.999", true, false},
		{"99999999999.9994", "99999999999.999", true, false},
		{"99999999999.9995", "", false, true},
		{"100000000000", "", false, true},
		{"-1", "", false, true},
		{"12.34.56", "", false, true},
		{"abc", "", false, true},
		{"1e5", "", false, true},
	}

	for _, tc := range tests {
		got, ok := ParseTkoNumber(tc.in)
		if ok != tc.wantOk {
			t.Errorf("ParseTkoNumber(%q) ok = %v, want %v", tc.in, ok, tc.wantOk)
			continue
		}
		if tc.isNil {
			if got != nil {
				t.Errorf("ParseTkoNumber(%q) = %q, want nil", tc.in, *got)
			}
			continue
		}
		if got == nil || *got != tc.want {
			t.Errorf("ParseTkoNumber(%q) = %v, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseGPSAndValidatePair(t *testing.T) {
	lat, ok := ParseGPSCoord("48,0158")
	if !ok || lat == nil || math.Abs(*lat-48.0158) > 1e-9 {
		t.Fatalf("unexpected lat: %v, ok=%v", lat, ok)
	}
	lng, ok := ParseGPSCoord(json.Number("37.8028"))
	if !ok || lng == nil || math.Abs(*lng-37.8028) > 1e-9 {
		t.Fatalf("unexpected lng: %v, ok=%v", lng, ok)
	}
	if !ValidateGPSPair(lat, lng) {
		t.Fatal("expected valid GPS pair")
	}
	if ValidateGPSPair(lat, nil) {
		t.Fatal("expected single coordinate to be invalid")
	}
	if !ValidateGPSPair(nil, nil) {
		t.Fatal("expected both nil to be valid")
	}

	outOfBounds := 91.0
	if ValidateGPSPair(&outOfBounds, lng) {
		t.Fatal("expected lat=91 to be invalid")
	}
	if _, ok := ParseGPSCoord("not-a-coord"); ok {
		t.Fatal("expected non-numeric string to fail")
	}
	if _, ok := ParseGPSCoord(true); ok {
		t.Fatal("expected bool to fail")
	}

	// Научная нотация JS в json.Number (например, 1e-7 / -1.5e-5) должна приниматься
	sciLat, ok := ParseGPSCoord(json.Number("1e-7"))
	if !ok || sciLat == nil || math.Abs(*sciLat-1e-7) > 1e-12 {
		t.Fatalf("expected json.Number scientific notation to pass, got %v ok=%v", sciLat, ok)
	}
	sciLng, ok := ParseGPSCoord(json.Number("-1.5e-5"))
	if !ok || sciLng == nil || math.Abs(*sciLng+1.5e-5) > 1e-12 {
		t.Fatalf("expected negative scientific notation to pass, got %v ok=%v", sciLng, ok)
	}
}

func TestParseVehicleDecimalRoundingOverflowAndSciNotation(t *testing.T) {
	// Округление до 100000000000.000 должно отклоняться (иначе Postgres NUMERIC(14,3) -> 22003)
	if _, ok := ParseVehicleDecimal("99999999999.9995"); ok {
		t.Fatal("expected 99999999999.9995 to fail after rounding to 1e11")
	}
	if _, ok := ParseVehicleDecimal(json.Number("99999999999.9996")); ok {
		t.Fatal("expected json.Number 99999999999.9996 to fail after rounding to 1e11")
	}

	// Валидная граница 99999999999.9994 -> 99999999999.999
	got, ok := ParseVehicleDecimal(json.Number("99999999999.9994"))
	if !ok || got == nil || *got != "99999999999.999" {
		t.Fatalf("got %v ok=%v, want 99999999999.999", got, ok)
	}

	// Научная нотация из JS (json.Number)
	sciSmall, ok := ParseVehicleDecimal(json.Number("1e-7"))
	if !ok || sciSmall == nil || *sciSmall != "0.000" {
		t.Fatalf("json.Number(1e-7) = %v ok=%v, want 0.000", sciSmall, ok)
	}
	sciBig, ok := ParseVehicleDecimal(json.Number("1.5e2"))
	if !ok || sciBig == nil || *sciBig != "150.000" {
		t.Fatalf("json.Number(1.5e2) = %v ok=%v, want 150.000", sciBig, ok)
	}
	if _, ok := ParseVehicleDecimal(json.Number("-1e-3")); ok {
		t.Fatal("expected negative json.Number to fail")
	}
}

func TestParseWeighedAtTruncationAndTZ(t *testing.T) {
	// Субсекунды должны усекаться вниз (.999999 -> .000), а не округляться вверх
	ts, err := ParseWeighedAt("2026-12-11T11:15:59.999999+03:00")
	if err != nil {
		t.Fatalf("ParseWeighedAt error: %v", err)
	}
	want := time.Date(2026, 12, 11, 8, 15, 59, 0, time.UTC)
	if !ts.Equal(want) {
		t.Fatalf("got %s, want %s", ts.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
	}

	// Наивная дата без TZ трактуется как UTC
	naive, err := ParseWeighedAt("2026-12-11 11:15:00")
	if err != nil {
		t.Fatalf("ParseWeighedAt naive error: %v", err)
	}
	wantNaive := time.Date(2026, 12, 11, 11, 15, 0, 0, time.UTC)
	if !naive.Equal(wantNaive) {
		t.Fatalf("got %s, want %s", naive.Format(time.RFC3339), wantNaive.Format(time.RFC3339))
	}
}

func TestUTCDateMath(t *testing.T) {
	// 2026-12-11 22:30 UTC -> начало сегодняшних суток в UTC = 2026-12-11 00:00 UTC
	now := time.Date(2026, 12, 11, 22, 30, 0, 0, time.UTC)
	todayStart := TodayStartUTC(now)
	wantStart := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	if !todayStart.Equal(wantStart) {
		t.Fatalf("TodayStartUTC = %s, want %s", todayStart.Format(time.RFC3339), wantStart.Format(time.RFC3339))
	}

	// Воскресенье 2026-12-13 -> понедельник этой недели 2026-12-07
	mon := ResolveMonday("2026-12-13", now)
	if mon.Format("2006-01-02") != "2026-12-07" {
		t.Fatalf("ResolveMonday(Sunday) = %s, want 2026-12-07", mon.Format("2006-01-02"))
	}

	// Понедельник 2026-12-07 -> 2026-12-07
	monSame := ResolveMonday("2026-12-07", now)
	if monSame.Format("2006-01-02") != "2026-12-07" {
		t.Fatalf("ResolveMonday(Monday) = %s, want 2026-12-07", monSame.Format("2006-01-02"))
	}

	// Невалидная строка -> текущая неделя в UTC (2026-12-11 пятница -> 2026-12-07)
	monFallback := ResolveMonday("invalid", now)
	if monFallback.Format("2006-01-02") != "2026-12-07" {
		t.Fatalf("ResolveMonday(fallback) = %s, want 2026-12-07", monFallback.Format("2006-01-02"))
	}

	// Неделя Пт–Чт: четверг 2026-12-10 -> пятница 2026-12-04; пятница 2026-12-11 -> 2026-12-11; понедельник 2026-12-14 -> 2026-12-11
	if got := ResolveWeekStart("2026-12-10", now, time.Friday).Format("2006-01-02"); got != "2026-12-04" {
		t.Fatalf("ResolveWeekStart(Thu, Friday) = %s, want 2026-12-04", got)
	}
	if got := ResolveWeekStart("2026-12-11", now, time.Friday).Format("2006-01-02"); got != "2026-12-11" {
		t.Fatalf("ResolveWeekStart(Fri, Friday) = %s, want 2026-12-11", got)
	}
	if got := ResolveWeekStart("2026-12-14", now, time.Friday).Format("2006-01-02"); got != "2026-12-11" {
		t.Fatalf("ResolveWeekStart(Mon, Friday) = %s, want 2026-12-11", got)
	}
	if got := ResolveWeekStart("", now, time.Friday).Format("2006-01-02"); got != "2026-12-11" {
		t.Fatalf("ResolveWeekStart(empty, Friday) = %s, want 2026-12-11", got)
	}

	// Форматирование суммы без артефактов float64 (12.1 + 12.2 = 24.3, не 24.299999999999997)
	if got := FormatSumFloat(12.1 + 12.2); got != "24.3" {
		t.Fatalf("FormatSumFloat(12.1+12.2) = %q, want 24.3", got)
	}
}

func TestAsciiSlug(t *testing.T) {
	if got := AsciiSlug("Полигон «Донецк-Север» №1"); got != "poligon-donetsk-sever-1" {
		t.Fatalf("AsciiSlug = %q, want poligon-donetsk-sever-1", got)
	}
	if got := AsciiSlug("!!!"); got != "polygon" {
		t.Fatalf("AsciiSlug fallback = %q, want polygon", got)
	}
}
