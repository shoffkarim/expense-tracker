package main

import (
	"testing"
	"time"
)

func TestGoalMonthlySkipsMissingDays(t *testing.T) {
	s := GoalSchedule{Mode: "monthly", Days: map[int]int64{29: 100, 30: 200, 31: 300}}
	for _, tc := range []struct {
		date string
		want int64
	}{{"2025-02-28", 0}, {"2024-02-29", 100}, {"2025-04-30", 200}, {"2025-05-31", 300}} {
		d, _ := time.Parse("2006-01-02", tc.date)
		if got := s.amount(d); got != tc.want {
			t.Fatalf("%s: got %d want %d", tc.date, got, tc.want)
		}
	}
}
func TestGoalScheduleValidation(t *testing.T) {
	for _, s := range []GoalSchedule{{Mode: "monthly"}, {Mode: "monthly", Days: map[int]int64{32: 100}}, {Mode: "daily", AmountMinor: 0}, {Mode: "weekly", AmountMinor: 100, Weekday: 7}} {
		if s.validate() == nil {
			t.Fatalf("accepted invalid schedule: %+v", s)
		}
	}
}

func createTestGoal(t *testing.T, s *Store, target, initial int64, schedule GoalSchedule) int64 {
	t.Helper()
	id, err := s.saveAccount(testContext, 0, AccountInput{Type: "goal", Name: "Отпуск", Color: "#658c73", Icon: "wallet", BalanceMinor: initial, Goal: &GoalConfig{TargetMinor: target, Deadline: "2026-11-20", Schedule: schedule}})
	if err != nil {
		t.Fatal(err)
	}
	return id
}
func goalView(t *testing.T, s *Store, id int64) GoalView {
	t.Helper()
	v, err := s.goal(testContext, id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func TestGoalLifecycle(t *testing.T) {
	s := testStore(t)
	source := account(t, s, "Карта", 10000)
	id := createTestGoal(t, s, 350, 50, GoalSchedule{Mode: "daily", AmountMinor: 100})
	v := goalView(t, s, id)
	if v.ForecastDate != "2026-10-22" || v.BalanceMinor != 50 {
		t.Fatalf("initial: %+v", v)
	}
	s.now = func() time.Time { return time.Date(2026, 10, 21, 12, 0, 0, 0, time.Local) }
	v = goalView(t, s, id)
	if v.OverdueMinor != 100 || v.ForecastDate != "2026-10-23" {
		t.Fatalf("missed: overdue %d forecast %s", v.OverdueMinor, v.ForecastDate)
	}
	payment := operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-21", AmountMinor: 150, SourceAccountID: source, DestinationAccountID: id})
	v = goalView(t, s, id)
	if v.OverdueMinor != 0 || v.Installments[0].Status != "paid" || v.Installments[1].PaidMinor != 50 || v.ForecastDate != "2026-10-22" {
		t.Fatalf("partial: %+v", v.Installments)
	}
	balance(t, s, source, 9850)
	balance(t, s, id, 200)
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-21", AmountMinor: 100, SourceAccountID: id, DestinationAccountID: source})
	v = goalView(t, s, id)
	if v.Installments[0].Status != "paid" || v.ForecastDate != "2026-10-23" {
		t.Fatal("withdrawal changed fulfilment or failed to delay forecast")
	}
	if err := s.deleteOperation(testContext, payment); err != nil {
		t.Fatal(err)
	}
	v = goalView(t, s, id)
	if v.Installments[0].Status != "overdue" || v.OverdueMinor != 100 {
		t.Fatal("deletion did not restore overdue")
	}
}
func TestGoalCompletedFinalDepositStaysPaidAfterWithdrawal(t *testing.T) {
	s := testStore(t)
	source := account(t, s, "Карта", 10000)
	id := createTestGoal(t, s, 150, 0, GoalSchedule{Mode: "daily", AmountMinor: 100})
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 150, SourceAccountID: source, DestinationAccountID: id})
	v := goalView(t, s, id)
	if !v.Achieved || len(v.Installments) != 2 || v.Installments[1].Status != "paid" {
		t.Fatalf("completion: %+v", v.Installments)
	}
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 100, SourceAccountID: id, DestinationAccountID: source})
	v = goalView(t, s, id)
	if v.Achieved || v.Installments[1].Status != "paid" || v.ForecastDate != "2026-10-22" {
		t.Fatalf("withdrawal: %+v", v)
	}
}
func TestGoalScheduleEditFreezesPaidFuture(t *testing.T) {
	s := testStore(t)
	source := account(t, s, "Карта", 10000)
	id := createTestGoal(t, s, 1000, 0, GoalSchedule{Mode: "daily", AmountMinor: 100})
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 250, SourceAccountID: source, DestinationAccountID: id})
	if err := s.overrideGoal(testContext, id, "2026-10-23", 50); err != nil {
		t.Fatal(err)
	}
	in := AccountInput{Type: "goal", Name: "Отпуск", Color: "#658c73", Icon: "wallet", BalanceMinor: 250, Goal: &GoalConfig{TargetMinor: 1000, Deadline: "2026-11-20", Schedule: GoalSchedule{Mode: "weekly", Weekday: 0, AmountMinor: 200}}}
	if _, err := s.saveAccount(testContext, id, in); err != nil {
		t.Fatal(err)
	}
	v := goalView(t, s, id)
	if v.Installments[0].Date != "2026-10-20" || v.Installments[1].Date != "2026-10-21" || v.Installments[2].PaidMinor != 50 || v.Installments[3].Date != "2026-10-25" {
		t.Fatalf("schedule edit: %+v", v.Installments[:4])
	}
	if err := s.overrideGoal(testContext, id, "2026-10-21", 1000); err == nil {
		t.Fatal("modified prepaid installment")
	}
}
func TestGoalValidationAndDashboard(t *testing.T) {
	s := testStore(t)
	id := createTestGoal(t, s, 1000, 100, GoalSchedule{Mode: "monthly", Days: map[int]int64{31: 100}})
	source := account(t, s, "Карта", 10000)
	for _, date := range []string{"2026-10-19", "2026-10-21"} {
		if _, err := s.saveOperation(testContext, 0, OperationInput{Kind: "transfer", Date: date, AmountMinor: 100, SourceAccountID: source, DestinationAccountID: id}); err == nil {
			t.Fatalf("accepted date %s", date)
		}
	}
	view, err := s.screen(testContext, false)
	if err != nil {
		t.Fatal(err)
	}
	if view.Accounts[0].Type != "goal" || view.Accounts[0].Goal.TargetMinor != 1000 {
		t.Fatal("missing goal on dashboard")
	}
	if err = s.archive(testContext, "accounts", id); err != nil {
		t.Fatal(err)
	}
	if err = s.overrideGoal(testContext, id, "2026-10-31", 200); err == nil {
		t.Fatal("edited archived goal")
	}
}
func TestGoalHorizonAndSafeMoney(t *testing.T) {
	s := testStore(t)
	id := createTestGoal(t, s, maxMoney, 0, GoalSchedule{Mode: "weekly", Weekday: 1, AmountMinor: 1})
	v := goalView(t, s, id)
	if !v.HorizonExceeded || v.ForecastDate != "" {
		t.Fatal("expected bounded forecast")
	}
}

func TestGoalsMigrationPreservesExistingLedger(t *testing.T) {
	s := testStore(t)
	a := account(t, s, "Карта", 1000)
	b := account(t, s, "Кошелёк", 0)
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 100, SourceAccountID: a, DestinationAccountID: b})
	if _, err := s.db.Exec("DROP TABLE loans; DROP TABLE goal_payment_allocations; DROP TABLE goal_overrides; DROP TABLE goal_schedules; DROP TABLE goals; ALTER TABLE accounts DROP COLUMN type; PRAGMA user_version=6"); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(); err != nil {
		t.Fatal(err)
	}
	balance(t, s, a, 900)
	balance(t, s, b, 100)
	view, err := s.screen(testContext, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range view.Accounts {
		if a.Type != "regular" || a.Goal != nil {
			t.Fatal("existing account converted")
		}
	}
	if err = s.migrate(); err != nil {
		t.Fatal(err)
	}
}

func TestGoalEditedPaymentReallocates(t *testing.T) {
	s := testStore(t)
	source := account(t, s, "Карта", 1000)
	id := createTestGoal(t, s, 1000, 0, GoalSchedule{Mode: "daily", AmountMinor: 100})
	in := OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 250, SourceAccountID: source, DestinationAccountID: id}
	payment := operation(t, s, in)
	in.AmountMinor = 50
	if _, err := s.saveOperation(testContext, payment, in); err != nil {
		t.Fatal(err)
	}
	v := goalView(t, s, id)
	if v.Installments[0].PaidMinor != 50 || v.Installments[1].PaidMinor != 0 || v.BalanceMinor != 50 {
		t.Fatal("edit retained old payment allocations")
	}
}

func TestGoalNewEarlierDatesDoNotStealPrepayment(t *testing.T) {
	s := testStore(t)
	source := account(t, s, "Карта", 10000)
	id := createTestGoal(t, s, 1000, 0, GoalSchedule{Mode: "monthly", Days: map[int]int64{20: 100, 30: 100}})
	receipt := OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 150, SourceAccountID: source, DestinationAccountID: id}
	payment := operation(t, s, receipt)
	in := AccountInput{Type: "goal", Name: "Отпуск", Color: "#658c73", Icon: "wallet", BalanceMinor: 150, Goal: &GoalConfig{TargetMinor: 1000, Deadline: "2026-11-20", Schedule: GoalSchedule{Mode: "daily", AmountMinor: 100}}}
	if _, err := s.saveAccount(testContext, id, in); err != nil {
		t.Fatal(err)
	}
	view := goalView(t, s, id)
	paidOn := func(v GoalView, date string) int64 {
		t.Helper()
		for _, row := range v.Installments {
			if row.Date == date {
				return row.PaidMinor
			}
		}
		return 0
	}
	if paidOn(view, "2026-10-30") != 50 || paidOn(view, "2026-10-21") != 0 {
		t.Fatal("prepayment moved to new dates")
	}
	// A new receipt fills the earliest available installment, retaining the fixed one.
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-20", AmountMinor: 100, SourceAccountID: source, DestinationAccountID: id})
	view = goalView(t, s, id)
	if paidOn(view, "2026-10-21") != 100 || paidOn(view, "2026-10-30") != 50 {
		t.Fatal("new receipt allocated incorrectly")
	}
	receipt.AmountMinor = 50
	if _, err := s.saveOperation(testContext, payment, receipt); err != nil {
		t.Fatal(err)
	}
	view = goalView(t, s, id)
	if paidOn(view, "2026-10-30") != 0 {
		t.Fatal("edited receipt retained stale allocation")
	}
}
