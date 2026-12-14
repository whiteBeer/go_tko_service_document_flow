package helper

import (
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// BuildXlsx формирует Excel-книгу (.xlsx) 1-в-1 со старым AnalyticsTKOController::streamXlsx:
// строка 1 — жирный заголовок, строка 3 — жирная шапка, закрепление B4,
// данные с 4-й строки (числа как numeric, пустые ячейки не заполняются),
// ширина колонок рассчитывается явно по максимальной длине текста в рунах.
func BuildXlsx(sheetTitle, caption string, headers []string, rows [][]string) ([]byte, error) {
	f := excelize.NewFile()
	defer func() {
		_ = f.Close()
	}()

	defaultSheet := f.GetSheetName(0)
	if err := f.SetSheetName(defaultSheet, sheetTitle); err != nil {
		return nil, fmt.Errorf("rename sheet: %w", err)
	}

	boldStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true},
	})
	if err != nil {
		return nil, fmt.Errorf("create bold style: %w", err)
	}

	// Строка 1: заголовок отчёта (полигон / период)
	if err := f.SetCellStr(sheetTitle, "A1", caption); err != nil {
		return nil, fmt.Errorf("set caption: %w", err)
	}
	if err := f.SetCellStyle(sheetTitle, "A1", "A1", boldStyle); err != nil {
		return nil, fmt.Errorf("style caption: %w", err)
	}

	colWidths := make([]int, len(headers))

	// Строка 3: шапка таблицы
	for idx, header := range headers {
		cell, err := excelize.CoordinatesToCellName(idx+1, 3)
		if err != nil {
			return nil, fmt.Errorf("header cell name: %w", err)
		}
		if err := f.SetCellStr(sheetTitle, cell, header); err != nil {
			return nil, fmt.Errorf("set header cell %s: %w", cell, err)
		}
		if l := utf8.RuneCountInString(header); l > colWidths[idx] {
			colWidths[idx] = l
		}
	}

	if len(headers) > 0 {
		lastHeaderCell, err := excelize.CoordinatesToCellName(len(headers), 3)
		if err != nil {
			return nil, fmt.Errorf("last header cell: %w", err)
		}
		if err := f.SetCellStyle(sheetTitle, "A3", lastHeaderCell, boldStyle); err != nil {
			return nil, fmt.Errorf("style headers: %w", err)
		}
	}

	// Закрепляем первую колонку и первые 3 строки (ячейка B4)
	if err := f.SetPanes(sheetTitle, &excelize.Panes{
		Freeze:      true,
		XSplit:      1,
		YSplit:      3,
		TopLeftCell: "B4",
		ActivePane:  "bottomRight",
	}); err != nil {
		return nil, fmt.Errorf("set panes: %w", err)
	}

	// Строки данных начиная с 4-й
	for rIdx, row := range rows {
		rowNum := rIdx + 4
		for cIdx, val := range row {
			if val == "" {
				continue
			}
			cell, err := excelize.CoordinatesToCellName(cIdx+1, rowNum)
			if err != nil {
				return nil, fmt.Errorf("data cell name: %w", err)
			}
			if cIdx < len(colWidths) {
				if l := utf8.RuneCountInString(val); l > colWidths[cIdx] {
					colWidths[cIdx] = l
				}
			}

			if isSignedDecimal(val) {
				if num, parseErr := strconv.ParseFloat(val, 64); parseErr == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
					if err := f.SetCellValue(sheetTitle, cell, num); err != nil {
						return nil, fmt.Errorf("set numeric cell %s: %w", cell, err)
					}
					continue
				}
			}

			if err := f.SetCellStr(sheetTitle, cell, val); err != nil {
				return nil, fmt.Errorf("set string cell %s: %w", cell, err)
			}
		}
	}

	// Явная ширина колонок (в excelize нет автоматического AutoSize)
	for idx, maxRunes := range colWidths {
		colName, err := excelize.ColumnNumberToName(idx + 1)
		if err != nil {
			return nil, fmt.Errorf("column name %d: %w", idx+1, err)
		}
		width := float64(maxRunes)*1.15 + 3.0
		if idx == 0 && width < 24 {
			width = 24
		}
		if width < 10 {
			width = 10
		}
		if width > 55 {
			width = 55
		}
		if err := f.SetColWidth(sheetTitle, colName, colName, width); err != nil {
			return nil, fmt.Errorf("set col width %s: %w", colName, err)
		}
	}

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("write xlsx buffer: %w", err)
	}
	return buf.Bytes(), nil
}
