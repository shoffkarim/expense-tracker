package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func exportFixture(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	cash := account(t, s, "Кошелёк *", 300_000)
	expense := categoryID(t, s, "expense")
	income := categoryID(t, s, "income")
	goal := createTestGoal(t, s, 10_000, 1000, GoalSchedule{Mode: "daily", AmountMinor: 500})
	terms := loanTerms()
	terms.AnnualRateBps = 12_500
	loan, err := s.createLoan(testContext, LoanInput{LoanTerms: terms, Name: "Заём для проверки", Color: "#658c73", Icon: "wallet"})
	if err != nil {
		t.Fatal(err)
	}
	operation(t, s, OperationInput{Kind: "expense", Date: "2026-10-01", AmountMinor: 1055, SourceAccountID: cash, CategoryID: expense, Description: "=1+1", Tags: []string{"Тег", "Другой"}})
	operation(t, s, OperationInput{Kind: "income", Date: "2026-10-02", AmountMinor: 2350, DestinationAccountID: cash, CategoryID: income})
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 1500, SourceAccountID: cash, DestinationAccountID: goal})
	operation(t, s, OperationInput{Kind: "expense", Date: "2026-10-12", AmountMinor: 1200, SourceAccountID: cash, CategoryID: loan})
	operation(t, s, OperationInput{Kind: "expense", Date: "2026-10-12", AmountMinor: 2345, SourceAccountID: cash, CategoryID: loan})
	deleted := operation(t, s, OperationInput{Kind: "expense", Date: "2026-10-11", AmountMinor: 99, SourceAccountID: cash, CategoryID: expense})
	if err = s.deleteOperation(testContext, deleted); err != nil {
		t.Fatal(err)
	}
	bank := account(t, s, "Банк", 5000)
	if _, err = s.saveAccount(testContext, bank, AccountInput{Name: "Банк", Color: "#658c73", Icon: "wallet", BalanceMinor: 8000}); err != nil {
		t.Fatal(err)
	}
	_, err = s.saveImport(testContext, ImportInput{AccountID: bank, FileHash: strings.Repeat("e", 64), RequestKey: "test-request-key-excel-export", Rows: []ImportRow{
		{Transaction: Transaction{SourcePage: 2, RowNumber: 1, Date: "2026-10-09", Description: "Импорт", AmountMinor: -800}, Decision: "save",
			Parts: []ImportPart{{AmountMinor: -300, CategoryID: expense}, {AmountMinor: -500, CategoryID: expense}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE settings SET monthly_limit_minor=40000"); err != nil {
		t.Fatal(err)
	}
	if err = s.archive(testContext, "accounts", bank); err != nil {
		t.Fatal(err)
	}
	return s
}

func requestExcel(t *testing.T, s *Store) []byte {
	t.Helper()
	mux := http.NewServeMux()
	registerDataAPI(mux, s)
	handler := localOnly(mux)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "http://127.0.0.1:8080/api/export.xlsx", nil))
	if response.Code != 200 {
		t.Fatalf("export status %d: %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Type") != excelMime || response.Header().Get("Content-Disposition") != `attachment; filename="vypiska-2026-10-20.xlsx"` || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("download headers: %v", response.Header())
	}
	return response.Body.Bytes()
}

func TestExcelExportSnapshotAndWorkbook(t *testing.T) {
	s := exportFixture(t)
	data := requestExcel(t, s)
	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	get := func(sheet, cell string) string {
		t.Helper()
		value, err := file.GetCellValue(sheet, cell, excelize.Options{RawCellValue: true})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	rows, err := file.GetRows("Операции", excelize.Options{RawCellValue: true})
	if err != nil || len(rows) < 9 {
		t.Fatalf("operation rows = %d, error %v", len(rows), err)
	}
	foundText, foundDeleted := false, false
	for rowNumber, row := range rows[1:9] {
		if len(row) > 10 && row[10] == "Удалена" {
			foundDeleted = true
		}
		if len(row) > 7 && row[7] == "=1+1" {
			foundText = true
			f, err := file.GetCellFormula("Операции", fmt.Sprintf("H%d", rowNumber+2))
			if err != nil || f != "" {
				t.Fatalf("description was written as a formula: %q, %v", f, err)
			}
		}
	}
	if !foundText || !foundDeleted {
		t.Fatal("expected text and deleted transaction")
	}
	if got := get("Счета", "D4"); got != "Да" {
		t.Fatalf("archive marker: %q", got)
	}
	if get("Строки импорта", "D2") != "1" || get("Строки импорта", "D3") != "2" || get("Строки импорта", "A2") != get("Строки импорта", "A3") {
		t.Fatal("split import provenance missing")
	}
	if value, _ := strconv.ParseFloat(get("Настройки", "A2"), 64); value != 400 {
		t.Fatal("monthly limit missing")
	}
	if value, _ := strconv.ParseFloat(get("Цели", "G2"), 64); value != 25 {
		t.Fatal("goal snapshot balance missing")
	}
	loan, err := s.loan(testContext, 10)
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := strconv.ParseFloat(get("Займы", "I2"), 64); value != float64(loan.PrincipalMinor)/100 {
		t.Fatal("loan snapshot balance differs from domain calculation")
	}
	tables, err := file.GetTables("Операции")
	if err != nil || len(tables) != 1 || tables[0].Name != "Operations" || tables[0].Range != "A1:N9" {
		t.Fatalf("operations table: %v %v", tables, err)
	}
	if f, err := file.GetCellFormula("Заём 10", "AQ8"); err != nil || !strings.Contains(f, "QUOTIENT") {
		t.Fatalf("loan fact calculation missing: %q %v", f, err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	meta, anchor := false, false
	chartCount := 0
	chartPath := regexp.MustCompile(`^xl/charts/chart[0-9]+\.xml$`)
	for _, f := range archive.File {
		if chartPath.MatchString(f.Name) {
			chartCount++
		}
		if f.Name == "xl/metadata.xml" {
			meta = true
		}
		if f.Name == "xl/worksheets/sheet3.xml" {
			body, err := readExcelPart(f)
			if err != nil {
				t.Fatal(err)
			}
			anchor = strings.Contains(body, `<c r="A2" cm="1"`)
		}
	}
	if chartCount != 8 {
		t.Fatalf("charts = %d", chartCount)
	}
	if !meta || !anchor {
		t.Fatal("missing spreadsheet spill metadata or anchor")
	}
}

func TestExcelExportEmptyAndPrecision(t *testing.T) {
	s := testStore(t)
	data := requestExcel(t, s)
	read := func(data []byte) *excelize.File {
		t.Helper()
		file, err := excelize.OpenReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { file.Close() })
		return file
	}
	file := read(data)
	tables, err := file.GetTables("Операции")
	if err != nil || len(tables) != 1 || tables[0].Range != "A1:N2" {
		t.Fatalf("empty operations table missing: %v %v", tables, err)
	}
	account(t, s, "Большой остаток", maxMoney)
	large := read(requestExcel(t, s))
	value, err := large.GetCellValue("Счета", "E2")
	if err != nil || value != "Точно: 90071992547409,91 ₽" {
		t.Fatalf("exact money: %q %v", value, err)
	}
	for _, test := range []struct {
		date   time.Time
		serial int64
	}{
		{time.Date(1900, 2, 28, 0, 0, 0, 0, time.UTC), 59},
		{time.Date(1900, 3, 1, 0, 0, 0, 0, time.UTC), 61},
	} {
		if got := excelDateSerial(test.date); got != test.serial {
			t.Fatalf("serial for %v = %d", test.date, got)
		}
	}
}
