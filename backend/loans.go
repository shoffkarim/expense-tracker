package main

import (
	"math/big"
	"time"
)

const (
	loanDateLayout          = "2006-01-02"
	loanInterestDenominator = 365 * 10_000 // Annual rate is in hundredths of a percent.
	loanHorizonYears        = 100
)

type LoanTerms struct {
	InitialMinor     int64  `json:"initialMinor"`
	StartDate        string `json:"startDate"`
	FirstPaymentDate string `json:"firstPaymentDate"`
	MonthlyMinor     int64  `json:"monthlyMinor"`
	AnnualRateBps    int64  `json:"annualRateBps"`
	Deadline         string `json:"deadline"`
}

func loanDate(value string) time.Time {
	date, _ := time.Parse(loanDateLayout, value)
	return date
}

func (c LoanTerms) validate(today string) error {
	if c.InitialMinor <= 0 || c.InitialMinor > maxMoney || c.MonthlyMinor <= 0 || c.MonthlyMinor > maxMoney {
		return invalid("Укажите положительный остаток и ежемесячный платёж в допустимом диапазоне.")
	}
	if c.AnnualRateBps < 0 || c.AnnualRateBps > 100*10_000 {
		return invalid("Укажите годовую ставку от 0 до 10 000% с точностью до сотых.")
	}
	if !validDate(c.StartDate) || !validDate(c.FirstPaymentDate) || !validDate(c.Deadline) ||
		c.StartDate > today || c.FirstPaymentDate <= c.StartDate || c.Deadline < c.FirstPaymentDate ||
		loanDate(c.Deadline).After(loanDate(c.StartDate).AddDate(loanHorizonYears, 0, 0)) {
		return invalid("Дата остатка должна быть не позже сегодня, первый платёж — после неё, а желаемое погашение — не раньше первого платежа и в пределах 100 лет.")
	}
	return nil
}

type LoanPoint struct {
	Date         string `json:"date"`
	BalanceMinor int64  `json:"balanceMinor"`
	AmountMinor  int64  `json:"amountMinor"`
}

type LoanInstallment struct {
	Date           string `json:"date"`
	AmountMinor    int64  `json:"amountMinor"`
	PaidMinor      int64  `json:"paidMinor"`
	PrincipalMinor int64  `json:"principalMinor"`
	InterestMinor  int64  `json:"interestMinor"`
	Status         string `json:"status"`
}

type LoanView struct {
	Terms             LoanTerms `json:"terms"`
	Today             string    `json:"today"`
	PrincipalMinor    int64     `json:"principalMinor"`
	InterestMinor     int64     `json:"interestMinor"`
	PayoffMinor       int64     `json:"payoffMinor"`
	DeadlineDebtMinor int64     `json:"deadlineDebtMinor"`
	ForecastDate      string    `json:"forecastDate"`
	PaidOff           bool      `json:"paidOff"`
	// Each entry stays within the safe integer range even when multiple expenses are overpayments.
	Overpayments []LoanPoint       `json:"overpayments"`
	Actual       []LoanPoint       `json:"actual"`
	Baseline     []LoanPoint       `json:"baseline"`
	Forecast     []LoanPoint       `json:"forecast"`
	Installments []LoanInstallment `json:"installments"`
}

type loanBalance struct {
	principal int64
	interest  big.Int
	remainder int64
	date      time.Time
}

func startingLoan(c LoanTerms) loanBalance {
	return loanBalance{principal: c.InitialMinor, date: loanDate(c.StartDate), remainder: loanInterestDenominator / 2}
}

func (b *loanBalance) accrue(date time.Time, rate int64) {
	// Civil dates are UTC midnights. Unix subtraction works across the whole supported date range.
	days := (date.Unix() - b.date.Unix()) / 86400
	if days <= 0 {
		return
	}
	numerator := new(big.Int).Mul(big.NewInt(b.principal), big.NewInt(rate*days))
	numerator.Add(numerator, big.NewInt(b.remainder))
	interest, remainder := new(big.Int), new(big.Int)
	interest.QuoRem(numerator, big.NewInt(loanInterestDenominator), remainder)
	b.interest.Add(&b.interest, interest)
	b.remainder = remainder.Int64()
	b.date = date
}

func (b *loanBalance) pay(amount int64) (principal, interest int64) {
	interest = amount
	if b.interest.Cmp(big.NewInt(amount)) < 0 {
		interest = b.interest.Int64()
	}
	b.interest.Sub(&b.interest, big.NewInt(interest))
	principal = min(b.principal, amount-interest)
	b.principal -= principal
	return
}

func (b *loanBalance) closed() bool {
	return b.principal == 0 && b.interest.Sign() == 0
}

func (b *loanBalance) debt() (int64, error) {
	if !b.interest.IsInt64() || b.interest.Int64() > maxMoney-b.principal {
		return 0, invalid("Долг с начисленными процентами превышает допустимый диапазон сумм.")
	}
	return b.principal + b.interest.Int64(), nil
}

type loanPayment struct {
	date   string
	amount int64
}

func loanPaymentDate(first time.Time, month int) time.Time {
	year, startMonth, day := first.Date()
	start := time.Date(year, startMonth+time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	lastDay := start.AddDate(0, 1, -1).Day()
	return start.AddDate(0, 0, min(day, lastDay)-1)
}

func simulateLoan(c LoanTerms, payments []loanPayment, until string, point func(loanPayment, int64, int64, int64)) loanBalance {
	balance := startingLoan(c)
	for _, payment := range payments {
		if payment.date > until {
			break
		}
		balance.accrue(loanDate(payment.date), c.AnnualRateBps)
		principal, interest := balance.pay(payment.amount)
		if point != nil {
			point(payment, principal, interest, balance.principal)
		}
	}
	balance.accrue(loanDate(until), c.AnnualRateBps)
	return balance
}

func calculateLoan(c LoanTerms, today string, payments []loanPayment) (LoanView, error) {
	start := LoanPoint{Date: c.StartDate, BalanceMinor: c.InitialMinor}
	out := LoanView{
		Terms: c, Today: today, Actual: []LoanPoint{start}, Baseline: []LoanPoint{start},
		Overpayments: []LoanPoint{}, Installments: []LoanInstallment{},
	}
	first := loanDate(c.FirstPaymentDate)
	horizon := loanDate(c.StartDate).AddDate(loanHorizonYears, 0, 0)
	baseline := startingLoan(c)
	for month := 0; ; month++ {
		date := loanPaymentDate(first, month)
		if date.After(horizon) || date.Year() > 9999 {
			break
		}
		key := date.Format(loanDateLayout)
		row := LoanInstallment{Date: key, AmountMinor: c.MonthlyMinor}
		if !baseline.closed() {
			baseline.accrue(date, c.AnnualRateBps)
			row.PrincipalMinor, row.InterestMinor = baseline.pay(c.MonthlyMinor)
			row.AmountMinor = row.PrincipalMinor + row.InterestMinor
			out.Baseline = append(out.Baseline, LoanPoint{key, baseline.principal, row.AmountMinor})
		}
		out.Installments = append(out.Installments, LoanInstallment{Date: key, AmountMinor: row.AmountMinor})
	}
	var paidOffDate string
	next := 0
	balance := simulateLoan(c, payments, today, func(payment loanPayment, principal, interest, remaining int64) {
		applied := principal + interest
		if applied > 0 {
			out.Actual = append(out.Actual, LoanPoint{payment.date, remaining, applied})
		}
		if excess := payment.amount - applied; excess > 0 {
			out.Overpayments = append(out.Overpayments, LoanPoint{payment.date, remaining, excess})
		}
		if remaining == 0 && applied > 0 {
			paidOffDate = payment.date
		}
		for applied > 0 && next < len(out.Installments) {
			row := &out.Installments[next]
			part := min(applied, row.AmountMinor-row.PaidMinor)
			interestPart := min(part, interest)
			row.PaidMinor += part
			row.InterestMinor += interestPart
			row.PrincipalMinor += part - interestPart
			applied -= part
			interest -= interestPart
			if row.PaidMinor == row.AmountMinor {
				next++
			}
		}
	})
	out.PrincipalMinor, out.PaidOff = balance.principal, balance.closed()
	var err error
	out.PayoffMinor, err = balance.debt()
	if err != nil {
		return out, err
	}
	out.InterestMinor = out.PayoffMinor - out.PrincipalMinor
	if out.Actual[len(out.Actual)-1].Date != today {
		out.Actual = append(out.Actual, LoanPoint{today, balance.principal, 0})
	}
	out.Forecast = []LoanPoint{{today, balance.principal, 0}}
	out.ForecastDate = paidOffDate
	if c.Deadline <= today {
		deadline := simulateLoan(c, payments, c.Deadline, nil)
		out.DeadlineDebtMinor, err = deadline.debt()
		if err != nil {
			return out, err
		}
	}
	deadlinePending := c.Deadline > today
	rows := out.Installments[:0]
	historical := startingLoan(c)
	historicalPayment := 0
	for _, row := range out.Installments {
		if deadlinePending && row.Date > c.Deadline {
			balance.accrue(loanDate(c.Deadline), c.AnnualRateBps)
			out.DeadlineDebtMinor, err = balance.debt()
			if err != nil {
				return out, err
			}
			deadlinePending = false
		}
		unpaid := row.AmountMinor - row.PaidMinor
		switch {
		case unpaid == 0 && (row.AmountMinor == c.MonthlyMinor || row.Date < today || balance.closed()):
			if paidOffDate != "" && row.Date > paidOffDate {
				continue
			}
			row.Status = "paid"
		case balance.closed():
			if row.Date > out.ForecastDate {
				continue
			}
			row.AmountMinor = row.PaidMinor
			row.Status = "settled"
		case row.Date < today:
			row.Status = "overdue"
			for historicalPayment < len(payments) && payments[historicalPayment].date <= row.Date {
				payment := payments[historicalPayment]
				historical.accrue(loanDate(payment.date), c.AnnualRateBps)
				historical.pay(payment.amount)
				historicalPayment++
			}
			historical.accrue(loanDate(row.Date), c.AnnualRateBps)
			// Estimate how the unpaid portion would have been applied on the due date.
			interest := unpaid
			if historical.interest.Cmp(big.NewInt(unpaid)) < 0 {
				interest = historical.interest.Int64()
			}
			row.InterestMinor += interest
			row.PrincipalMinor += min(historical.principal, unpaid-interest)
			row.AmountMinor = row.PrincipalMinor + row.InterestMinor
		default:
			date := loanDate(row.Date)
			balance.accrue(date, c.AnnualRateBps)
			// If the original plan had a smaller final installment, the forecast uses
			// the usual payment when missed payments leave additional debt.
			principal, interest := balance.pay(c.MonthlyMinor - row.PaidMinor)
			row.PrincipalMinor += principal
			row.InterestMinor += interest
			row.AmountMinor = row.PaidMinor + principal + interest
			row.Status = "pending"
			if row.PaidMinor > 0 {
				row.Status = "partial"
			}
			out.Forecast = append(out.Forecast, LoanPoint{row.Date, balance.principal, principal + interest})
			if balance.closed() {
				out.ForecastDate = row.Date
			}
		}
		rows = append(rows, row)
	}
	out.Installments = rows
	if deadlinePending {
		balance.accrue(loanDate(c.Deadline), c.AnnualRateBps)
		out.DeadlineDebtMinor, err = balance.debt()
	}
	return out, err
}
