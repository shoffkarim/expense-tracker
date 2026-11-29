package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func loanTerms() LoanTerms {
	return LoanTerms{InitialMinor: 100_000, StartDate: "2026-10-01", FirstPaymentDate: "2026-10-31", MonthlyMinor: 30_000, Deadline: "2026-12-01"}
}

func TestLoanForecastCalendarAndDeadline(t *testing.T) {
	terms := loanTerms()
	view, err := calculateLoan(terms, "2026-10-20", nil)
	if err != nil {
		t.Fatal(err)
	}
	wantDates := []string{"2026-10-31", "2026-11-30", "2026-12-31", "2027-01-31"}
	if view.DeadlineDebtMinor != 40_000 || view.ForecastDate != wantDates[3] || len(view.Installments) != len(wantDates) {
		t.Fatalf("unexpected forecast: %+v", view)
	}
	for index, date := range wantDates {
		row := view.Installments[index]
		if row.Date != date || row.Status != "pending" || row.AmountMinor != row.PrincipalMinor || row.InterestMinor != 0 {
			t.Fatalf("installment %d: %+v", index, row)
		}
	}
	if view.Installments[3].AmountMinor != 10_000 || view.Forecast[4].BalanceMinor != 0 {
		t.Fatal("expected a reduced final payment")
	}
}

func TestLoanDailyInterestAndRepayments(t *testing.T) {
	terms := LoanTerms{InitialMinor: 36_500, StartDate: "2026-01-01", FirstPaymentDate: "2026-01-11",
		MonthlyMinor: 10_000, AnnualRateBps: 1_000, Deadline: "2026-02-11"}
	payments := []loanPayment{{"2026-01-06", 4_050}, {"2026-01-11", 40}}
	view, err := calculateLoan(terms, "2026-01-12", payments)
	if err != nil {
		t.Fatal(err)
	}
	// The first five days cost 50. The next six cost 53 after rounding the combined accrual.
	if view.PrincipalMinor != 32_500 || view.InterestMinor != 13 || view.PayoffMinor != 32_513 {
		t.Fatalf("unexpected balance: %+v", view)
	}
	if row := view.Installments[0]; row.Status != "overdue" || row.PaidMinor != 4_090 || row.AmountMinor != 10_000 ||
		row.PrincipalMinor+row.InterestMinor != row.AmountMinor {
		t.Fatalf("unexpected overdue installment: %+v", row)
	}
	today, err := calculateLoan(terms, "2026-01-11", payments)
	if err != nil || today.Installments[0].Status != "partial" {
		t.Fatalf("payment due today: %+v %v", today.Installments[0], err)
	}
	payments = append(payments, loanPayment{"2026-01-12", 33_000})
	closed, err := calculateLoan(terms, "2026-01-12", payments)
	if err != nil || !closed.PaidOff || closed.ForecastDate != "2026-01-12" || closed.DeadlineDebtMinor != 0 ||
		len(closed.Installments) != 1 || len(closed.Overpayments) != 1 || closed.Overpayments[0].AmountMinor != 487 {
		t.Fatalf("unexpected payoff: %+v %v", closed, err)
	}
}

func TestLoanInterestRoundingCarriesAcrossDays(t *testing.T) {
	terms := LoanTerms{InitialMinor: 365, StartDate: "2026-01-01", AnnualRateBps: 1000}
	split := startingLoan(terms)
	split.accrue(loanDate("2026-01-05"), terms.AnnualRateBps)
	if split.interest.Sign() != 0 {
		t.Fatal("four days cost less than half a kopeck")
	}
	split.accrue(loanDate("2026-01-06"), terms.AnnualRateBps)
	whole := simulateLoan(terms, nil, "2026-01-06", nil)
	if split.interest.Int64() != 1 || split.interest.Cmp(&whole.interest) != 0 {
		t.Fatal("a half kopeck should round up equally with or without intermediate dates")
	}
}

func TestLoanPaymentBelowDailyInterest(t *testing.T) {
	terms := loanTerms()
	terms.MonthlyMinor, terms.AnnualRateBps = 100, 2400
	view, err := calculateLoan(terms, "2026-11-01", nil)
	if err != nil || view.ForecastDate != "" || view.DeadlineDebtMinor <= terms.InitialMinor {
		t.Fatalf("unexpected forecast: %+v %v", view.Terms, err)
	}
	for _, point := range view.Forecast {
		if point.BalanceMinor != terms.InitialMinor {
			t.Fatal("unpaid interest must not increase principal")
		}
	}
}

func TestLoanAPIAndLedger(t *testing.T) {
	s := testStore(t)
	a := account(t, s, "Карта", 100_000)
	regular := categoryID(t, s, "expense")
	if _, err := s.db.Exec("DROP TABLE loans; PRAGMA user_version=8"); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 9 {
		t.Fatal(version, err)
	}
	balance(t, s, a, 100_000)
	mux := http.NewServeMux()
	registerDataAPI(mux, s)
	request := func(method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(string(data))))
		if w.Code != status {
			t.Fatalf("%s %s: %d, %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	terms := loanTerms()
	request(http.MethodPost, "/api/loans/preview", terms, 200)
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM loans").Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	var created struct{ CategoryID int64 }
	input := LoanInput{LoanTerms: terms, Name: "Кредит", Color: "#915740", Icon: "bank"}
	if err := json.Unmarshal(request(http.MethodPost, "/api/loans", input, 200).Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	id := created.CategoryID
	if id <= 0 || id == regular {
		t.Fatal(id)
	}
	assertLoan := func(principal, expenses int64) {
		t.Helper()
		view, err := s.loan(testContext, id)
		if err != nil || view.PrincipalMinor != principal {
			t.Fatalf("loan principal %d, want %d: %v", view.PrincipalMinor, principal, err)
		}
		screen, err := s.screen(testContext, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, category := range screen.Categories {
			if category.ID == id {
				if category.LoanPrincipalMinor == nil || *category.LoanPrincipalMinor != principal || category.AmountMinor != expenses {
					t.Fatalf("incorrect category: %+v", category)
				}
				return
			}
		}
		t.Fatal("loan category missing")
	}
	assertLoan(100_000, 0)
	payment := OperationInput{Kind: "expense", Date: "2026-10-21", SourceAccountID: a, CategoryID: id, AmountMinor: 8_000}
	request(http.MethodPost, "/api/transactions", payment, 400)
	payment.Date = "2026-10-10"
	transaction := operation(t, s, payment)
	assertLoan(92_000, 8_000)
	tooEarly := importInput(a, id, "early-loan")
	tooEarly.Rows[0].Date = "2026-09-30"
	request(http.MethodPost, "/api/imports", tooEarly, 400)
	assertLoan(92_000, 8_000)
	imported := importInput(a, id, "loan")
	request(http.MethodPost, "/api/imports", imported, 200)
	request(http.MethodPost, "/api/imports", imported, 200)
	assertLoan(90_500, 9_500)
	balance(t, s, a, 90_500)
	payment.AmountMinor = 5_000
	if _, err := s.saveOperation(testContext, transaction, payment); err != nil {
		t.Fatal(err)
	}
	assertLoan(93_500, 6_500)
	payment.CategoryID = regular
	if _, err := s.saveOperation(testContext, transaction, payment); err != nil {
		t.Fatal(err)
	}
	assertLoan(98_500, 1_500)
	var importedID int64
	if err := s.db.QueryRow("SELECT id FROM transactions WHERE category_id=? AND import_id IS NOT NULL", id).Scan(&importedID); err != nil {
		t.Fatal(err)
	}
	request(http.MethodDelete, "/api/transactions/"+strconv.FormatInt(importedID, 10), nil, 200)
	assertLoan(100_000, 0)
	balance(t, s, a, 95_000)
	if err := s.archive(testContext, "categories", id); err != nil {
		t.Fatal(err)
	}
	assertLoan(100_000, 0)
}
