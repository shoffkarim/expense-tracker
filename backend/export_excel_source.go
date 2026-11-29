package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/xuri/excelize/v2"
)

const (
	spillRef   = "_xlfn.ANCHORARRAY"
	filterFn   = "_xlfn._xlws.FILTER"
	sortFn     = "_xlfn._xlws.SORT"
	uniqueFn   = "_xlfn.UNIQUE"
	sequenceFn = "_xlfn.SEQUENCE"
	letFn      = "_xlfn.LET"
)

func excelOpKey(id exportID, label string) string {
	return strconv.FormatInt(int64(id), 10) + " · " + label
}

func (b *excelBook) writeSource(snapshot exportSnapshot) {
	accountKeys, categoryKeys := b.writeTables(snapshot.tables)
	b.writeOperationFormulas(accountKeys, categoryKeys)
	b.writeOverview(snapshot.now, accountKeys, categoryKeys)
}

func (b *excelBook) writeTables(tables []exportTable) (int, int) {
	accounts, categories := map[exportID]string{}, map[exportID]string{}
	for _, table := range tables {
		switch table.sheet {
		case "Счета", "Категории":
			keys := accounts
			if table.sheet == "Категории" {
				keys = categories
			}
			for _, row := range table.rows {
				id := row[0].(exportID)
				keys[id] = excelOpKey(id, row[1].(string))
			}
		}
	}
	for _, table := range tables {
		name := ""
		switch table.sheet {
		case "Операции":
			name = "Operations"
			for _, row := range table.rows {
				for _, column := range []int{4, 5, 6} {
					if id, ok := row[column].(exportID); ok {
						keys := accounts
						if column == 6 {
							keys = categories
						}
						row[column] = keys[id]
					}
				}
			}
			table.headers[4], table.headers[5], table.headers[6] = "Счёт списания", "Счёт зачисления", "Категория"
		case "Счета":
			name = "Accounts"
			table.headers = append(table.headers, "Код для операций", "Текущий остаток", "Расход за месяц")
			for i, row := range table.rows {
				table.rows[i] = append(row, accounts[row[0].(exportID)])
			}
		case "Категории":
			name = "Categories"
			table.headers = append(table.headers, "Код для операций", "Сумма за месяц")
			for i, row := range table.rows {
				table.rows[i] = append(row, categories[row[0].(exportID)])
			}
		case "Корректировки":
			name = "Adjustments"
			table.headers = append(table.headers, "Изменение в копейках")
		}
		b.table(table, name)
		if table.sheet == "Корректировки" {
			for i := range table.rows {
				r := i + 2
				b.formula(table.sheet, excelCell(6, r), fmt.Sprintf(`IF(AND(ISNUMBER(C%d),ISNUMBER(D%d)),ROUND(D%d*100,0)-ROUND(C%d*100,0),0)`, r, r, r, r))
			}
		}
	}
	return len(accounts), len(categories)
}

func (b *excelBook) writeOperationFormulas(accounts, categories int) {
	const sheet = "Операции"
	b.columnStyle(sheet, "B", b.dateStyle)
	b.columnStyle(sheet, "D", b.amountStyle)
	b.check(b.SetColWidth(sheet, "E", "G", 30))
	b.check(b.SetColWidth(sheet, "P", "P", 64))
	b.header(sheet, 16, 1, "Как добавить операцию")
	b.row(sheet, 16, 2, "Добавьте строку внизу таблицы «Операции».")
	b.row(sheet, 16, 3, "Укажите дату, тип, сумму и нужные счета и категорию.")
	b.row(sheet, 16, 4, "Пустой статус означает, что операция активна.")
	b.row(sheet, 16, 5, "Суммы — в рублях. Счета и категории выбирайте из списков.")
	b.row(sheet, 16, 6, "Статус «Удалена» исключает строку из расчётов.")
	b.staticList(sheet, "C2:C1048576", "Расход", "Доход", "Перевод")
	b.staticList(sheet, "K2:K1048576", "Активна", "Удалена")
	if accounts > 0 {
		b.name("", "AccountChoices", fmt.Sprintf("'Счета'!$K$2:$K$%d", accounts+1))
		b.rangeList(sheet, "E2:F1048576", "AccountChoices")
		b.rangeList("Обзор", "B5", "AccountChoices")
	}
	if categories > 0 {
		b.name("", "CategoryChoices", fmt.Sprintf("'Категории'!$I$2:$I$%d", categories+1))
		b.rangeList(sheet, "G2:G1048576", "CategoryChoices")
	}

	const calc = "Расчёт операций"
	b.sheet(calc)
	b.header(calc, 1, 1, "Копейки", "В расчёте", "Дата", "Тип", "Списание", "Зачисление", "Категория")
	b.spill(calc, "A2", `IF(ISNUMBER(Operations[Сумма]),ROUND(IF(ISNUMBER(Operations[Сумма]),Operations[Сумма],0)*100,0),0)`)
	b.spill(calc, "B2", `(Operations[Статус]<>"Удалена")*ISNUMBER(Operations[Дата])*(Operations[Дата]>0)*(Operations[Дата]<>60)*(Operations[Дата]<=2958465)*(_xlfn.ANCHORARRAY(A2)>0)`)
	for i, header := range []string{"Дата", "Тип", "Счёт списания", "Счёт зачисления", "Категория"} {
		b.spill(calc, excelCell(i+3, 2), "IF(Operations["+header+"]=\"\" ,\"\",Operations["+header+"])")
	}
	for i, label := range []string{"OpMinor", "OpActive", "OpDate", "OpKind", "OpSource", "OpTarget", "OpCategory"} {
		col, _ := excelize.ColumnNumberToName(i + 1)
		b.name("", label, spillRef+"('Расчёт операций'!$"+col+"$2)")
	}
	b.formula(calc, "I2", `AND(COUNTIFS(Operations[Статус],"<>Удалена",Operations[Сумма],"Точно:*")=0,SUMPRODUCT(OpActive,OpMinor)<=999999999999999)`)
	b.name("", "LedgerPrecision", "'Расчёт операций'!$I$2")
	b.check(b.SetSheetVisible(calc, false))
}

func (b *excelBook) staticList(sheet, sqref string, options ...string) {
	validation := excelize.NewDataValidation(true)
	validation.Sqref = sqref
	b.check(validation.SetDropList(options))
	b.check(b.AddDataValidation(sheet, validation))
}

func (b *excelBook) rangeList(sheet, sqref, name string) {
	validation := excelize.NewDataValidation(true)
	validation.Sqref = sqref
	validation.SetSqrefDropList(name)
	b.check(b.AddDataValidation(sheet, validation))
}

func guardedMoney(minor string) string {
	return fmt.Sprintf(`IF(LedgerPrecision,_xlfn.LET(_xlpm.minorValue,%[1]s,IF(ABS(_xlpm.minorValue)<=%[2]d,_xlpm.minorValue/100,"%[3]s")),"%[3]s")`, minor, excelMoneyLimit, excelPrecisionError)
}

func (b *excelBook) moneyFormula(sheet, cell, raw string) {
	b.formula(sheet, cell, guardedMoney(raw))
	b.format(sheet, cell, cell, b.amountStyle)
}

func sumOperations(kind, account, category, from, to string) string {
	criteria := "OpActive,1,OpKind," + kind
	if category != "" {
		criteria += ",OpCategory," + excelExactCriterion(category)
	}
	if from != "" {
		criteria += `,OpDate,">="&` + from
	}
	if to != "" {
		criteria += `,OpDate,"<="&` + to
	}
	all := "SUMIFS(OpMinor," + criteria + ")"
	if account == "" {
		return all
	}
	target := "OpSource"
	if kind == `"Доход"` {
		target = "OpTarget"
	}
	return `IF(` + account + `="",` + all + `,SUMIFS(OpMinor,` + criteria + "," + target + "," + excelExactCriterion(account) + "))"
}

func excelExactCriterion(value string) string {
	// SUMIFS treats literal * and ? as wildcards even when the value comes from a cell.
	return `"="&SUBSTITUTE(SUBSTITUTE(SUBSTITUTE(` + value + `,"~","~~"),"*","~*"),"?","~?")`
}

func (b *excelBook) writeOverview(now time.Time, accounts, categories int) {
	const sheet = "Обзор"
	b.zoom(sheet, 85)
	first := startOfMonth(now)
	last := first.AddDate(0, 1, -1)
	b.header(sheet, 1, 1, "Выписка", "Выгружено")
	b.row(sheet, 2, 2, exportDate(now.Format(chartDate)))
	b.header(sheet, 1, 4, "Фильтры аналитики", "Значение")
	b.row(sheet, 1, 5, "Счёт")
	b.row(sheet, 1, 6, "Дата начала", exportDate(first.Format(chartDate)))
	b.row(sheet, 1, 7, "Дата окончания", exportDate(last.Format(chartDate)))
	b.row(sheet, 1, 8, "Режим", "По датам")
	b.staticList(sheet, "B8", "По датам", "За всё время")
	b.columnStyle(sheet, "B", b.dateStyle)
	b.row(sheet, 4, 5, "Пустой счёт — все счета.")
	b.row(sheet, 4, 6, "Фильтры действуют на листах «Структура», «Динамика» и «Лимит».")
	b.row(sheet, 4, 7, "Редактируйте строки таблицы на листе «Операции» для пересчёта итогов.")
	b.row(sheet, 4, 8, "Используйте настольный Excel для Microsoft 365 или Excel 2024.")
	b.header(sheet, 1, 10, "Обзор за месяц выгрузки", "Сумма")
	b.row(sheet, 1, 11, "Баланс активных счетов")
	b.row(sheet, 1, 12, "Доход")
	b.row(sheet, 1, 13, "Расход")
	b.row(sheet, 1, 14, "Общий месячный лимит")
	b.check(b.SetColWidth(sheet, "A", "B", 32))
	b.check(b.SetColWidth(sheet, "C", "C", 4))
	b.check(b.SetColWidth(sheet, "D", "D", 84))

	b.name("", "ExportDay", "'Обзор'!$B$2")
	b.name("", "SelectedAccount", "'Обзор'!$B$5")
	b.name("", "SelectedFrom", `IF('Обзор'!$B$8="За всё время",0,N('Обзор'!$B$6))`)
	b.name("", "SelectedTo", `IF('Обзор'!$B$8="За всё время",0,N('Обзор'!$B$7))`)
	b.name("", "MonthStart", "DATE(YEAR(ExportDay),MONTH(ExportDay),1)")
	b.name("", "MonthEnd", "EOMONTH(ExportDay,0)")
	b.formula(sheet, "D9", `IF(AND(SelectedFrom>0,SelectedTo>0,SelectedFrom>SelectedTo),"Дата начала должна быть не позже даты окончания.","")`)
	b.formula(sheet, "D10", `IF(LedgerPrecision,"","Суммы вне точности Excel сохранены в книге как текст.")`)
	for i := 2; i <= accounts+1; i++ {
		account, initial := fmt.Sprintf("K%d", i), fmt.Sprintf("E%d", i)
		key := excelExactCriterion(account)
		delta := fmt.Sprintf(`SUMIFS(Adjustments[Изменение в копейках],Adjustments[ID счёта],A%d)`, i)
		in := "SUMIFS(OpMinor,OpActive,1,OpTarget," + key + ")"
		out := "SUMIFS(OpMinor,OpActive,1,OpSource," + key + ")"
		formula := fmt.Sprintf(`IF(OR(NOT(ISNUMBER(%s)),COUNTIFS(Adjustments[ID счёта],A%d,Adjustments[Было],"Точно:*")+COUNTIFS(Adjustments[ID счёта],A%d,Adjustments[Стало],"Точно:*")>0),"%s",%s)`,
			initial, i, i, excelPrecisionError, guardedMoney("ROUND("+initial+"*100,0)+"+delta+"+"+in+"-"+out))
		b.formula("Счета", fmt.Sprintf("L%d", i), formula)
		b.format("Счета", fmt.Sprintf("L%d", i), fmt.Sprintf("L%d", i), b.amountStyle)
		b.moneyFormula("Счета", fmt.Sprintf("M%d", i), sumOperations(`"Расход"`, account, "", "MonthStart", "MonthEnd"))
	}
	for i := 2; i <= categories+1; i++ {
		b.moneyFormula("Категории", fmt.Sprintf("J%d", i), sumOperations(fmt.Sprintf("C%d", i), "", fmt.Sprintf("I%d", i), "MonthStart", "MonthEnd"))
	}
	if accounts != 0 {
		b.formula(sheet, "B11", `IF(COUNTIFS(Accounts[Архив],"Нет",Accounts[Текущий остаток],"`+excelPrecisionError+`")>0,"`+excelPrecisionError+`",`+
			guardedMoney(`ROUND(SUMIF(Accounts[Архив],"Нет",Accounts[Текущий остаток])*100,0)`)+")")
		b.format(sheet, "B11", "B11", b.amountStyle)
	} else {
		b.row(sheet, 2, 11, exportMoney(0))
	}
	b.moneyFormula(sheet, "B12", sumOperations(`"Доход"`, "", "", "MonthStart", "MonthEnd"))
	b.moneyFormula(sheet, "B13", sumOperations(`"Расход"`, "", "", "MonthStart", "MonthEnd"))
	b.formula(sheet, "B14", `IF('Настройки'!A2="","",'Настройки'!A2)`)
	b.format(sheet, "B14", "B14", b.amountStyle)
}
