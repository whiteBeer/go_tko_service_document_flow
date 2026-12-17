package helper

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

const (
	tkoReportSheetName = "Отчёт ТКО"
	tkoDateNumFmt      = "[$-419]d mmm"

	colorBorderThin   = "BFBFBF"
	colorBorderMedium = "334155"
	colorTitleFill    = "EEF2F7"
	colorHeaderFill   = "DCE6F1"
	colorSummaryFill  = "F8FAFC"
	colorTotalFill    = "E6E0EC"
	colorMachinery    = "EFF6FF"
	colorPolygonFill  = "FFF2A6"
	colorDensityFill  = "FFE57F"
)

var ruMonthsNominative = [12]string{
	"январь", "февраль", "март", "апрель", "май", "июнь",
	"июль", "август", "сентябрь", "октябрь", "ноябрь", "декабрь",
}

// TkoReportMachineryRow описывает строку вида техники внутри блока полигона.
type TkoReportMachineryRow struct {
	Label  string
	Values []*float64 // длина == len(Dates), nil — пустая ячейка
}

// TkoReportPolygon описывает заполненный полигон в сводном отчёте ТКО.
type TkoReportPolygon struct {
	Name         string
	GpsLat       *float64
	GpsLng       *float64
	MetricValues [][]*float64 // len == len(MetricLabels), каждая строка len == len(Dates)
	Machinery    []TkoReportMachineryRow
}

// TkoReportSpec задаёт все входные данные для генерации отчёта ТКО (.xlsx).
type TkoReportSpec struct {
	StartDate             time.Time
	EndDate               time.Time
	Dates                 []time.Time
	MetricLabels          []string // 8 числовых метрик (0: Мусоровозы, 1: Вес ТКО мусоровозы)
	MachinerySummaryLabel string   // подпись 9-й строки шапки ("Работа техники (ч)")
	Polygons              []TkoReportPolygon
}

type cellStyleKey struct {
	bold        bool
	fontSize    float64
	hAlign      string
	fill        string
	numFmt      int
	customFmt   string
	topBorder   int
	botBorder   int
	leftBorder  int
	rightBorder int
}

type reportStyleCache struct {
	f   *excelize.File
	ids map[cellStyleKey]int
}

func newReportStyleCache(f *excelize.File) *reportStyleCache {
	return &reportStyleCache{f: f, ids: make(map[cellStyleKey]int)}
}

func (c *reportStyleCache) get(k cellStyleKey) (int, error) {
	if id, ok := c.ids[k]; ok {
		return id, nil
	}

	size := k.fontSize
	if size == 0 {
		size = 10
	}

	borders := make([]excelize.Border, 0, 4)
	addBorder := func(side string, style int) {
		if style == 0 {
			return
		}
		color := colorBorderThin
		if style >= 2 {
			color = colorBorderMedium
		}
		borders = append(borders, excelize.Border{Type: side, Color: color, Style: style})
	}
	addBorder("top", k.topBorder)
	addBorder("bottom", k.botBorder)
	addBorder("left", k.leftBorder)
	addBorder("right", k.rightBorder)

	st := &excelize.Style{
		Font: &excelize.Font{
			Family: "Arial",
			Size:   size,
			Bold:   k.bold,
		},
		Alignment: &excelize.Alignment{
			Horizontal: k.hAlign,
			Vertical:   "center",
			WrapText:   true,
		},
		Border: borders,
	}
	if k.fill != "" {
		st.Fill = excelize.Fill{
			Type:    "pattern",
			Color:   []string{k.fill},
			Pattern: 1,
		}
	}
	if k.customFmt != "" {
		cf := k.customFmt
		st.CustomNumFmt = &cf
	} else if k.numFmt != 0 {
		st.NumFmt = k.numFmt
	}

	id, err := c.f.NewStyle(st)
	if err != nil {
		return 0, err
	}
	c.ids[k] = id
	return id, nil
}

// BuildTkoReportXlsx формирует сводный отчёт ТКО (.xlsx) по диапазону дат:
// строка 1 — заголовок периода, строка 2 — шапка с настоящими датами Excel,
// строки 3..11 — итоги по всем полигонам (8 числовых метрик + сумма работы техники) живыми формулами,
// с 12-й строки — блоки заполненных полигонов с формулами итогов и расчётом удельного веса.
func BuildTkoReportXlsx(spec TkoReportSpec) ([]byte, error) {
	f := excelize.NewFile()
	defer func() {
		_ = f.Close()
	}()

	defaultSheet := f.GetSheetName(0)
	if err := f.SetSheetName(defaultSheet, tkoReportSheetName); err != nil {
		return nil, fmt.Errorf("rename sheet: %w", err)
	}

	fullCalc := true
	_ = f.SetCalcProps(&excelize.CalcPropsOptions{FullCalcOnLoad: &fullCalc})

	styles := newReportStyleCache(f)
	numDays := len(spec.Dates)
	numMetrics := len(spec.MetricLabels)
	lastColIdx := 3 + numDays // A=1, B=2, C=3, D..=4..
	lastDayCol, err := excelize.ColumnNumberToName(lastColIdx)
	if err != nil {
		return nil, fmt.Errorf("last day col: %w", err)
	}

	dayCols := make([]string, numDays)
	for i := 0; i < numDays; i++ {
		col, err := excelize.ColumnNumberToName(4 + i)
		if err != nil {
			return nil, fmt.Errorf("day col %d: %w", i, err)
		}
		dayCols[i] = col
	}

	// Предвычисляем стартовые строки блоков полигонов (сразу после шапки итогов).
	summaryStartRow := 3
	summaryMachineryRow := summaryStartRow + numMetrics
	polyStartRows := make([]int, len(spec.Polygons))
	curRow := summaryMachineryRow + 1
	for i, poly := range spec.Polygons {
		polyStartRows[i] = curRow
		curRow += numMetrics + len(poly.Machinery)
	}

	// === Строка 1: заголовок отчёта ===
	title := formatReportTitle(spec.StartDate, spec.EndDate)
	if err := f.SetCellStr(tkoReportSheetName, "A1", title); err != nil {
		return nil, fmt.Errorf("set title: %w", err)
	}
	if err := f.MergeCell(tkoReportSheetName, "A1", lastDayCol+"1"); err != nil {
		return nil, fmt.Errorf("merge title: %w", err)
	}
	titleStyle, err := styles.get(cellStyleKey{
		bold: true, fontSize: 12, hAlign: "left", fill: colorTitleFill,
		topBorder: 1, botBorder: 1, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return nil, err
	}
	if err := f.SetCellStyle(tkoReportSheetName, "A1", lastDayCol+"1", titleStyle); err != nil {
		return nil, err
	}
	_ = f.SetRowHeight(tkoReportSheetName, 1, 24)

	// === Строка 2: заголовки колонок и даты ===
	_ = f.SetCellStr(tkoReportSheetName, "A2", "Полигон")
	_ = f.SetCellStr(tkoReportSheetName, "B2", "Показатель")
	_ = f.SetCellStr(tkoReportSheetName, "C2", "Итого")
	headerStyle, err := styles.get(cellStyleKey{
		bold: true, hAlign: "center", fill: colorHeaderFill,
		topBorder: 1, botBorder: 2, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return nil, err
	}
	if err := f.SetCellStyle(tkoReportSheetName, "A2", "C2", headerStyle); err != nil {
		return nil, err
	}

	dateHeaderStyle, err := styles.get(cellStyleKey{
		bold: true, hAlign: "center", fill: colorHeaderFill, customFmt: tkoDateNumFmt,
		topBorder: 1, botBorder: 2, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return nil, err
	}
	for i, d := range spec.Dates {
		cell := dayCols[i] + "2"
		excelDate := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
		if err := f.SetCellValue(tkoReportSheetName, cell, excelDate); err != nil {
			return nil, fmt.Errorf("set date %s: %w", cell, err)
		}
	}
	if numDays > 0 {
		if err := f.SetCellStyle(tkoReportSheetName, "D2", lastDayCol+"2", dateHeaderStyle); err != nil {
			return nil, err
		}
	}
	_ = f.SetRowHeight(tkoReportSheetName, 2, 24)

	// Закрепляем верхние 2 строки и левые 3 колонки (D3)
	if err := f.SetPanes(tkoReportSheetName, &excelize.Panes{
		Freeze:      true,
		XSplit:      3,
		YSplit:      2,
		TopLeftCell: "D3",
		ActivePane:  "bottomRight",
	}); err != nil {
		return nil, fmt.Errorf("set panes: %w", err)
	}

	// Ширину колонки B подгоняем по самой длинной подписи показателя/техники
	maxLabelRunes := utf8.RuneCountInString(spec.MachinerySummaryLabel)
	for _, lbl := range spec.MetricLabels {
		if l := utf8.RuneCountInString(lbl); l > maxLabelRunes {
			maxLabelRunes = l
		}
	}

	// === Строки 3..11: шапка итогов по всем полигонам ===
	summaryAEnd := fmt.Sprintf("A%d", summaryMachineryRow)
	_ = f.SetCellStr(tkoReportSheetName, "A3", "Итого по полигонам")
	if err := f.MergeCell(tkoReportSheetName, "A3", summaryAEnd); err != nil {
		return nil, fmt.Errorf("merge summary A: %w", err)
	}
	for r := summaryStartRow; r <= summaryMachineryRow; r++ {
		topB, botB := 0, 0
		if r == summaryStartRow {
			topB = 2
		}
		if r == summaryMachineryRow {
			botB = 2
		}
		st, err := styles.get(cellStyleKey{
			bold: true, hAlign: "center", fill: colorTitleFill,
			topBorder: topB, botBorder: botB, leftBorder: 1, rightBorder: 1,
		})
		if err != nil {
			return nil, err
		}
		cell := fmt.Sprintf("A%d", r)
		_ = f.SetCellStyle(tkoReportSheetName, cell, cell, st)
	}

	for mIdx := 0; mIdx < numMetrics; mIdx++ {
		r := summaryStartRow + mIdx
		_ = f.SetRowHeight(tkoReportSheetName, r, 19)
		_ = f.SetCellStr(tkoReportSheetName, fmt.Sprintf("B%d", r), spec.MetricLabels[mIdx])
		_ = f.SetCellFormula(tkoReportSheetName, fmt.Sprintf("C%d", r), fmt.Sprintf("SUM(D%d:%s%d)", r, lastDayCol, r))

		for dIdx, col := range dayCols {
			refs := make([]string, 0, len(spec.Polygons))
			for pIdx := range spec.Polygons {
				refs = append(refs, fmt.Sprintf("%s%d", col, polyStartRows[pIdx]+mIdx))
			}
			_ = f.SetCellFormula(tkoReportSheetName, fmt.Sprintf("%s%d", col, r), fmt.Sprintf("SUM(%s)", strings.Join(refs, ",")))
			_ = dIdx
		}

		if err := applySummaryRowStyles(f, styles, r, lastDayCol, colorSummaryFill, false); err != nil {
			return nil, err
		}
	}

	// Строка 11: общая сумма работы техники по всем полигонам
	_ = f.SetRowHeight(tkoReportSheetName, summaryMachineryRow, 19)
	_ = f.SetCellStr(tkoReportSheetName, fmt.Sprintf("B%d", summaryMachineryRow), spec.MachinerySummaryLabel)
	_ = f.SetCellFormula(
		tkoReportSheetName,
		fmt.Sprintf("C%d", summaryMachineryRow),
		fmt.Sprintf("SUM(D%d:%s%d)", summaryMachineryRow, lastDayCol, summaryMachineryRow),
	)
	for _, col := range dayCols {
		refs := make([]string, 0, len(spec.Polygons))
		for pIdx, poly := range spec.Polygons {
			if len(poly.Machinery) == 0 {
				continue
			}
			mStart := polyStartRows[pIdx] + numMetrics
			mEnd := mStart + len(poly.Machinery) - 1
			if mStart == mEnd {
				refs = append(refs, fmt.Sprintf("%s%d", col, mStart))
			} else {
				refs = append(refs, fmt.Sprintf("%s%d:%s%d", col, mStart, col, mEnd))
			}
		}
		cell := fmt.Sprintf("%s%d", col, summaryMachineryRow)
		if len(refs) > 0 {
			_ = f.SetCellFormula(tkoReportSheetName, cell, fmt.Sprintf("SUM(%s)", strings.Join(refs, ",")))
		} else {
			_ = f.SetCellValue(tkoReportSheetName, cell, 0.0)
		}
	}
	if err := applySummaryRowStyles(f, styles, summaryMachineryRow, lastDayCol, colorMachinery, true); err != nil {
		return nil, err
	}

	// === Блоки заполненных полигонов ===
	for pIdx, poly := range spec.Polygons {
		startRow := polyStartRows[pIdx]
		blockHeight := numMetrics + len(poly.Machinery)
		endRow := startRow + blockHeight - 1
		densityLabelRow := endRow - 1
		densityValueRow := endRow

		// Колонка A: название + GPS (объединение до строки перед "Удельный вес")
		polyTitle := poly.Name
		if poly.GpsLat != nil && poly.GpsLng != nil {
			polyTitle = fmt.Sprintf("%s\nGPS: %.6f, %.6f", poly.Name, *poly.GpsLat, *poly.GpsLng)
		}
		_ = f.SetCellStr(tkoReportSheetName, fmt.Sprintf("A%d", startRow), polyTitle)
		if densityLabelRow-1 > startRow {
			if err := f.MergeCell(
				tkoReportSheetName,
				fmt.Sprintf("A%d", startRow),
				fmt.Sprintf("A%d", densityLabelRow-1),
			); err != nil {
				return nil, fmt.Errorf("merge polygon %d col A: %w", pIdx, err)
			}
		}
		for r := startRow; r < densityLabelRow; r++ {
			topB, botB := 0, 0
			if r == startRow {
				topB = 2
			}
			if r == densityLabelRow-1 {
				botB = 1
			}
			st, err := styles.get(cellStyleKey{
				bold: true, hAlign: "center", fill: colorPolygonFill,
				topBorder: topB, botBorder: botB, leftBorder: 1, rightBorder: 1,
			})
			if err != nil {
				return nil, err
			}
			cell := fmt.Sprintf("A%d", r)
			_ = f.SetCellStyle(tkoReportSheetName, cell, cell, st)
		}

		// Колонка A: "Удельный вес" и формула (Вес мусоровозов * 1000 / Объём мусоровозов)
		_ = f.SetCellStr(tkoReportSheetName, fmt.Sprintf("A%d", densityLabelRow), "Удельный вес")
		densityLabelStyle, err := styles.get(cellStyleKey{
			bold: true, hAlign: "center", fill: colorDensityFill,
			topBorder: 1, botBorder: 1, leftBorder: 1, rightBorder: 1,
		})
		if err != nil {
			return nil, err
		}
		_ = f.SetCellStyle(tkoReportSheetName, fmt.Sprintf("A%d", densityLabelRow), fmt.Sprintf("A%d", densityLabelRow), densityLabelStyle)

		_ = f.SetCellFormula(
			tkoReportSheetName,
			fmt.Sprintf("A%d", densityValueRow),
			fmt.Sprintf("IFERROR(C%d*1000/C%d,0)", startRow+1, startRow),
		)
		densityValStyle, err := styles.get(cellStyleKey{
			bold: true, hAlign: "center", fill: colorDensityFill, numFmt: 4,
			topBorder: 1, botBorder: 2, leftBorder: 1, rightBorder: 1,
		})
		if err != nil {
			return nil, err
		}
		_ = f.SetCellStyle(tkoReportSheetName, fmt.Sprintf("A%d", densityValueRow), fmt.Sprintf("A%d", densityValueRow), densityValStyle)

		// Строки 0..7: числовые метрики
		for mIdx := 0; mIdx < numMetrics; mIdx++ {
			r := startRow + mIdx
			_ = f.SetRowHeight(tkoReportSheetName, r, 19)
			_ = f.SetCellStr(tkoReportSheetName, fmt.Sprintf("B%d", r), spec.MetricLabels[mIdx])
			_ = f.SetCellFormula(tkoReportSheetName, fmt.Sprintf("C%d", r), fmt.Sprintf("SUM(D%d:%s%d)", r, lastDayCol, r))

			if mIdx < len(poly.MetricValues) {
				for dIdx, val := range poly.MetricValues[mIdx] {
					if val == nil {
						continue
					}
					_ = f.SetCellValue(tkoReportSheetName, fmt.Sprintf("%s%d", dayCols[dIdx], r), *val)
				}
			}

			if err := applyPolygonRowStyles(f, styles, r, lastDayCol, "", r == startRow, r == endRow); err != nil {
				return nil, err
			}
		}

		// Строки 8+: заполненные виды техники полигона
		for j, mach := range poly.Machinery {
			r := startRow + numMetrics + j
			_ = f.SetRowHeight(tkoReportSheetName, r, 19)
			_ = f.SetCellStr(tkoReportSheetName, fmt.Sprintf("B%d", r), mach.Label)
			if l := utf8.RuneCountInString(mach.Label); l > maxLabelRunes {
				maxLabelRunes = l
			}
			_ = f.SetCellFormula(tkoReportSheetName, fmt.Sprintf("C%d", r), fmt.Sprintf("SUM(D%d:%s%d)", r, lastDayCol, r))

			for dIdx, val := range mach.Values {
				if val == nil {
					continue
				}
				_ = f.SetCellValue(tkoReportSheetName, fmt.Sprintf("%s%d", dayCols[dIdx], r), *val)
			}

			if err := applyPolygonRowStyles(f, styles, r, lastDayCol, colorMachinery, false, r == endRow); err != nil {
				return nil, err
			}
		}
	}

	// === Ширины колонок ===
	_ = f.SetColWidth(tkoReportSheetName, "A", "A", 28)
	bWidth := float64(maxLabelRunes)*1.12 + 3.0
	if bWidth < 30 {
		bWidth = 30
	}
	if bWidth > 46 {
		bWidth = 46
	}
	_ = f.SetColWidth(tkoReportSheetName, "B", "B", bWidth)
	_ = f.SetColWidth(tkoReportSheetName, "C", "C", 15)
	if numDays > 0 {
		_ = f.SetColWidth(tkoReportSheetName, "D", lastDayCol, 12)
	}

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("write xlsx buffer: %w", err)
	}
	return buf.Bytes(), nil
}

func applySummaryRowStyles(
	f *excelize.File,
	styles *reportStyleCache,
	row int,
	lastDayCol, fill string,
	isLast bool,
) error {
	botB := 1
	if isLast {
		botB = 2
	}
	labelStyle, err := styles.get(cellStyleKey{
		bold: true, hAlign: "left", fill: fill,
		topBorder: 1, botBorder: botB, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return err
	}
	totalStyle, err := styles.get(cellStyleKey{
		bold: true, hAlign: "right", fill: colorTotalFill, numFmt: 4,
		topBorder: 1, botBorder: botB, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return err
	}
	dayStyle, err := styles.get(cellStyleKey{
		bold: true, hAlign: "right", fill: fill, numFmt: 4,
		topBorder: 1, botBorder: botB, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return err
	}

	bCell := fmt.Sprintf("B%d", row)
	cCell := fmt.Sprintf("C%d", row)
	_ = f.SetCellStyle(tkoReportSheetName, bCell, bCell, labelStyle)
	_ = f.SetCellStyle(tkoReportSheetName, cCell, cCell, totalStyle)
	_ = f.SetCellStyle(tkoReportSheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("%s%d", lastDayCol, row), dayStyle)
	return nil
}

func applyPolygonRowStyles(
	f *excelize.File,
	styles *reportStyleCache,
	row int,
	lastDayCol, fill string,
	isFirst, isLast bool,
) error {
	topB, botB := 1, 1
	if isFirst {
		topB = 2
	}
	if isLast {
		botB = 2
	}

	labelStyle, err := styles.get(cellStyleKey{
		bold: true, hAlign: "left", fill: fill,
		topBorder: topB, botBorder: botB, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return err
	}
	totalStyle, err := styles.get(cellStyleKey{
		bold: true, hAlign: "right", fill: colorTotalFill, numFmt: 4,
		topBorder: topB, botBorder: botB, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return err
	}
	dayStyle, err := styles.get(cellStyleKey{
		bold: false, hAlign: "right", fill: fill, numFmt: 4,
		topBorder: topB, botBorder: botB, leftBorder: 1, rightBorder: 1,
	})
	if err != nil {
		return err
	}

	bCell := fmt.Sprintf("B%d", row)
	cCell := fmt.Sprintf("C%d", row)
	_ = f.SetCellStyle(tkoReportSheetName, bCell, bCell, labelStyle)
	_ = f.SetCellStyle(tkoReportSheetName, cCell, cCell, totalStyle)
	_ = f.SetCellStyle(tkoReportSheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("%s%d", lastDayCol, row), dayStyle)
	return nil
}

func formatReportTitle(startDate, endDate time.Time) string {
	isFullCalendarMonth := startDate.Day() == 1 &&
		endDate.Year() == startDate.Year() &&
		endDate.Month() == startDate.Month() &&
		endDate.AddDate(0, 0, 1).Day() == 1

	if isFullCalendarMonth {
		return "Полигоны " + ruMonthsNominative[startDate.Month()-1] + " " + strconv.Itoa(startDate.Year())
	}
	if startDate.Equal(endDate) {
		return "Полигоны " + startDate.Format("02.01.2006")
	}
	return fmt.Sprintf("Полигоны %s — %s", startDate.Format("02.01.2006"), endDate.Format("02.01.2006"))
}
