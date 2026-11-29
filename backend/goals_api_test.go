package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGoalAPI(t *testing.T) {
	s := testStore(t)
	id := createTestGoal(t, s, 1000, 0, GoalSchedule{Mode: "daily", AmountMinor: 100})
	if id != 1 {
		t.Fatal(id)
	}
	mux := http.NewServeMux()
	registerDataAPI(mux, s)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	for _, path := range []string{"/api/goals/1", "/api/goals/1/installments?page=1"} {
		w := request("GET", path, "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := request("GET", "/api/goals/1/installments?page=0", ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	if w := request("PUT", "/api/goals/1/installments/2026-10-21", `{"amountMinor":75}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := request("PUT", "/api/goals/1/installments/2026-10-20", `{"amountMinor":75}`); w.Code != 400 {
		t.Fatal(w.Code)
	}
	w := request("POST", "/api/goals/preview", `{"targetMinor":1000,"deadline":"2026-10-25","initialMinor":0,"schedule":{"mode":"daily","amountMinor":100,"weekday":0}}`)
	var preview GoalView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.ForecastDate != "2026-10-29" {
		t.Fatal(w.Code, w.Body.String())
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM accounts").Scan(&count); err != nil || count != 1 {
		t.Fatal("preview wrote data", err, count)
	}
	source := account(t, s, "Карта", 1000)
	payment := operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 100, SourceAccountID: source, DestinationAccountID: id})
	if payment != 1 {
		t.Fatal(payment)
	}
	if w = request("GET", "/api/transactions/1", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if err := s.deleteOperation(testContext, payment); err != nil {
		t.Fatal(err)
	}
	if w = request("GET", "/api/transactions/1", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
}
