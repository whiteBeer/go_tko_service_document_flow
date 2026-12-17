package helper

import (
	"archive/zip"
	"bytes"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func floatPtr(v float64) *float64 { return &v }

func TestBuildTkoReportXlsxReadableAndFormulas(t *testing.T) {
	metricLabels := []string{
		"Мусоровозы (м³)",
		"Вес ТКО мусоровозы (тонны)",
		"Контейнеры (м³)",
		"Ломовозы (м³)",
		"Вес ТКО конт., ломов (тонны)",
		"Растительные (м³)",
		"Строительные (тонны)",
		"Терминал (рубли)",
	}

	d1 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

	spec := TkoReportSpec{
		StartDate:             d1,
		EndDate:               d2,
		Dates:                 []time.Time{d1, d2},
		MetricLabels:          metricLabels,
		MachinerySummaryLabel: "Работа техники (ч)",
		Polygons: []TkoReportPolygon{
			{
				Name:   "Петровский полигон",
				GpsLat: floatPtr(47.942222),
				GpsLng: floatPtr(37.577377),
				MetricValues: [][]*float64{
					{floatPtr(100), floatPtr(200)}, // Мусоровозы (row 13) -> total 300
					{floatPtr(15), floatPtr(30)},   // Вес ТКО мусоровозы (row 14) -> total 45 -> density 150
					{floatPtr(10), nil},            // Контейнеры (row 15) -> total 10
					{nil, nil},                     // Ломовозы
					{nil, nil},                     // Вес конт.
					{nil, nil},                     // Растительные
					{nil, nil},                     // Строительные
					{floatPtr(5000.5), nil},        // Терминал
				},
				Machinery: []TkoReportMachineryRow{
					{Label: "Работа ELAZ 8196 (ч)", Values: []*float64{floatPtr(4.5), floatPtr(3.5)}}, // row 21 -> total 8
					{Label: "Работа Трактора (ч)", Values: []*float64{nil, floatPtr(2)}},             // row 22 -> total 2
				},
			},
			{
				Name: "Ларинский полигон",
				MetricValues: [][]*float64{
					{nil, nil}, // Мусоровозы (row 23) -> 0 -> density IFERROR(...,0) == 0
					{nil, nil},
					{floatPtr(20), floatPtr(5)},
					{nil, nil},
					{nil, nil},
					{nil, nil},
					{nil, nil},
					{nil, nil},
				},
				Machinery: nil,
			},
		},
	}

	raw, err := BuildTkoReportXlsx(spec)
	if err != nil {
		t.Fatalf("BuildTkoReportXlsx error: %v", err)
	}

	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("excelize.OpenReader error: %v", err)
	}
	defer f.Close()

	if f.GetSheetName(0) != "Отчёт ТКО" {
		t.Fatalf("sheet title = %q, want Отчёт ТКО", f.GetSheetName(0))
	}

	a1, _ := f.GetCellValue("Отчёт ТКО", "A1")
	if a1 != "Полигоны 01.12.2026 — 02.12.2026" {
		t.Fatalf("A1 = %q, want Полигоны 01.12.2026 — 02.12.2026", a1)
	}

	// Заголовок полигона с GPS и формула удельного веса (строки 12..21 -> label=20, val=21)
	a12, _ := f.GetCellValue("Отчёт ТКО", "A12")
	if a12 != "Петровский полигон\nGPS: 47.942222, 37.577377" {
		t.Fatalf("A12 = %q", a12)
	}
	a20, _ := f.GetCellValue("Отчёт ТКО", "A20")
	if a20 != "Удельный вес" {
		t.Fatalf("A20 = %q, want Удельный вес", a20)
	}
	densityFormula, _ := f.GetCellFormula("Отчёт ТКО", "A21")
	if densityFormula != "IFERROR(C13*1000/C12,0)" {
		t.Fatalf("A21 formula = %q", densityFormula)
	}

	// Проверяем формулы в шапке (строка 3 — Мусоровозы, строка 5 — Контейнеры, строка 11 — Работа техники)
	fD3, _ := f.GetCellFormula("Отчёт ТКО", "D3")
	if fD3 != "SUM(D12,D22)" {
		t.Fatalf("D3 formula = %q, want SUM(D12,D22)", fD3)
	}
	fC3, _ := f.GetCellFormula("Отчёт ТКО", "C3")
	if fC3 != "SUM(D3:E3)" {
		t.Fatalf("C3 formula = %q, want SUM(D3:E3)", fC3)
	}
	fD11, _ := f.GetCellFormula("Отчёт ТКО", "D11")
	if fD11 != "SUM(D20:D21)" {
		t.Fatalf("D11 formula = %q, want SUM(D20:D21)", fD11)
	}

	// Проверяем вычисление живых формул через excelize CalcCellValue
	assertCalc := func(cell string, want float64) {
		t.Helper()
		rawVal, err := f.CalcCellValue("Отчёт ТКО", cell)
		if err != nil {
			t.Fatalf("CalcCellValue(%s) error: %v", cell, err)
		}
		got, err := strconv.ParseFloat(rawVal, 64)
		if err != nil {
			t.Fatalf("CalcCellValue(%s) = %q not float: %v", cell, rawVal, err)
		}
		if math.Abs(got-want) > 0.001 {
			t.Fatalf("CalcCellValue(%s) = %v, want %v", cell, got, want)
		}
	}
	assertCalc("C3", 300)  // Мусоровозы всего
	assertCalc("C4", 45)   // Вес ТКО мусоровозы всего
	assertCalc("C5", 35)   // Контейнеры (10 + 20 + 5)
	assertCalc("D11", 4.5) // Работа техники день 1
	assertCalc("E11", 5.5) // Работа техники день 2 (3.5 + 2)
	assertCalc("C11", 10)  // Работа техники итого
	assertCalc("A21", 150) // Удельный вес Петровского (45*1000/300)
	assertCalc("A29", 0)   // Удельный вес Ларинского при нулевом объёме -> 0 без #DIV/0!

	// Пустые дни остаются пустыми (не 0)
	e14, _ := f.GetCellValue("Отчёт ТКО", "E14")
	if e14 != "" {
		t.Fatalf("E14 = %q, want empty", e14)
	}

	// Проверяем закрепление D3 и полный календарный месяц в заголовке
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	foundFreeze := false
	for _, zf := range zr.File {
		if zf.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open sheet1.xml: %v", err)
		}
		xmlBytes, _ := io.ReadAll(rc)
		_ = rc.Close()
		xmlStr := string(xmlBytes)
		if strings.Contains(xmlStr, `xSplit="3"`) &&
			strings.Contains(xmlStr, `ySplit="2"`) &&
			strings.Contains(xmlStr, `topLeftCell="D3"`) &&
			strings.Contains(xmlStr, `state="frozen"`) {
			foundFreeze = true
		}
	}
	if !foundFreeze {
		t.Fatal("expected frozen pane at D3 in xl/worksheets/sheet1.xml")
	}

	fullMonthTitle := formatReportTitle(
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
	)
	if fullMonthTitle != "Полигоны декабрь 2026" {
		t.Fatalf("fullMonthTitle = %q, want Полигоны декабрь 2026", fullMonthTitle)
	}
}
