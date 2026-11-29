package main

import "time"

type GoalPayment struct {
	TransactionID int64  `json:"transactionId"`
	Date          string `json:"date"`
	AmountMinor   int64  `json:"amountMinor"`
}
type GoalPoint struct {
	Date          string `json:"date"`
	BalanceMinor  int64  `json:"balanceMinor"`
	AmountMinor   int64  `json:"amountMinor"`
	TransactionID int64  `json:"transactionId,omitempty"`
}
type GoalView struct {
	Config               GoalConfig        `json:"config"`
	Start                string            `json:"start"`
	Today                string            `json:"today"`
	BalanceMinor         int64             `json:"balanceMinor"`
	OverdueMinor         int64             `json:"overdueMinor"`
	DeadlineBalanceMinor int64             `json:"deadlineBalanceMinor"`
	ForecastDate         string            `json:"forecastDate"`
	Achieved             bool              `json:"achieved"`
	HorizonExceeded      bool              `json:"horizonExceeded"`
	Actual               []GoalPoint       `json:"actual"`
	Forecast             []GoalPoint       `json:"forecast"`
	Baseline             []GoalPoint       `json:"baseline"`
	Installments         []GoalInstallment `json:"installments,omitempty"`
	Total                int               `json:"total"`
}

func calculateGoal(g goalData, id int64, now time.Time) (GoalView, error) {
	today := now.Format("2006-01-02")
	out := GoalView{Config: g.Config, Start: g.Start, Today: today, BalanceMinor: g.Balance, Achieved: g.Balance >= g.Config.TargetMinor, Actual: []GoalPoint{}, Forecast: []GoalPoint{}, Baseline: []GoalPoint{}, Installments: []GoalInstallment{}}
	start, _ := time.Parse("2006-01-02", g.Start)
	end := start.AddDate(100, 0, 0)
	target := g.Config.TargetMinor
	balance := g.Initial
	out.Actual = append(out.Actual, GoalPoint{Date: g.Start, BalanceMinor: balance})
	for _, op := range g.Operations {
		delta := op.AmountMinor
		if op.SourceAccountID == id {
			delta = -delta
		}
		var err error
		balance, err = checkedAdd(balance, delta)
		if err != nil {
			return out, err
		}
		out.Actual = append(out.Actual, GoalPoint{Date: op.Date, BalanceMinor: balance, AmountMinor: delta, TransactionID: op.ID})
	}
	out.Actual = append(out.Actual, GoalPoint{Date: today, BalanceMinor: g.Balance})
	baseline := g.Initial
	out.Baseline = append(out.Baseline, GoalPoint{Date: g.Start, BalanceMinor: baseline})
	version := 0
	rows := []GoalInstallment{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		date := d.Format("2006-01-02")
		for version+1 < len(g.Versions) && g.Versions[version+1].Date <= date {
			version++
		}
		amount := g.Versions[version].Schedule.amount(d)
		if o, ok := g.Overrides[date]; ok {
			amount = o.Amount
		}
		if amount == 0 {
			continue
		}
		rows = append(rows, GoalInstallment{Date: date, AmountMinor: amount, Payments: []GoalPayment{}})
		if baseline < target {
			delta := min(amount, target-baseline)
			baseline += delta
			out.Baseline = append(out.Baseline, GoalPoint{Date: date, BalanceMinor: baseline, AmountMinor: delta})
		}
	}
	// Restore assignments fixed when the user changed the template before
	// distributing new receipts. Inserting earlier dates cannot steal a prepayment.
	rowByDate := map[string]int{}
	for i, row := range rows {
		rowByDate[row.Date] = i
	}
	reserved := map[int64]int64{}
	for _, op := range g.Operations {
		if op.DestinationAccountID != id {
			continue
		}
		for _, allocation := range g.Allocations[op.ID] {
			index, ok := rowByDate[allocation.Date]
			if !ok {
				continue
			}
			row := &rows[index]
			paid := min(allocation.Amount, op.AmountMinor-reserved[op.ID], row.AmountMinor-row.PaidMinor)
			if paid <= 0 {
				continue
			}
			row.addPayment(op, paid)
			reserved[op.ID] += paid
		}
	}
	// Allocate each receipt separately, avoiding an overflowing lifetime sum.
	cursor := 0
	allocationBalance := g.Initial
	for _, op := range g.Operations {
		if op.SourceAccountID == id {
			allocationBalance -= op.AmountMinor
		} else {
			allocationBalance += op.AmountMinor
		}
		if op.DestinationAccountID != id {
			continue
		}
		remaining := op.AmountMinor - reserved[op.ID]
		for remaining > 0 && cursor < len(rows) {
			row := &rows[cursor]
			paid := min(remaining, row.AmountMinor-row.PaidMinor)
			if paid > 0 {
				row.addPayment(op, paid)
			}
			remaining -= paid
			if remaining == 0 && allocationBalance >= target && row.PaidMinor < row.AmountMinor {
				row.AmountMinor = row.PaidMinor
			}
			if row.PaidMinor == row.AmountMinor {
				cursor++
			}
		}
	}
	forecast := g.Balance
	out.Forecast = append(out.Forecast, GoalPoint{Date: today, BalanceMinor: forecast})
	out.DeadlineBalanceMinor = forecast
	if g.Config.Deadline < today {
		out.DeadlineBalanceMinor = g.Initial
		for _, p := range out.Actual {
			if p.Date <= g.Config.Deadline {
				out.DeadlineBalanceMinor = p.BalanceMinor
			}
		}
	}
	if out.Achieved {
		out.ForecastDate = today
	}
	actualIndex := 0
	historicalBalance := g.Initial
	for _, row := range rows {
		// A completed goal does not accrue new overdue obligations while its
		// actual historical balance remains above the target.
		for actualIndex < len(out.Actual) && out.Actual[actualIndex].Date < row.Date {
			historicalBalance = out.Actual[actualIndex].BalanceMinor
			actualIndex++
		}
		missing := row.AmountMinor - row.PaidMinor
		switch {
		case missing == 0:
			row.Status = "paid"
		case row.Date < today:
			row.Status = "overdue"
		case row.PaidMinor > 0:
			row.Status = "partial"
		default:
			row.Status = "pending"
		}
		if row.Date < today {
			if missing > 0 && historicalBalance >= target {
				continue
			}
			var err error
			out.OverdueMinor, err = checkedAdd(out.OverdueMinor, missing)
			if err != nil {
				return out, err
			}
			out.Installments = append(out.Installments, row)
			continue
		}
		if forecast >= target {
			if row.PaidMinor > 0 {
				out.Installments = append(out.Installments, row)
			}
			continue
		}
		delta := min(missing, target-forecast)
		// Trim only the outstanding portion of the final forecast deposit.
		row.AmountMinor = row.PaidMinor + delta
		forecast += delta
		if delta > 0 {
			out.Forecast = append(out.Forecast, GoalPoint{Date: row.Date, BalanceMinor: forecast, AmountMinor: delta})
		}
		out.Installments = append(out.Installments, row)
		if row.Date <= g.Config.Deadline && g.Config.Deadline >= today {
			out.DeadlineBalanceMinor = forecast
		}
		if forecast >= target {
			out.ForecastDate = row.Date
		}
	}
	out.HorizonExceeded = out.ForecastDate == ""
	out.Total = len(out.Installments)
	return out, nil
}

func (row *GoalInstallment) addPayment(op Operation, amount int64) {
	row.PaidMinor += amount
	for i := range row.Payments {
		if row.Payments[i].TransactionID == op.ID {
			row.Payments[i].AmountMinor += amount
			return
		}
	}
	row.Payments = append(row.Payments, GoalPayment{TransactionID: op.ID, Date: op.Date, AmountMinor: amount})
}
