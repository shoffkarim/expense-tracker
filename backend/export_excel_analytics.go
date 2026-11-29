package main

import (
	"fmt"

	"github.com/xuri/excelize/v2"
)

func spillRange(cell string) string { return spillRef + "(" + cell + ")" }

func excelCivil(serial string) string { return "(" + serial + "-(" + serial + ">60))" }
func excelSerial(civil string) string { return "(" + civil + "+(" + civil + ">=60))" }

func excelMonthEnd(serial string) string {
	// DATE handles arrays of dates, including ranges returned by a spill.
	return letFn + "(_xlpm.monthEnd,IF(" + serial + ">=DATE(9999,12,1),2958465,DATE(YEAR(" + serial + "),MONTH(" + serial + ")+1,0)),IF(_xlpm.monthEnd=60,59,_xlpm.monthEnd))"
}

func excelDateLabel(serial, level string) string {
	month := `RIGHT("0"&MONTH(` + serial + "),2)"
	switch level {
	case "day":
		return `RIGHT("0"&DAY(` + serial + `),2)&"."&` + month
	case "month":
		return month + `&"."&YEAR(` + serial + ")"
	default:
		return "YEAR(" + serial + ")"
	}
}

func (b *excelBook) writeAnalytics(hasLimit bool) {
	b.name("", "FilterValid", "OR(SelectedFrom=0,SelectedTo=0,SelectedFrom<=SelectedTo)")
	b.name("", "FilterBegin", "MAX(1,SelectedFrom)")
	b.name("", "FilterEnd", "IF(SelectedTo=0,2958465,SelectedTo)")
	b.name("", "AnchorDay", "IF(SelectedTo>0,SelectedTo,IF(SelectedFrom>0,SelectedFrom,ExportDay))")
	b.name("", "AnchorMonth", "DATE(YEAR(AnchorDay),MONTH(AnchorDay),1)")
	b.name("", "AnchorEnd", "IF(AnchorMonth=MonthStart,ExportDay,"+excelMonthEnd("AnchorMonth")+")")
	b.name("", "PreviousMonth", "IF(AnchorMonth=1,0,EDATE(AnchorMonth,-1))")
	b.name("", "PreviousEnd", "IF(PreviousMonth=0,0,IF(AnchorMonth=MonthStart,MIN(PreviousMonth+DAY(ExportDay)-1,IF(AnchorMonth=61,59,AnchorMonth-1)),IF(AnchorMonth=61,59,AnchorMonth-1)))")
	b.writeStructure()
	b.writeDynamics()
	b.writeLimit(hasLimit)
}

func (b *excelBook) analyticColumns(sheet, date, amount string) {
	b.zoom(sheet, 75)
	b.check(b.SetColWidth(sheet, "A", "D", 16))
	b.check(b.SetColWidth(sheet, "E", "E", 4))
	if date != "" {
		b.columnStyle(sheet, date, b.dateStyle)
	}
	b.columnStyle(sheet, amount, b.amountStyle)
}

func (b *excelBook) writeStructure() {
	const sheet = "Структура"
	b.analyticColumns(sheet, "", "B")
	b.check(b.SetColWidth(sheet, "A", "A", 34))
	b.header(sheet, 1, 1, "Категория расходов", "Сумма")
	b.header(sheet, 12, 1, "Категория доходов", "Сумма")
	b.check(b.SetColWidth(sheet, "C", "C", 4))
	b.check(b.SetColWidth(sheet, "D", "K", 13))
	b.check(b.SetColWidth(sheet, "L", "L", 30))
	b.check(b.SetColWidth(sheet, "M", "M", 16))
	b.columnStyle(sheet, "M", b.amountStyle)
	for i, kind := range []string{`"Расход"`, `"Доход"`} {
		col := 1 + i*11
		labelCell, valueCell := excelCell(col, 2), excelCell(col+1, 2)
		keys := filterFn + `(Categories[Код для операций],Categories[Тип]=` + kind + `,"")`
		total := sumOperations(kind, "SelectedAccount", keys, "FilterBegin", "FilterEnd")
		b.spill(sheet, valueCell, `IF(FilterValid,`+guardedMoney(total)+",0)")
		b.spill(sheet, labelCell, filterFn+`(Categories[Название],Categories[Тип]=`+kind+`,"")`)
		title := []string{"Расходы по категориям", "Доходы по категориям"}[i]
		chartCell := []string{"D2", "D24"}[i]
		series := b.spillSeries(sheet, fmt.Sprintf("Structure%d", i+1), excelCell(col+1, 1), labelCell, valueCell, "32826D")
		b.chart(sheet, chartCell, title, excelize.Doughnut, false, series)
	}
}

func (b *excelBook) writeDynamics() {
	const sheet = "Динамика"
	b.analyticColumns(sheet, "A:B", "C")
	b.header(sheet, 1, 1, "Начало периода", "Конец периода", "Расходы", "Период")
	b.check(b.SetColWidth(sheet, "F", "K", 15))
	// The two tables are side by side so an unrestricted history can grow
	// without overwriting the six-month summary or the first chart.
	b.header(sheet, 12, 1, "Начало месяца", "Конец периода", "Доходы", "Расходы", "Разница", "Месяц")
	b.check(b.SetColWidth(sheet, "L", "Q", 21))
	b.columnStyle(sheet, "L:M", b.dateStyle)
	b.columnStyle(sheet, "N:P", b.amountStyle)

	b.writeExpenseBuckets(sheet)
	firstMonth := "IF(AnchorMonth<=DATE(1900,5,1),1,EDATE(AnchorMonth,-5))"
	b.spill(sheet, "L2", "IF(FilterValid,EDATE("+firstMonth+","+sequenceFn+"(MIN(6,(YEAR(AnchorMonth)-1900)*12+MONTH(AnchorMonth)),1,0)),0)")
	monthStarts, monthEnds := spillRange("L2"), spillRange("M2")
	endOfMonth := excelMonthEnd(monthStarts)
	b.spill(sheet, "M2", `IF(`+monthStarts+`=0,0,IF(`+endOfMonth+">AnchorEnd,AnchorEnd,"+endOfMonth+"))")
	for i, kind := range []string{`"Доход"`, `"Расход"`} {
		sum := sumOperations(kind, "SelectedAccount", "", monthStarts, monthEnds)
		b.spill(sheet, excelCell(14+i, 2), `IF(`+monthStarts+`=0,0,`+guardedMoney(sum)+")")
	}
	b.spill(sheet, "P2", `IF(ISNUMBER(`+spillRange("N2")+"),IF(ISNUMBER("+spillRange("O2")+"),ROUND("+spillRange("N2")+"-"+spillRange("O2")+",2),\""+excelPrecisionError+"\"),\""+excelPrecisionError+"\")")
	b.spill(sheet, "Q2", `IF(`+monthStarts+`=0,"",`+excelDateLabel(monthStarts, "month")+")")
	b.chart(sheet, "F2", "Динамика расходов", excelize.Col, false, b.spillSeries(sheet, "ExpenseBuckets", "C1", "D2", "C2", "C47745"))
	b.chart(sheet, "F24", "Доходы и расходы по месяцам", excelize.Col, false,
		b.spillSeries(sheet, "MonthlyIncome", "N1", "Q2", "N2", "32826D"),
		b.spillSeries(sheet, "MonthlyExpense", "O1", "Q2", "O2", "C47745"))
}

func (b *excelBook) writeExpenseBuckets(sheet string) {
	criteria := `OpActive,1,OpKind,"Расход"`
	for _, bound := range []struct{ cell, fn, selected string }{{"S2", "_xlfn.MINIFS", "SelectedFrom"}, {"S3", "_xlfn.MAXIFS", "SelectedTo"}} {
		query := func(filtered bool) string {
			conditions := criteria
			if filtered {
				conditions += ",OpSource," + excelExactCriterion("SelectedAccount")
			}
			return bound.fn + "(OpDate," + conditions + ")"
		}
		b.formula(sheet, bound.cell, `IF(`+bound.selected+`>0,`+bound.selected+`,IF(SelectedAccount="",`+query(false)+","+query(true)+"))")
	}
	b.formula(sheet, "S4", `IF(OR(NOT(FilterValid),S2=0,S3=0,S2>S3),0,IF(IF(YEAR(S2)<=9996,S3>=DATE(YEAR(S2)+3,MONTH(S2),DAY(S2)),FALSE),4,IF(`+
		excelCivil("S3")+"-"+excelCivil("S2")+">=90,3,IF("+excelCivil("S3")+"-"+excelCivil("S2")+">=31,2,1))))")
	b.row(sheet, 18, 2, "От")
	b.row(sheet, 18, 3, "До")
	b.row(sheet, 18, 4, "Шаг")
	b.format(sheet, "S2", "S3", b.dateStyle)
	b.check(b.SetColWidth(sheet, "R", "S", 17))
	start, end := excelCivil("S2"), excelCivil("S3")
	weeksStart := start + "-MOD(" + start + "-1,7)"
	weeksEnd := end + "-MOD(" + end + "-1,7)"
	index := func(count string) string { return sequenceFn + "(" + count + ",1,0)" }
	monthCount := "(YEAR(S3)-YEAR(S2))*12+MONTH(S3)-MONTH(S2)+1"
	weekCount := "QUOTIENT((" + weeksEnd + ")-(" + weeksStart + "),7)+1"
	days := excelSerial(start + "+" + index(end+"-"+start+"+1"))
	weeks := excelSerial("(" + weeksStart + ")+7*" + index(weekCount))
	months := "EDATE(DATE(YEAR(S2),MONTH(S2),1)," + index(monthCount) + ")"
	years := "DATE(YEAR(S2)+" + index("YEAR(S3)-YEAR(S2)+1") + ",1,1)"
	b.spill(sheet, "A2", `IF(S4=0,0,`+letFn+"(_xlpm.periodStarts,IF(S4=1,"+days+",IF(S4=2,"+weeks+",IF(S4=3,"+months+","+years+"))),IF(_xlpm.periodStarts<S2,S2,_xlpm.periodStarts)))")
	bucketStarts := spillRange("A2")
	civilStarts := excelCivil(bucketStarts)
	lastWeekDay := excelSerial(civilStarts + "+6-MOD(" + civilStarts + "-1,7)")
	periodEnd := "IF(S4=1," + bucketStarts + ",IF(S4=2," + lastWeekDay + ",IF(S4=3," + excelMonthEnd(bucketStarts) + ",DATE(YEAR(" + bucketStarts + "),12,31))))"
	b.spill(sheet, "B2", `IF(`+bucketStarts+`=0,0,`+letFn+"(_xlpm.periodEnds,"+periodEnd+",IF(_xlpm.periodEnds>S3,S3,_xlpm.periodEnds)))")
	sum := sumOperations(`"Расход"`, "SelectedAccount", "", bucketStarts, spillRange("B2"))
	b.spill(sheet, "C2", `IF(`+bucketStarts+`=0,0,`+guardedMoney(sum)+")")
	labels := "IF(S4<=2," + excelDateLabel(bucketStarts, "day") + ",IF(S4=3," + excelDateLabel(bucketStarts, "month") + "," + excelDateLabel(bucketStarts, "year") + "))"
	b.spill(sheet, "D2", `IF(`+bucketStarts+`=0,"",`+labels+")")
}

func (b *excelBook) writeLimit(hasLimit bool) {
	const sheet = "Лимит"
	b.analyticColumns(sheet, "A", "B:C")
	b.header(sheet, 1, 1, "Дата", "Накопленные расходы", "Месячный лимит", "День")
	b.spill(sheet, "A2", `IF(FilterValid,`+excelSerial(excelCivil("AnchorMonth")+"+"+sequenceFn+"("+excelCivil("AnchorEnd")+"-"+excelCivil("AnchorMonth")+"+1,1,0)")+",0)")
	total := sumOperations(`"Расход"`, "", "", "AnchorMonth", spillRange("A2"))
	b.spill(sheet, "B2", `IF(`+spillRange("A2")+`=0,0,`+guardedMoney(total)+")")
	b.spill(sheet, "C2", `IF(`+spillRange("A2")+`=0,"",IF('Настройки'!$A$2="","",'Настройки'!$A$2))`)
	b.spill(sheet, "D2", `IF(`+spillRange("A2")+`=0,"",`+excelDateLabel(spillRange("A2"), "day")+")")
	series := []excelize.ChartSeries{b.spillSeries(sheet, "LimitExpenses", "B1", "D2", "B2", "C47745")}
	if hasLimit {
		series = append(series, b.spillSeries(sheet, "LimitMonthly", "C1", "D2", "C2", "7B69A4"))
	}
	b.chart(sheet, "F2", "Накопленные расходы и лимит · все счета", excelize.Line, false, series...)

	b.header(sheet, 12, 1, "Категория", "Выбранный месяц", "Предыдущий месяц", "Разница")
	b.check(b.SetColWidth(sheet, "L", "L", 31))
	b.check(b.SetColWidth(sheet, "M", "O", 22))
	b.columnStyle(sheet, "M:O", b.amountStyle)
	b.check(b.SetColWidth(sheet, "F", "K", 15))
	keys := filterFn + `(Categories[Код для операций],Categories[Тип]="Расход","")`
	b.spill(sheet, "L2", filterFn+`(Categories[Название],Categories[Тип]="Расход","")`)
	for i, period := range [][2]string{{"AnchorMonth", "AnchorEnd"}, {"PreviousMonth", "PreviousEnd"}} {
		sum := sumOperations(`"Расход"`, "SelectedAccount", keys, period[0], period[1])
		b.spill(sheet, excelCell(13+i, 2), `IF(OR(NOT(FilterValid),PreviousMonth=0),"",`+guardedMoney(sum)+")")
	}
	b.spill(sheet, "O2", `IF(ISNUMBER(`+spillRange("M2")+"),IF(ISNUMBER("+spillRange("N2")+"),ROUND("+spillRange("M2")+"-"+spillRange("N2")+",2),\"\"),\"\")")
	b.chart(sheet, "F24", "Сравнение расходов по категориям", excelize.Col, false,
		b.spillSeries(sheet, "CurrentCategories", "M1", "L2", "M2", "C47745"),
		b.spillSeries(sheet, "PreviousCategories", "N1", "L2", "N2", "72918C"))
}

func (b *excelBook) spillSeries(sheet, key, label, x, y, color string) excelize.ChartSeries {
	qualified := quoteExcelSheet(sheet) + "!"
	for _, axis := range []struct{ suffix, start string }{{"X", x}, {"Y", y}} {
		col, row, _ := excelize.CellNameToCoordinates(axis.start)
		name, _ := excelize.ColumnNumberToName(col)
		anchor := qualified + "$" + name + "$" + fmt.Sprint(row)
		// Chart series expect a range reference. INDEX returns the end cell
		// of the expanding formula's results, even when the file is renamed.
		end := fmt.Sprintf("INDEX(%s$%s:$%s,%d+ROWS(%s)-1)", qualified, name, name, row, spillRange(anchor))
		b.name(sheet, key+axis.suffix, anchor+":"+end)
	}
	return excelSeries(qualified+label, qualified+key+"X", qualified+key+"Y", color)
}

func excelSeries(label, x, y, color string) excelize.ChartSeries {
	return excelize.ChartSeries{Name: label, Categories: x, Values: y,
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{color}},
		Line: excelize.LineOptions{Width: 2}}
}

func (b *excelBook) chart(sheet, cell, title string, kind excelize.ChartType, dateAxis bool, series ...excelize.ChartSeries) {
	axisFont := excelize.Font{Color: "535F5B", Size: 9}
	chart := &excelize.Chart{Type: kind, Series: series,
		Dimension:    excelize.ChartDimension{Width: 585, Height: 360},
		Title:        excelize.ChartTitle{Paragraph: []excelize.RichTextRun{{Text: title}}},
		Legend:       excelize.ChartLegend{Position: "bottom"},
		ShowBlanksAs: "gap",
		XAxis:        excelize.ChartAxis{Font: axisFont},
		YAxis:        excelize.ChartAxis{Font: axisFont, MajorGridLines: true},
	}
	if len(series) == 1 && kind != excelize.Doughnut {
		chart.Legend.Position = "none"
	}
	if dateAxis {
		chart.XAxis.NumFmt = excelize.ChartNumFmt{CustomNumFmt: "mm.yyyy"}
	}
	b.check(b.AddChart(sheet, cell, chart))
}
