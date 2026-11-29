package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/xuri/excelize/v2"
)

const (
	excelMoneyLimit     = 999_999_999_999_999
	excelPrecisionError = "Сумма вне точности Excel"
	excelMime           = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

type excelBook struct {
	*excelize.File
	ctx                                 context.Context
	err                                 error
	arrays                              map[string][]string
	textOverflow                        [][]any
	headers                             []struct{ sheet, from, to string }
	headerStyle, dateStyle, amountStyle int
}

func registerExportAPI(mux *http.ServeMux, store *Store) {
	mux.HandleFunc("GET /api/export.xlsx", func(w http.ResponseWriter, r *http.Request) {
		snapshot, err := store.readExport(r.Context())
		if err != nil {
			apiFailure(w, err)
			return
		}
		output, err := makeExcel(r.Context(), snapshot)
		if err != nil {
			var problem *problem
			if errors.As(err, &problem) {
				fail(w, problem.status, problem.message)
				return
			}
			fail(w, http.StatusInternalServerError, "Не удалось собрать Excel-файл. Попробуйте скачать его ещё раз.")
			return
		}
		filename := "vypiska-" + snapshot.now.Format("2006-01-02") + ".xlsx"
		w.Header().Set("Content-Type", excelMime)
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(output)))
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(output)
	})
}

func makeExcel(ctx context.Context, snapshot exportSnapshot) ([]byte, error) {
	book := &excelBook{File: excelize.NewFile(), ctx: ctx, arrays: make(map[string][]string)}
	defer book.Close()
	book.styles()
	book.check(book.SetSheetName("Sheet1", "Обзор"))
	for _, sheet := range []string{"Структура", "Динамика", "Лимит"} {
		book.sheet(sheet)
	}
	book.writeSource(snapshot)
	hasLimit := false
	for _, table := range snapshot.tables {
		if table.sheet == "Настройки" && len(table.rows) > 0 {
			hasLimit = table.rows[0][0] != nil
		}
	}
	book.writeAnalytics(hasLimit)
	book.writePlans(snapshot)
	if len(book.textOverflow) != 0 {
		book.table(exportTable{"Продолжения текста", []string{"Лист", "Ячейка", "Часть", "Текст"}, book.textOverflow}, "")
	}
	for _, header := range book.headers {
		book.format(header.sheet, header.from, header.to, book.headerStyle)
	}
	auto, mode := true, "auto"
	book.check(book.SetCalcProps(&excelize.CalcPropsOptions{CalcMode: &mode, FullCalcOnLoad: &auto}))
	if book.err != nil {
		return nil, book.err
	}
	var file bytes.Buffer
	if err := book.Write(&file); err != nil {
		return nil, err
	}
	return addExcelArrayMetadata(ctx, file.Bytes(), book.arrays)
}

func (b *excelBook) check(err error) {
	if b.err == nil && err != nil {
		b.err = err
	}
}

func (b *excelBook) styles() {
	var err error
	b.headerStyle, err = b.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"254B43"}, Pattern: 1}, Alignment: &excelize.Alignment{WrapText: true, Vertical: "center"}})
	b.check(err)
	dateFormat, moneyFormat := "dd.mm.yyyy;dd.mm.yyyy;;@", `#,##0.00 "₽";-#,##0.00 "₽"`
	b.dateStyle, err = b.NewStyle(&excelize.Style{CustomNumFmt: &dateFormat})
	b.check(err)
	b.amountStyle, err = b.NewStyle(&excelize.Style{CustomNumFmt: &moneyFormat})
	b.check(err)
}

func (b *excelBook) sheet(sheet string) {
	_, err := b.NewSheet(sheet)
	b.check(err)
}

func excelCell(column, row int) string {
	cell, _ := excelize.CoordinatesToCellName(column, row)
	return cell
}

func quoteExcelSheet(sheet string) string { return "'" + strings.ReplaceAll(sheet, "'", "''") + "'" }

func (b *excelBook) row(sheet string, x, y int, values ...any) {
	b.check(b.ctx.Err())
	for i, value := range values {
		if b.err != nil {
			return
		}
		cell := excelCell(x+i, y)
		switch value := value.(type) {
		case nil:
			continue
		case exportDate:
			date, err := time.Parse(chartDate, string(value))
			if err == nil && date.Year() >= 1900 {
				b.check(b.SetCellInt(sheet, cell, excelDateSerial(date)))
				b.check(b.SetCellStyle(sheet, cell, cell, b.dateStyle))
			} else if value != "" {
				b.longText(sheet, cell, string(value))
			}
		case exportMoney:
			if value > excelMoneyLimit || value < -excelMoneyLimit {
				b.longText(sheet, cell, exactExcelMoney(value))
			} else {
				b.check(b.SetCellFloat(sheet, cell, float64(value)/100, 2, 64))
				b.check(b.SetCellStyle(sheet, cell, cell, b.amountStyle))
			}
		case exportID:
			if value != 0 {
				b.longText(sheet, cell, strconv.FormatInt(int64(value), 10))
			}
		case string:
			b.longText(sheet, cell, value)
		case []string:
			b.longText(sheet, cell, strings.Join(value, "\n"))
		default:
			b.check(b.SetCellValue(sheet, cell, value))
		}
	}
}

func excelDateSerial(date time.Time) int64 {
	epoch := time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
	civil := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	days := (civil.Unix() - epoch.Unix()) / 86400
	if days >= 60 {
		days++ // Excel reserves serial 60 for the fictitious 29 February 1900.
	}
	return days
}

func exactExcelMoney(value exportMoney) string {
	amount := int64(value)
	sign := ""
	if amount < 0 {
		sign, amount = "-", -amount
	}
	return fmt.Sprintf("Точно: %s%d,%02d ₽", sign, amount/100, amount%100)
}

func (b *excelBook) longText(sheet, cell, value string) {
	// Preserve overflow on a separate sheet instead of silently losing text at Excel's cell limit.
	const chunkSize = 32_000
	units, start, part := 0, 0, 1
	for index, r := range value {
		size := utf16.RuneLen(r)
		if units+size <= chunkSize {
			units += size
			continue
		}
		if part == 1 {
			b.check(b.SetCellStr(sheet, cell, value[:index]+" [… продолжение на листе «Продолжения текста»]"))
		} else {
			b.textOverflow = append(b.textOverflow, []any{sheet, cell, part, value[start:index]})
		}
		start, units, part = index, size, part+1
	}
	if part == 1 {
		b.check(b.SetCellStr(sheet, cell, value))
	} else {
		b.textOverflow = append(b.textOverflow, []any{sheet, cell, part, value[start:]})
	}
}

func (b *excelBook) header(sheet string, column, row int, headers ...string) {
	for i, title := range headers {
		b.row(sheet, column+i, row, title)
	}
	b.headers = append(b.headers, struct{ sheet, from, to string }{sheet, excelCell(column, row), excelCell(column+len(headers)-1, row)})
	b.check(b.SetRowHeight(sheet, row, 31))
}

func (b *excelBook) table(table exportTable, name string) {
	if len(table.rows) >= excelize.TotalRows {
		b.check(&problem{http.StatusUnprocessableEntity, "Лист «" + table.sheet + "» превышает допустимое число строк Excel."})
		return
	}
	b.sheet(table.sheet)
	b.header(table.sheet, 1, 1, table.headers...)
	for i, label := range table.headers {
		col, _ := excelize.ColumnNumberToName(i + 1)
		width := 22.0
		switch label {
		case "Описание", "Комментарий", "Теги", "График", "Текстовые условия", "Текст", "Контрольная сумма файла":
			width = 42
		}
		b.check(b.SetColWidth(table.sheet, col, col, width))
	}
	for index, row := range table.rows {
		b.row(table.sheet, 1, index+2, row...)
	}
	if name != "" || len(table.rows) > 0 {
		rng := "A1:" + excelCell(len(table.headers), max(2, len(table.rows)+1))
		b.check(b.AddTable(table.sheet, &excelize.Table{Range: rng, Name: name, StyleName: "TableStyleMedium4"}))
	}
	b.check(b.SetPanes(table.sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}))
}

func (b *excelBook) formula(sheet, cell, formula string) {
	if b.err == nil {
		b.check(b.SetCellFormula(sheet, cell, formula))
	}
}

func (b *excelBook) sharedFormula(sheet, first, last, formula string) {
	if first == last {
		b.formula(sheet, first, formula)
		return
	}
	if b.err == nil {
		kind, ref := excelize.STCellFormulaTypeShared, first+":"+last
		b.check(b.SetCellFormula(sheet, first, formula, excelize.FormulaOpts{Type: &kind, Ref: &ref}))
	}
}

func (b *excelBook) spill(sheet, cell, formula string) {
	if b.err != nil {
		return
	}
	kind := excelize.STCellFormulaTypeArray
	b.check(b.SetCellFormula(sheet, cell, formula, excelize.FormulaOpts{Type: &kind, Ref: &cell}))
	id, err := b.GetSheetIndex(sheet)
	b.check(err)
	key := fmt.Sprintf("xl/worksheets/sheet%d.xml", id+1)
	b.arrays[key] = append(b.arrays[key], cell)
	col, _, err := excelize.SplitCellName(cell)
	b.check(err)
	style, err := b.GetColStyle(sheet, col)
	b.check(err)
	if style != 0 {
		b.format(sheet, cell, cell, style)
	}
}

func (b *excelBook) name(scope, name, reference string) {
	b.check(b.SetDefinedName(&excelize.DefinedName{Name: name, Scope: scope, RefersTo: reference}))
}

func (b *excelBook) format(sheet, from, to string, style int) {
	b.check(b.SetCellStyle(sheet, from, to, style))
}

func (b *excelBook) zoom(sheet string, scale float64) {
	b.check(b.SetSheetView(sheet, 0, &excelize.ViewOptions{ZoomScale: &scale}))
}

func (b *excelBook) columnStyle(sheet, column string, style int) {
	b.check(b.SetColStyle(sheet, column, style))
}
