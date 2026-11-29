package main

import (
	"context"
	"database/sql"
	"time"
)

const chartDate = "2006-01-02"
const firstChartDate = "1900-01-01"

type chartPeriod struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type expenseBucket struct {
	chartPeriod
	AmountMinor int64 `json:"amountMinor"`
}

type monthlyFlow struct {
	chartPeriod
	IncomeMinor  int64 `json:"incomeMinor"`
	ExpenseMinor int64 `json:"expenseMinor"`
}

type dailyExpense struct {
	Date        string `json:"date"`
	AmountMinor int64  `json:"amountMinor"`
}

type comparedCategory struct {
	CategoryID    int64  `json:"categoryId"`
	Name          string `json:"name"`
	Archived      bool   `json:"archived"`
	CurrentMinor  int64  `json:"currentMinor"`
	PreviousMinor int64  `json:"previousMinor"`
}

type chartComparison struct {
	Current    chartPeriod        `json:"current"`
	Previous   *chartPeriod       `json:"previous"`
	Categories []comparedCategory `json:"categories"`
}

type analyticsCharts struct {
	Granularity string          `json:"granularity"`
	Expenses    []expenseBucket `json:"expenses"`
	Monthly     []monthlyFlow   `json:"monthly"`
	Cumulative  []dailyExpense  `json:"cumulative"`
	Comparison  chartComparison `json:"comparison"`
}

func parseChartDate(value string) time.Time {
	date, _ := time.Parse(chartDate, value)
	return date
}

func startOfMonth(date time.Time) time.Time {
	return time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func period(from, to time.Time) chartPeriod {
	return chartPeriod{From: from.Format(chartDate), To: to.Format(chartDate)}
}

func (s *Store) analyticsCharts(ctx context.Context, filter HistoryFilter) (analyticsCharts, error) {
	out := analyticsCharts{Granularity: "day", Expenses: []expenseBucket{}, Monthly: []monthlyFlow{}, Cumulative: []dailyExpense{}}
	if filter.AccountID < 0 || (filter.From != "" && !validDate(filter.From)) || (filter.To != "" && !validDate(filter.To)) ||
		(filter.From != "" && filter.To != "" && filter.From > filter.To) {
		return out, invalid("Некорректные фильтры аналитики.")
	}
	today := parseChartDate(s.now().Format(chartDate))
	anchor := today
	if filter.To != "" {
		anchor = parseChartDate(filter.To)
	} else if filter.From != "" {
		anchor = parseChartDate(filter.From)
	}
	month := startOfMonth(anchor)
	end := month.AddDate(0, 1, -1)
	if month.Equal(startOfMonth(today)) {
		end = today
	}
	earliest := parseChartDate(firstChartDate)
	previous := month.AddDate(0, -1, 0)
	out.Comparison.Current = period(month, end)
	if !previous.Before(earliest) {
		previousEnd := month.AddDate(0, 0, -1)
		if month.Equal(startOfMonth(today)) {
			previousEnd = previous.AddDate(0, 0, min(today.Day(), previousEnd.Day())-1)
		}
		p := period(previous, previousEnd)
		out.Comparison.Previous = &p
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		if err := out.loadExpenseBuckets(ctx, tx, filter); err != nil {
			return err
		}
		if err := out.loadMonthlyFlows(ctx, tx, filter.AccountID, month, end, earliest); err != nil {
			return err
		}
		if err := out.loadCumulative(ctx, tx, month, end); err != nil {
			return err
		}
		return out.Comparison.loadCategories(ctx, tx, filter.AccountID)
	})
	return out, err
}

func (out *analyticsCharts) loadExpenseBuckets(ctx context.Context, tx *sql.Tx, filter HistoryFilter) error {
	filter.Kind = "expense"
	if filter.From == "" || filter.To == "" {
		clause, args := transactionConditions(filter)
		var first, last sql.NullString
		if err := tx.QueryRowContext(ctx, "SELECT MIN(date), MAX(date) FROM transactions WHERE "+clause, args...).Scan(&first, &last); err != nil {
			return err
		}
		if !first.Valid {
			return nil
		}
		if filter.From == "" {
			filter.From = first.String
		}
		if filter.To == "" {
			filter.To = last.String
		}
	}
	from, to := parseChartDate(filter.From), parseChartDate(filter.To)
	start := from
	days, months, years := 1, 0, 0
	group := "date"
	switch {
	case !to.Before(from.AddDate(3, 0, 0)):
		out.Granularity, group, days, years = "year", "substr(date,1,4)||'-01-01'", 0, 1
		start = time.Date(from.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	case !to.Before(from.AddDate(0, 0, 90)):
		out.Granularity, group, days, months = "month", "substr(date,1,7)||'-01'", 0, 1
		start = startOfMonth(from)
	case !to.Before(from.AddDate(0, 0, 31)):
		out.Granularity, group, days = "week", "date(date,'-6 days','weekday 1')", 7
		start = from.AddDate(0, 0, -(int(from.Weekday())+6)%7)
	}
	clause, args := transactionConditions(filter)
	sums, err := readFlowSums(ctx, tx, group, clause, args)
	if err != nil {
		return err
	}
	for day := start; !day.After(to); {
		next := day.AddDate(years, months, days)
		bucketFrom, bucketTo := day, next.AddDate(0, 0, -1)
		if bucketFrom.Before(from) {
			bucketFrom = from
		}
		if bucketTo.After(to) {
			bucketTo = to
		}
		out.Expenses = append(out.Expenses, expenseBucket{
			chartPeriod: period(bucketFrom, bucketTo),
			AmountMinor: sums[day.Format(chartDate)].ExpenseMinor,
		})
		day = next
	}
	return nil
}

func readFlowSums(ctx context.Context, tx *sql.Tx, group, clause string, args []any) (map[string]monthlyFlow, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+group+", "+
		"SUM(CASE WHEN kind='income' THEN amount_minor ELSE 0 END), "+
		"SUM(CASE WHEN kind='expense' THEN amount_minor ELSE 0 END) FROM transactions WHERE "+clause+
		" AND kind IN ('expense','income') GROUP BY 1", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sums := make(map[string]monthlyFlow)
	for rows.Next() {
		var key string
		var flow monthlyFlow
		if err := rows.Scan(&key, &flow.IncomeMinor, &flow.ExpenseMinor); err != nil {
			return nil, err
		}
		if _, err := checkedAdd(flow.IncomeMinor, 0); err != nil {
			return nil, err
		}
		if _, err := checkedAdd(flow.ExpenseMinor, 0); err != nil {
			return nil, err
		}
		sums[key] = flow
	}
	return sums, rows.Err()
}

func (out *analyticsCharts) loadMonthlyFlows(ctx context.Context, tx *sql.Tx, account int64, month, end, earliest time.Time) error {
	first := month.AddDate(0, -5, 0)
	if first.Before(earliest) {
		first = earliest
	}
	clause, args := transactionConditions(HistoryFilter{AccountID: account, From: first.Format(chartDate), To: end.Format(chartDate)})
	sums, err := readFlowSums(ctx, tx, "substr(date,1,7)||'-01'", clause, args)
	if err != nil {
		return err
	}
	for day := first; !day.After(month); day = day.AddDate(0, 1, 0) {
		last := day.AddDate(0, 1, -1)
		if day.Equal(month) {
			last = end
		}
		flow := sums[day.Format(chartDate)]
		flow.chartPeriod = period(day, last)
		out.Monthly = append(out.Monthly, flow)
	}
	return nil
}

func (out *analyticsCharts) loadCumulative(ctx context.Context, tx *sql.Tx, month, end time.Time) error {
	clause, args := transactionConditions(HistoryFilter{Kind: "expense", From: month.Format(chartDate), To: end.Format(chartDate)})
	sums, err := readFlowSums(ctx, tx, "date", clause, args)
	if err != nil {
		return err
	}
	var total int64
	for day := month; !day.After(end); day = day.AddDate(0, 0, 1) {
		date := day.Format(chartDate)
		total, err = checkedAdd(total, sums[date].ExpenseMinor)
		if err != nil {
			return err
		}
		out.Cumulative = append(out.Cumulative, dailyExpense{Date: date, AmountMinor: total})
	}
	return nil
}

func (comparison *chartComparison) loadCategories(ctx context.Context, tx *sql.Tx, account int64) error {
	comparison.Categories = []comparedCategory{}
	if comparison.Previous == nil {
		return nil
	}
	clause, args := transactionConditions(HistoryFilter{
		AccountID: account, Kind: "expense", From: comparison.Previous.From, To: comparison.Current.To,
	})
	args = append([]any{comparison.Current.From, comparison.Previous.To}, args...)
	rows, err := tx.QueryContext(ctx, `WITH totals AS (
		SELECT category_id,
			SUM(CASE WHEN date>=? THEN amount_minor ELSE 0 END) AS current_amount,
			SUM(CASE WHEN date<=? THEN amount_minor ELSE 0 END) AS previous_amount
		FROM transactions WHERE `+clause+` GROUP BY category_id
	)
	SELECT category_id, c.name, c.archived, current_amount, previous_amount
	FROM totals JOIN categories c ON c.id=category_id
	WHERE current_amount>0 OR previous_amount>0
	ORDER BY ABS(current_amount-previous_amount) DESC, category_id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var category comparedCategory
		if err := rows.Scan(&category.CategoryID, &category.Name, &category.Archived, &category.CurrentMinor, &category.PreviousMinor); err != nil {
			return err
		}
		if _, err := checkedAdd(category.CurrentMinor, 0); err != nil {
			return err
		}
		if _, err := checkedAdd(category.PreviousMinor, 0); err != nil {
			return err
		}
		comparison.Categories = append(comparison.Categories, category)
	}
	return rows.Err()
}
