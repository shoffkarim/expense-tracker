package main

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/xuri/excelize/v2"
)

const vstackFn = "_xlfn.VSTACK"

func (b *excelBook) writePlans(snapshot exportSnapshot) {
	goals := exportTable{sheet: "Цели", headers: strings.Split("ID счёта|Цель|Начало|Желаемая дата|Целевая сумма|Начальный остаток|Остаток при выгрузке|Остаток к сроку|Просрочено|Прогноз достижения|Цель достигнута|Превышен горизонт", "|")}
	loans := exportTable{sheet: "Займы", headers: strings.Split("ID категории|Заём|Дата остатка|Первый платёж|Желаемая дата|Начальный остаток|Платёж в месяц|Ставка|Основной долг при выгрузке|Проценты при выгрузке|К закрытию при выгрузке|Долг к сроку|Прогноз погашения|Погашен", "|")}
	goalRows := exportTable{sheet: "Взносы по целям", headers: strings.Split("ID счёта|Дата|Сумма|Оплачено|Статус", "|")}
	goalPayments := exportTable{sheet: "Платежи по взносам", headers: strings.Split("ID счёта|Дата взноса|ID операции|Дата платежа|Сумма", "|")}
	loanRows := exportTable{sheet: "Платежи по займам", headers: strings.Split("ID категории|Дата|Сумма|Оплачено|Основной долг|Проценты|Статус", "|")}
	for _, goal := range snapshot.goals {
		view := goal.view
		goals.rows = append(goals.rows, []any{exportID(goal.id), goal.name, exportDate(view.Start), exportDate(view.Config.Deadline),
			exportMoney(view.Config.TargetMinor), exportMoney(goal.initial), exportMoney(view.BalanceMinor), exportMoney(view.DeadlineBalanceMinor),
			exportMoney(view.OverdueMinor), exportDate(view.ForecastDate), view.Achieved, view.HorizonExceeded})
		for _, installment := range view.Installments {
			goalRows.rows = append(goalRows.rows, []any{exportID(goal.id), exportDate(installment.Date), exportMoney(installment.AmountMinor), exportMoney(installment.PaidMinor), installmentState(installment.Status)})
			for _, payment := range installment.Payments {
				goalPayments.rows = append(goalPayments.rows, []any{exportID(goal.id), exportDate(installment.Date), exportID(payment.TransactionID), exportDate(payment.Date), exportMoney(payment.AmountMinor)})
			}
		}
	}
	percentFmt := "0.00%"
	percentStyle, err := b.NewStyle(&excelize.Style{CustomNumFmt: &percentFmt})
	b.check(err)
	for _, loan := range snapshot.loans {
		view, terms := loan.view, loan.view.Terms
		loans.rows = append(loans.rows, []any{exportID(loan.id), loan.name, exportDate(terms.StartDate), exportDate(terms.FirstPaymentDate),
			exportDate(terms.Deadline), exportMoney(terms.InitialMinor), exportMoney(terms.MonthlyMinor), float64(terms.AnnualRateBps) / 10000,
			exportMoney(view.PrincipalMinor), exportMoney(view.InterestMinor), exportMoney(view.PayoffMinor), exportMoney(view.DeadlineDebtMinor),
			exportDate(view.ForecastDate), view.PaidOff})
		for _, installment := range view.Installments {
			loanRows.rows = append(loanRows.rows, []any{exportID(loan.id), exportDate(installment.Date), exportMoney(installment.AmountMinor),
				exportMoney(installment.PaidMinor), exportMoney(installment.PrincipalMinor), exportMoney(installment.InterestMinor), installmentState(installment.Status)})
		}
	}
	for _, table := range []exportTable{goals, loans, goalRows, goalPayments, loanRows} {
		b.table(table, "")
	}
	b.columnStyle(loans.sheet, "H", percentStyle)
	for index, goal := range snapshot.goals {
		sheet := fmt.Sprintf("Цель %d", goal.id)
		b.writeGoalChart(sheet, index+2, goal)
		b.linkToSheet(goals.sheet, fmt.Sprintf("B%d", index+2), sheet)
	}
	for index, loan := range snapshot.loans {
		sheet := fmt.Sprintf("Заём %d", loan.id)
		b.writeLoanChart(sheet, index+2, loan)
		b.linkToSheet(loans.sheet, fmt.Sprintf("B%d", index+2), sheet)
	}
}

func installmentState(state string) string {
	return map[string]string{
		"paid": "Оплачен", "pending": "Ожидается", "partial": "Оплачен частично",
		"overdue": "Просрочен", "settled": "Закрыт",
	}[state]
}

func (b *excelBook) linkToSheet(sheet, cell, target string) {
	b.check(b.SetCellHyperLink(sheet, cell, quoteExcelSheet(target)+"!A1", "Location"))
}

func (b *excelBook) planSheet(sheet, name string) {
	b.sheet(sheet)
	b.zoom(sheet, 68)
	b.header(sheet, 1, 1, name)
	b.check(b.SetColWidth(sheet, "A", "A", 29))
	b.check(b.SetColWidth(sheet, "B", "D", 16))
	b.check(b.SetColWidth(sheet, "E", "L", 15))
	b.row(sheet, 1, 5, "План и прогноз на дату выгрузки")
	b.header(sheet, 1, 7, "Дата", "Факт")
	b.columnStyle(sheet, "A", b.dateStyle)
	b.columnStyle(sheet, "B", b.amountStyle)
}

func (b *excelBook) writeGoalChart(sheet string, row int, goal exportGoal) {
	b.planSheet(sheet, goal.name)
	key := `'Цели'!$A$` + fmt.Sprint(row)
	b.formula(sheet, "P1", `IFERROR(INDEX(Accounts[Код для операций],MATCH(`+key+`,Accounts[ID],0)),"")`)
	b.formula(sheet, "P2", `'Цели'!$C$`+fmt.Sprint(row))
	b.formula(sheet, "P3", `'Цели'!$F$`+fmt.Sprint(row))
	b.formula(sheet, "B2", `INDEX(Accounts[Текущий остаток],MATCH(`+key+`,Accounts[ID],0))`)
	b.format(sheet, "B2", "B2", b.amountStyle)
	b.row(sheet, 1, 2, "Текущий остаток")
	b.row(sheet, 1, 3, "Желаемая дата", exportDate(goal.view.Config.Deadline))
	b.row(sheet, 1, 4, "Целевая сумма", exportMoney(goal.view.Config.TargetMinor))
	dates := filterFn + `(OpDate,(OpActive=1)*((OpSource=$P$1)+(OpTarget=$P$1)),ExportDay)`
	b.spill(sheet, "A8", sortFn+"("+uniqueFn+"("+vstackFn+"($P$2,ExportDay,"+dates+")))")
	keyRef := excelExactCriterion("$P$1")
	flow := func(accountColumn string) string {
		return `SUMIFS(OpMinor,OpActive,1,` + accountColumn + "," + keyRef + `,OpDate,"<="&` + spillRange("A8") + ")"
	}
	actual := guardedMoney(`ROUND($P$3*100,0)+` + flow("OpTarget") + "-" + flow("OpSource"))
	b.spill(sheet, "B8", `IF(ISNUMBER($P$3),`+actual+",\""+excelPrecisionError+"\")")
	fact := b.spillSeries(sheet, "GoalActual", "B7", "A8", "B8", "32826D")
	base := b.goalPlan(sheet, 13, "План без пропусков", goal.view.Baseline, "85918F")
	forecast := b.goalPlan(sheet, 16, "Прогноз", goal.view.Forecast, "466CAA")
	b.goalSnapshot(sheet, 19, goal.view.Actual)
	// Separate series mark the desired amount and deadline on the date axis.
	b.header(sheet, 24, 7, "Дата", "Целевая сумма", "Желаемая дата", "Ориентир")
	b.formula(sheet, "X8", "MIN(A8,B3)")
	b.formula(sheet, "X9", "MAX(B3,M8,P8,MAX("+spillRange("A8")+"),MAX(M8:M"+fmt.Sprint(7+len(goal.view.Baseline))+"),MAX(P8:P"+fmt.Sprint(7+len(goal.view.Forecast))+"))")
	b.formula(sheet, "Y8", "B4")
	b.formula(sheet, "Y9", "B4")
	b.formula(sheet, "Z8", "B3")
	b.formula(sheet, "Z9", "B3")
	b.row(sheet, 27, 8, exportMoney(0))
	b.formula(sheet, "AA9", "MAX(B4,MAX("+spillRange("B8")+"),MAX(N8:N"+fmt.Sprint(7+len(goal.view.Baseline))+"),MAX(Q8:Q"+fmt.Sprint(7+len(goal.view.Forecast))+"))")
	target := b.fixedSeries(sheet, "Y7", "X8:X9", "Y8:Y9", "BD8848")
	deadline := b.fixedSeries(sheet, "Z7", "Z8:Z9", "AA8:AA9", "BD8848")
	b.chart(sheet, "E2", "График накопления", excelize.Scatter, true, fact, forecast, base, target, deadline)
	// Calculation inputs share columns with source plan points below row 7.
	b.columnStyle(sheet, "M", b.dateStyle)
	b.columnStyle(sheet, "P", b.dateStyle)
	b.columnStyle(sheet, "S", b.dateStyle)
	b.columnStyle(sheet, "X", b.dateStyle)
	b.columnStyle(sheet, "Z", b.dateStyle)
}

func (b *excelBook) goalPlan(sheet string, col int, title string, points []GoalPoint, color string) excelize.ChartSeries {
	b.header(sheet, col, 7, "Дата", title, "Изменение")
	for i, p := range points {
		b.row(sheet, col, i+8, exportDate(p.Date), exportMoney(p.BalanceMinor), exportMoney(p.AmountMinor))
	}
	return b.fixedSeries(sheet, excelCell(col+1, 7), excelCell(col, 8)+":"+excelCell(col, 7+len(points)),
		excelCell(col+1, 8)+":"+excelCell(col+1, 7+len(points)), color)
}

func (b *excelBook) goalSnapshot(sheet string, col int, points []GoalPoint) {
	b.header(sheet, col, 7, "Дата", "Факт при выгрузке", "Изменение", "ID операции")
	for i, p := range points {
		b.row(sheet, col, i+8, exportDate(p.Date), exportMoney(p.BalanceMinor), exportMoney(p.AmountMinor), exportID(p.TransactionID))
	}
}

func (b *excelBook) writeLoanChart(sheet string, row int, loan exportLoan) {
	b.planSheet(sheet, loan.name)
	b.row(sheet, 1, 2, "Основной долг")
	b.row(sheet, 1, 3, "Начисленные проценты")
	b.row(sheet, 1, 4, "Сумма к закрытию")
	for i := 2; i <= 4; i++ {
		b.format(sheet, excelCell(2, i), excelCell(2, i), b.amountStyle)
	}
	b.header(sheet, 3, 7, "Платежи, ₽", "Переплаты, ₽")
	b.columnStyle(sheet, "C:D", b.amountStyle)
	b.row(sheet, 13, 1, "Категория", "Дата остатка", "Начальный остаток", "Ставка в сотых процента", "Желаемая дата")
	key := "'Займы'!$A$" + fmt.Sprint(row)
	b.formula(sheet, "M2", `IFERROR(INDEX(Categories[Код для операций],MATCH(`+key+`,Categories[ID],0)),"")`)
	for i, col := range []string{"C", "F", "H", "E"} {
		ref := "'Займы'!$" + col + "$" + fmt.Sprint(row)
		if col == "H" {
			ref = "ROUND(" + ref + "*10000,0)"
		}
		b.formula(sheet, excelCell(14+i, 2), ref)
	}
	b.format(sheet, "N2", "N2", b.dateStyle)
	b.format(sheet, "Q2", "Q2", b.dateStyle)
	b.format(sheet, "O2", "O2", b.amountStyle)
	b.loanFact(sheet, loan.view)
	fact := b.spillSeries(sheet, "LoanActual", "B7", "U8", "V8", "32826D")
	baseline := b.loanPlan(sheet, 13, "План без пропусков", loan.view.Baseline, "85918F")
	forecast := b.loanPlan(sheet, 16, "Прогноз", loan.view.Forecast, "466CAA")
	b.header(sheet, 24, 7, "Дата", "Факт при выгрузке", "Применённый платёж")
	for i, p := range loan.view.Actual {
		b.row(sheet, 24, i+8, exportDate(p.Date), exportMoney(p.BalanceMinor), exportMoney(p.AmountMinor))
	}
	b.header(sheet, 28, 7, "Дата", "Переплата при выгрузке", "Основной долг")
	for i, p := range loan.view.Overpayments {
		b.row(sheet, 28, i+8, exportDate(p.Date), exportMoney(p.AmountMinor), exportMoney(p.BalanceMinor))
	}
	b.header(sheet, 32, 7, "Желаемая дата", "Ориентир")
	b.formula(sheet, "AF8", "Q2")
	b.formula(sheet, "AF9", "Q2")
	b.row(sheet, 33, 8, exportMoney(0))
	b.formula(sheet, "AG9", "O2")
	deadline := b.fixedSeries(sheet, "AF7", "AF8:AF9", "AG8:AG9", "BD8848")
	b.chart(sheet, "E2", "График погашения основного долга", excelize.Scatter, true, fact, forecast, baseline, deadline)
}

func (b *excelBook) loanFact(sheet string, view LoanView) {
	const firstRow = 8
	start, today := loanDate(view.Terms.StartDate), loanDate(view.Today)
	days := int((today.Unix()-start.Unix())/86400) + 1
	lastRow := firstRow + days - 1
	if days < 1 || lastRow > excelize.TotalRows {
		b.check(&problem{http.StatusUnprocessableEntity, "Период займа превышает допустимое число строк Excel."})
		return
	}
	matchingDays := filterFn + `(OpDate,(OpActive=1)*(OpKind="Расход")*(OpCategory=$M$2)*(OpDate>=$N$2)*(OpDate<=ExportDay),ExportDay)`
	b.spill(sheet, "A8", sortFn+"("+uniqueFn+"("+vstackFn+"($N$2,ExportDay,"+matchingDays+")))")
	dates := spillRange("A8")
	payments := `SUMIFS(OpMinor,OpActive,1,OpKind,"Расход",OpCategory,` + excelExactCriterion("$M$2") + ",OpDate," + dates + ")"
	b.spill(sheet, "C8", payments+"/100")

	// Each state row represents one distinct payment date. Allocating for every
	// possible date in the exported interval allows new payments in Excel.
	denominator := fmt.Sprint(loanInterestDenominator)
	b.formula(sheet, "AJ7", "$N$2")
	b.formula(sheet, "AL7", `IF(ISNUMBER($O$2),ROUND($O$2*100,0),0)`)
	b.row(sheet, 39, 7, 0, loanInterestDenominator/2)
	b.formula(sheet, "AS7", "OR(NOT(LedgerPrecision),NOT(ISNUMBER($O$2)))")
	factor := "$P$2*(" + excelCivil("AJ8") + "-" + excelCivil("AJ7") + ")"
	// Divide both factors into quotient and remainder before multiplying to
	// preserve the carry in Excel for large but otherwise supported values.
	rate := fmt.Sprintf(`MOD(AL7,%[1]s)*MOD(AO8,%[1]s)+AN7`, denominator)
	interest := fmt.Sprintf(`AM7+QUOTIENT(AL7,%[1]s)*AO8+MOD(AL7,%[1]s)*QUOTIENT(AO8,%[1]s)+QUOTIENT(AP8,%[1]s)`, denominator)
	dateRange := spillRange("$A$8")
	for i, formula := range []string{
		"IF(ROWS(AJ$8:AJ8)>ROWS(" + dateRange + "),0,INDEX(" + dateRange + ",ROWS(AJ$8:AJ8)))",
		"IF(AJ8=0,0,ROUND(INDEX(" + spillRange("$C$8") + ",ROWS(AK$8:AK8))*100,0))",
		"IF(AJ8=0,0,MAX(0,AL7-MAX(0,AK8-AQ8)))",
		"IF(AJ8=0,0,MAX(0,AQ8-AK8))",
		"IF(AJ8=0,0,MOD(AP8," + denominator + "))",
		"IF(AJ8=0,0," + factor + ")",
		"IF(AJ8=0,0," + rate + ")",
		"IF(AJ8=0,0," + interest + ")",
		"IF(AJ8=0,0,MAX(0,AK8-AQ8-AL7))",
		"IF(AJ8=0,FALSE,OR(AS7,AQ8+AL7>" + fmt.Sprint(excelMoneyLimit) + "))",
	} {
		col := 36 + i // AJ
		b.sharedFormula(sheet, excelCell(col, firstRow), excelCell(col, lastRow), formula)
	}
	count := "ROWS(" + dates + ")"
	lookup := func(column, index string) string {
		return fmt.Sprintf("INDEX($%[1]s$8:$%[1]s$%[2]d,%[3]s)", column, lastRow, index)
	}
	all := sequenceFn + "(" + count + ")"
	available := func(index, value string) string {
		return `IF(` + lookup("AS", index) + `,"` + excelPrecisionError + `",` + value + ")"
	}
	b.spill(sheet, "B8", available(all, lookup("AL", all)+"/100"))
	b.spill(sheet, "D8", available(all, lookup("AR", all)+"/100"))
	b.formula(sheet, "B2", available(count, lookup("AL", count)+"/100"))
	b.formula(sheet, "B3", available(count, lookup("AM", count)+"/100"))
	b.formula(sheet, "B4", available(count, "ROUND(B2+B3,2)"))
	steps := sequenceFn + "(2*" + count + "-1)"
	b.spill(sheet, "U8", "INDEX("+dates+",INT("+steps+"/2)+1)")
	b.spill(sheet, "V8", "INDEX("+spillRange("B8")+",INT(("+steps+"+1)/2))")
	b.check(b.SetColVisible(sheet, "U:V", false))
	b.check(b.SetColVisible(sheet, "AJ:AS", false))
	b.check(b.SetColWidth(sheet, "M", "Q", 20))
}

func (b *excelBook) loanPlan(sheet string, col int, title string, points []LoanPoint, color string) excelize.ChartSeries {
	b.header(sheet, col, 7, "Дата", title, "Применено")
	// Use two points on the same payment date to draw the change as a step.
	if len(points) == 0 {
		b.row(sheet, col, 8, nil, nil, nil)
		return b.fixedSeries(sheet, excelCell(col+1, 7), excelCell(col, 8), excelCell(col+1, 8), color)
	}
	row := 8
	for i, p := range points {
		if i != 0 {
			b.row(sheet, col, row, exportDate(p.Date), exportMoney(points[i-1].BalanceMinor), nil)
			row++
		}
		b.row(sheet, col, row, exportDate(p.Date), exportMoney(p.BalanceMinor), exportMoney(p.AmountMinor))
		row++
	}
	return b.fixedSeries(sheet, excelCell(col+1, 7), excelCell(col, 8)+":"+excelCell(col, row-1),
		excelCell(col+1, 8)+":"+excelCell(col+1, row-1), color)
}

func (b *excelBook) fixedSeries(sheet, label, x, y, color string) excelize.ChartSeries {
	ref := quoteExcelSheet(sheet) + "!"
	return excelSeries(ref+label, ref+x, ref+y, color)
}
