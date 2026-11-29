package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

type exportDate string
type exportMoney int64
type exportID int64

type exportTable struct {
	sheet   string
	headers []string
	rows    [][]any
}

type exportGoal struct {
	id      int64
	name    string
	initial int64
	view    GoalView
}

type exportLoan struct {
	id   int64
	name string
	view LoanView
}

type exportSnapshot struct {
	now    time.Time
	tables []exportTable
	goals  []exportGoal
	loans  []exportLoan
}

type exportQuery struct {
	sheet   string
	headers string
	fields  string
	sql     string
}

// These projections define the public workbook layout independently of the SQLite schema.
var exportQueries = []exportQuery{
	{"Операции", "ID|Дата|Тип|Сумма|ID счёта списания|ID счёта зачисления|ID категории|Описание|Комментарий|Теги|Статус|ID импорта|Страница|Строка",
		"id-miii----i--", `SELECT t.id,t.date,CASE t.kind WHEN 'expense' THEN 'Расход' WHEN 'income' THEN 'Доход' ELSE 'Перевод' END,t.amount_minor,
		t.source_account_id,t.destination_account_id,t.category_id,t.description,t.comment,
		(SELECT group_concat(name,char(10)) FROM (SELECT tg.name FROM transaction_tags tt JOIN tags tg ON tg.id=tt.tag_id WHERE tt.transaction_id=t.id ORDER BY tg.key)),
		CASE t.deleted WHEN 0 THEN 'Активна' ELSE 'Удалена' END,t.import_id,NULLIF(t.source_page,0),NULLIF(t.row_number,0)
		FROM transactions t ORDER BY t.date DESC,t.id DESC`},
	{"Счета", "ID|Название|Тип|Архив|Начальный остаток|Остаток при выгрузке|Лимит в месяц|Цвет|Значок|Позиция",
		"i---mmm---", `SELECT id,name,CASE type WHEN 'goal' THEN 'Цель' ELSE 'Счёт' END,CASE archived WHEN 0 THEN 'Нет' ELSE 'Да' END,
		initial_balance_minor,balance_minor,monthly_limit_minor,color,icon,dashboard_position FROM accounts ORDER BY archived,dashboard_position,id`},
	{"Категории", "ID|Название|Тип|Архив|Лимит в месяц|Цвет|Значок|Позиция",
		"i---m---", `SELECT id,name,CASE kind WHEN 'expense' THEN 'Расход' ELSE 'Доход' END,CASE archived WHEN 0 THEN 'Нет' ELSE 'Да' END,
		monthly_limit_minor,color,icon,dashboard_position FROM categories ORDER BY kind,archived,dashboard_position,id`},
	{"Корректировки", "ID|ID счёта|Было|Стало|Дата и время UTC",
		"iimm-", `SELECT id,account_id,before_minor,after_minor,created_at FROM balance_adjustments ORDER BY id`},
	{"Теги", "ID|Название", "i-", `SELECT id,name FROM tags ORDER BY key,id`},
	{"Теги операций", "ID операции|ID тега|Тег", "ii-", `SELECT transaction_id,tag_id,name FROM transaction_tags JOIN tags ON tags.id=tag_id ORDER BY transaction_id,key`},
	{"Импорт", "ID|ID счёта|Дата и время UTC|Сохранено|Пропущено|Контрольная сумма файла",
		"ii----", `SELECT id,account_id,created_at,saved_count,skipped_count,file_hash FROM imports ORDER BY id`},
	{"Строки импорта", "ID импорта|Страница|Строка|Часть|Дата|Сумма в выписке|Описание для сверки|ID операции",
		"i---dm-i", `SELECT import_id,source_page,row_number,part_index+1,date,amount_minor,description_key,transaction_id FROM import_rows ORDER BY import_id,source_page,row_number,part_index`},
	{"Настройки", "Месячный лимит", "m", `SELECT monthly_limit_minor FROM settings WHERE id=1`},
	{"Версии графиков целей", "ID счёта|Дата вступления в силу|График", "id-", `SELECT account_id,effective_date,schedule FROM goal_schedules ORDER BY account_id,effective_date`},
	{"Изменения взносов", "ID счёта|Дата|Сумма|Зафиксировано", "idm-", `SELECT account_id,date,amount_minor,frozen FROM goal_overrides ORDER BY account_id,date`},
	{"Распределение взносов", "ID счёта|Дата взноса|ID операции|Сумма", "idim", `SELECT account_id,date,transaction_id,amount_minor FROM goal_payment_allocations ORDER BY account_id,date,transaction_id`},
}

func (s *Store) readExport(ctx context.Context) (exportSnapshot, error) {
	out := exportSnapshot{now: s.now()}
	err := s.write(ctx, func(tx *sql.Tx) error {
		for _, query := range exportQueries {
			table, err := readExportTable(ctx, tx, query)
			if err != nil {
				return err
			}
			out.tables = append(out.tables, table)
		}
		rules, err := readExportRules(ctx, tx)
		if err != nil {
			return err
		}
		out.tables = append(out.tables, rules)
		goals, err := readExportTable(ctx, tx, exportQuery{fields: "i-", sql: "SELECT account_id,name FROM goals JOIN accounts ON id=account_id ORDER BY account_id"})
		if err != nil {
			return err
		}
		for _, row := range goals.rows {
			id := int64(row[0].(exportID))
			data, err := loadGoalDetails(ctx, tx, id)
			if err != nil {
				return err
			}
			view, err := calculateGoal(data, id, out.now)
			if err != nil {
				return err
			}
			out.goals = append(out.goals, exportGoal{id, row[1].(string), data.Initial, view})
		}
		loans, err := readExportTable(ctx, tx, exportQuery{fields: "i-", sql: "SELECT category_id,name FROM loans JOIN categories ON id=category_id ORDER BY category_id"})
		if err != nil {
			return err
		}
		today := out.now.Format(loanDateLayout)
		for _, row := range loans.rows {
			id := int64(row[0].(exportID))
			terms, payments, err := loadLoan(ctx, tx, id, today)
			if err != nil {
				return err
			}
			view, err := calculateLoan(terms, today, payments)
			if err != nil {
				return err
			}
			out.loans = append(out.loans, exportLoan{id, row[1].(string), view})
		}
		return nil
	})
	return out, err
}

func readExportTable(ctx context.Context, tx *sql.Tx, query exportQuery) (exportTable, error) {
	table := exportTable{sheet: query.sheet, headers: strings.Split(query.headers, "|")}
	rows, err := tx.QueryContext(ctx, query.sql)
	if err != nil {
		return table, err
	}
	defer rows.Close()
	for rows.Next() {
		values := make([]any, len(query.fields))
		fields := make([]any, len(values))
		for i := range values {
			fields[i] = &values[i]
		}
		if err = rows.Scan(fields...); err != nil {
			return table, err
		}
		for i, value := range values {
			if value == nil {
				continue
			}
			switch query.fields[i] {
			case 'i':
				values[i] = exportID(value.(int64))
			case 'm':
				values[i] = exportMoney(value.(int64))
			case 'd':
				values[i] = exportDate(value.(string))
			}
		}
		table.rows = append(table.rows, values)
	}
	return table, rows.Err()
}

func readExportRules(ctx context.Context, tx *sql.Tx) (exportTable, error) {
	table := exportTable{sheet: "Правила", headers: strings.Split("ID|Позиция|Название|ID счёта|Направление|Условие|Текстовые условия|День|Сумма|ID категории|ID счёта перевода|Теги", "|")}
	rows, err := tx.QueryContext(ctx, "SELECT id,position,payload FROM rules ORDER BY position,id")
	if err != nil {
		return table, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, position int64
		var payload string
		var rule Rule
		if err := rows.Scan(&id, &position, &payload); err != nil {
			return table, err
		}
		if err := json.Unmarshal([]byte(payload), &rule); err != nil {
			return table, err
		}
		table.rows = append(table.rows, []any{exportID(id), position, rule.Name, exportID(rule.AccountID), rule.Direction,
			rule.Condition, rule.textOptions(), rule.Day, exportMoney(rule.AmountMinor), exportID(rule.CategoryID), exportID(rule.OtherAccountID), rule.Tags})
	}
	return table, rows.Err()
}
