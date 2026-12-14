package helper

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

func TestBuildXlsxReadableAndValid(t *testing.T) {
	headers := []string{"Метрика", "Пн 07.12", "Вт 08.12", "Итого"}
	rows := [][]string{
		{"Мусоровозы, м³", "12.5", "7.5", "20"},
		{"Работа техники, дн.", "Трактор: 8 ч", "", "1"},
		{"Задымление, дн.", "", "", ""},
	}

	raw, err := BuildXlsx("Аналитика ТКО", "Полигон «Тест» — период 07.12.2026 — 13.12.2026", headers, rows)
	if err != nil {
		t.Fatalf("BuildXlsx error: %v", err)
	}

	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("excelize.OpenReader error: %v", err)
	}
	defer f.Close()

	if f.GetSheetName(0) != "Аналитика ТКО" {
		t.Fatalf("sheet title = %q, want Аналитика ТКО", f.GetSheetName(0))
	}

	caption, err := f.GetCellValue("Аналитика ТКО", "A1")
	if err != nil || caption != "Полигон «Тест» — период 07.12.2026 — 13.12.2026" {
		t.Fatalf("A1 = %q, err=%v", caption, err)
	}

	h1, _ := f.GetCellValue("Аналитика ТКО", "A3")
	h4, _ := f.GetCellValue("Аналитика ТКО", "D3")
	if h1 != "Метрика" || h4 != "Итого" {
		t.Fatalf("unexpected headers: A3=%q D3=%q", h1, h4)
	}

	// Числовые ячейки должны иметь тип Unset (число в excelize) и значение "12.5" / "20"
	numType, err := f.GetCellType("Аналитика ТКО", "B4")
	if err != nil {
		t.Fatalf("GetCellType B4: %v", err)
	}
	if numType == excelize.CellTypeInlineString || numType == excelize.CellTypeSharedString {
		t.Fatalf("expected B4 to be numeric, got string type %v", numType)
	}
	b4, _ := f.GetCellValue("Аналитика ТКО", "B4")
	d4, _ := f.GetCellValue("Аналитика ТКО", "D4")
	if b4 != "12.5" || d4 != "20" {
		t.Fatalf("B4=%q D4=%q, want 12.5 and 20", b4, d4)
	}

	// Текстовая ячейка
	b5, _ := f.GetCellValue("Аналитика ТКО", "B5")
	if b5 != "Трактор: 8 ч" {
		t.Fatalf("B5=%q, want Трактор: 8 ч", b5)
	}

	// Пустая ячейка остаётся пустой
	d6, _ := f.GetCellValue("Аналитика ТКО", "D6")
	if d6 != "" {
		t.Fatalf("D6=%q, want empty", d6)
	}

	// Явная ширина колонок выставлена
	wA, err := f.GetColWidth("Аналитика ТКО", "A")
	if err != nil || wA < 24 {
		t.Fatalf("col A width = %v (err=%v), want >= 24", wA, err)
	}
	wB, err := f.GetColWidth("Аналитика ТКО", "B")
	if err != nil || wB < 10 {
		t.Fatalf("col B width = %v (err=%v), want >= 10", wB, err)
	}

	// Проверяем закрепление области B4 (xSplit="1" ySplit="3" topLeftCell="B4" state="frozen")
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
		if strings.Contains(xmlStr, `xSplit="1"`) &&
			strings.Contains(xmlStr, `ySplit="3"`) &&
			strings.Contains(xmlStr, `topLeftCell="B4"`) &&
			strings.Contains(xmlStr, `state="frozen"`) {
			foundFreeze = true
		}
	}
	if !foundFreeze {
		t.Fatal("expected frozen pane at B4 in xl/worksheets/sheet1.xml")
	}
}
