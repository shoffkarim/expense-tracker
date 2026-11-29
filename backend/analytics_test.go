package main

import (
	"testing"
	"time"
)

func TestAnalytics(t *testing.T) {
	s := testStore(t)
	a := account(t, s, "A", 0)
	b := account(t, s, "B", 0)
	c := categoryID(t, s, "expense")
	income := categoryID(t, s, "income")
	operation(t, s, OperationInput{Kind: "expense", Date: "2026-10-01", AmountMinor: 100, SourceAccountID: a, CategoryID: c, Tags: []string{"еда", "дом"}})
	operation(t, s, OperationInput{Kind: "expense", Date: "2026-09-30", AmountMinor: 200, SourceAccountID: b, CategoryID: c})
	deleted := operation(t, s, OperationInput{Kind: "expense", Date: "2026-10-01", AmountMinor: 900, SourceAccountID: a, CategoryID: c})
	if err := s.deleteOperation(testContext, deleted); err != nil {
		t.Fatal(err)
	}
	operation(t, s, OperationInput{Kind: "transfer", Date: "2026-10-01", AmountMinor: 500, SourceAccountID: a, DestinationAccountID: b})
	operation(t, s, OperationInput{Kind: "income", Date: "2026-10-01", AmountMinor: 700, DestinationAccountID: a, CategoryID: income})
	for _, tc := range []struct {
		f    HistoryFilter
		kind string
		want int64
	}{
		{HistoryFilter{}, "expense", 300},
		{HistoryFilter{From: "2026-10-01", To: "2026-10-01"}, "expense", 100},
		{HistoryFilter{AccountID: a, CategoryID: c, Tag: "еда"}, "expense", 100},
		{HistoryFilter{AccountID: b}, "expense", 200},
		{HistoryFilter{Tag: "нет"}, "expense", 0},
		{HistoryFilter{}, "income", 700},
	} {
		got, err := s.analytics(testContext, tc.f, tc.kind)
		if err != nil || got.TotalMinor != tc.want {
			t.Fatalf("%+v: %+v %v", tc, got, err)
		}
	}
	if _, err := s.analytics(testContext, HistoryFilter{From: "2026-11-01", To: "2026-10-01"}, "expense"); err == nil {
		t.Fatal("invalid dates accepted")
	}
}

func TestAnalyticsCharts(t *testing.T) {
	s := testStore(t)
	s.now = func() time.Time { return time.Date(2024, 3, 31, 12, 0, 0, 0, time.Local) }
	a := account(t, s, "A", 0)
	b := account(t, s, "B", 0)
	food := categoryID(t, s, "expense")
	other, err := s.saveCategory(testContext, 0, CategoryInput{Kind: "expense", Name: "Other expense", Color: "#658c73", Icon: "other"})
	if err != nil {
		t.Fatal(err)
	}
	income := categoryID(t, s, "income")
	expense := func(date string, account, category, amount int64) int64 {
		return operation(t, s, OperationInput{Kind: "expense", Date: date, AmountMinor: amount, SourceAccountID: account, CategoryID: category})
	}
	expense("2024-02-29", a, food, 100)
	expense("2024-02-10", a, other, 300)
	expense("2024-03-03", a, food, 200) // Sunday
	expense("2024-03-04", a, food, 150) // Monday
	expense("2024-03-04", b, food, 300)
	deleted := expense("2024-03-04", a, food, 900)
	if err := s.deleteOperation(testContext, deleted); err != nil {
		t.Fatal(err)
	}
	operation(t, s, OperationInput{Kind: "income", Date: "2024-03-04", AmountMinor: 700, DestinationAccountID: a, CategoryID: income})
	operation(t, s, OperationInput{Kind: "transfer", Date: "2024-03-04", AmountMinor: 500, SourceAccountID: a, DestinationAccountID: b})
	if err := s.archive(testContext, "categories", other); err != nil {
		t.Fatal(err)
	}
	f := HistoryFilter{AccountID: a, From: "2024-02-28", To: "2024-03-31"}
	charts, err := s.analyticsCharts(testContext, f)
	if err != nil {
		t.Fatal(err)
	}
	if charts.Granularity != "week" || len(charts.Expenses) != 5 ||
		charts.Expenses[0] != (expenseBucket{chartPeriod{"2024-02-28", "2024-03-03"}, 300}) ||
		charts.Expenses[1] != (expenseBucket{chartPeriod{"2024-03-04", "2024-03-10"}, 150}) ||
		charts.Expenses[4].AmountMinor != 0 {
		t.Fatalf("weekly expenses: %+v", charts.Expenses)
	}
	if len(charts.Monthly) != 6 || charts.Monthly[0].From != "2023-10-01" ||
		charts.Monthly[5] != (monthlyFlow{chartPeriod{"2024-03-01", "2024-03-31"}, 700, 350}) {
		t.Fatalf("monthly flows: %+v", charts.Monthly)
	}
	if len(charts.Cumulative) != 31 || charts.Cumulative[1].AmountMinor != 0 ||
		charts.Cumulative[3].AmountMinor != 650 || charts.Cumulative[30].AmountMinor != 650 {
		t.Fatalf("cumulative: %+v", charts.Cumulative)
	}
	compared := charts.Comparison.Categories
	if charts.Comparison.Previous.To != "2024-02-29" || len(compared) != 2 ||
		compared[0].CategoryID != other || !compared[0].Archived || compared[0].PreviousMinor != 300 ||
		compared[1].CurrentMinor != 350 || compared[1].PreviousMinor != 100 {
		t.Fatalf("category comparison: %+v, %+v", charts.Comparison.Previous, compared)
	}
	history, err := s.history(testContext, HistoryFilter{AccountID: a, From: "2024-03-04", To: "2024-03-10", Kind: "expense", Page: 1})
	if err != nil || history.Total != 1 || history.Transactions[0].AmountMinor != 150 {
		t.Fatalf("history: %+v, %v", history, err)
	}

	s.now = func() time.Time { return time.Date(2024, 3, 4, 12, 0, 0, 0, time.Local) }
	charts, err = s.analyticsCharts(testContext, HistoryFilter{AccountID: a})
	if err != nil || charts.Comparison.Current.To != "2024-03-04" || charts.Comparison.Previous.To != "2024-02-04" ||
		charts.Expenses[0].From != "2024-02-10" || charts.Expenses[len(charts.Expenses)-1].To != "2024-03-04" {
		t.Fatalf("all time and partial month: %+v, %v", charts, err)
	}
}

func TestAnalyticsChartGranularity(t *testing.T) {
	s := testStore(t)
	a := account(t, s, "A", 0)
	c := categoryID(t, s, "expense")
	operation(t, s, OperationInput{Kind: "expense", Date: "2024-01-15", AmountMinor: 100, SourceAccountID: a, CategoryID: c})
	for _, tc := range []struct {
		from, to, granularity string
		count                 int
		first, last           expenseBucket
	}{
		{"2024-01-15", "2024-02-14", "day", 31, expenseBucket{chartPeriod{"2024-01-15", "2024-01-15"}, 100}, expenseBucket{chartPeriod{"2024-02-14", "2024-02-14"}, 0}},
		{"2024-01-14", "2024-02-14", "week", 6, expenseBucket{chartPeriod{"2024-01-14", "2024-01-14"}, 0}, expenseBucket{chartPeriod{"2024-02-12", "2024-02-14"}, 0}},
		{"2023-12-20", "2024-03-20", "month", 4, expenseBucket{chartPeriod{"2023-12-20", "2023-12-31"}, 0}, expenseBucket{chartPeriod{"2024-03-01", "2024-03-20"}, 0}},
		{"2021-10-10", "2025-02-02", "year", 5, expenseBucket{chartPeriod{"2021-10-10", "2021-12-31"}, 0}, expenseBucket{chartPeriod{"2025-01-01", "2025-02-02"}, 0}},
	} {
		charts, err := s.analyticsCharts(testContext, HistoryFilter{From: tc.from, To: tc.to})
		if err != nil || charts.Granularity != tc.granularity || len(charts.Expenses) != tc.count ||
			charts.Expenses[0] != tc.first || charts.Expenses[tc.count-1] != tc.last {
			t.Fatalf("%s to %s: %+v (%s), %v", tc.from, tc.to, charts.Expenses, charts.Granularity, err)
		}
		var total int64
		for _, bucket := range charts.Expenses {
			total += bucket.AmountMinor
		}
		if total != 100 {
			t.Fatalf("total for %s: %d", tc.granularity, total)
		}
	}
	charts, err := s.analyticsCharts(testContext, HistoryFilter{From: "1900-01-01", To: "1900-01-01"})
	if err != nil || len(charts.Monthly) != 1 || charts.Comparison.Previous != nil {
		t.Fatalf("earliest month: %+v, %v", charts, err)
	}
	if _, err := s.analyticsCharts(testContext, HistoryFilter{From: "2024-02-30"}); err == nil {
		t.Fatal("invalid date accepted")
	}
}
