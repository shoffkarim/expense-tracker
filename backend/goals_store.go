package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"time"
)

type goalClockKey struct{}

const goalsSchema = `ALTER TABLE accounts ADD COLUMN type TEXT NOT NULL DEFAULT 'regular' CHECK(type IN ('regular','goal'));
CREATE TABLE goals(account_id INTEGER PRIMARY KEY REFERENCES accounts(id), start_date TEXT NOT NULL, config TEXT NOT NULL);
CREATE TABLE goal_schedules(account_id INTEGER NOT NULL REFERENCES goals(account_id), effective_date TEXT NOT NULL, schedule TEXT NOT NULL, PRIMARY KEY(account_id,effective_date));
CREATE TABLE goal_overrides(account_id INTEGER NOT NULL REFERENCES goals(account_id), date TEXT NOT NULL, amount_minor INTEGER NOT NULL CHECK(amount_minor>0 AND amount_minor<=9007199254740991), frozen INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(account_id,date));
PRAGMA user_version=7;`

// These links preserve already allocated receipts across schedule changes.
// They do not affect the ledger balance and are invalidated on financial edits.
const goalAllocationsSchema = `CREATE TABLE goal_payment_allocations (
 account_id INTEGER NOT NULL REFERENCES goals(account_id),
 date TEXT NOT NULL,
 transaction_id INTEGER NOT NULL REFERENCES transactions(id),
 amount_minor INTEGER NOT NULL CHECK(amount_minor>0 AND amount_minor<=9007199254740991),
 PRIMARY KEY(account_id,date,transaction_id)
); CREATE INDEX goal_allocations_transaction ON goal_payment_allocations(transaction_id);
PRAGMA user_version=8;`

type goalAllocation struct {
	Date   string
	Amount int64
}

type GoalConfig struct {
	TargetMinor int64        `json:"targetMinor"`
	Deadline    string       `json:"deadline"`
	Schedule    GoalSchedule `json:"schedule"`
}

func (g GoalConfig) validate(now time.Time) error {
	if g.TargetMinor <= 0 || g.TargetMinor > maxMoney {
		return invalid("Сумма цели должна быть положительной.")
	}
	if !validDate(g.Deadline) || g.Deadline > now.AddDate(100, 0, 0).Format("2006-01-02") {
		return invalid("Укажите дату цели в пределах 100 лет.")
	}
	return g.Schedule.validate()
}

type goalVersion struct {
	Date     string
	Schedule GoalSchedule
}
type goalOverride struct {
	Amount int64
	Frozen bool
}
type goalData struct {
	Config           GoalConfig
	Start            string
	Initial, Balance int64
	Archived         bool
	Versions         []goalVersion
	Overrides        map[string]goalOverride
	Operations       []Operation
	Allocations      map[int64][]goalAllocation
}

func loadGoal(ctx context.Context, tx *sql.Tx, id int64) (g goalData, err error) {
	var raw string
	err = tx.QueryRowContext(ctx, `SELECT g.start_date,g.config,a.initial_balance_minor,a.balance_minor,a.archived FROM goals g JOIN accounts a ON a.id=g.account_id WHERE account_id=?`, id).Scan(&g.Start, &raw, &g.Initial, &g.Balance, &g.Archived)
	if err != nil {
		return
	}
	err = json.Unmarshal([]byte(raw), &g.Config)
	return
}
func loadGoalDetails(ctx context.Context, tx *sql.Tx, id int64) (goalData, error) {
	g, err := loadGoal(ctx, tx, id)
	if err != nil {
		return g, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT effective_date,schedule FROM goal_schedules WHERE account_id=? ORDER BY effective_date", id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var v goalVersion
		var raw string
		if err = rows.Scan(&v.Date, &raw); err != nil {
			rows.Close()
			return g, err
		}
		if err = json.Unmarshal([]byte(raw), &v.Schedule); err != nil {
			rows.Close()
			return g, err
		}
		g.Versions = append(g.Versions, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	g.Overrides = map[string]goalOverride{}
	rows, err = tx.QueryContext(ctx, "SELECT date,amount_minor,frozen FROM goal_overrides WHERE account_id=?", id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var date string
		var o goalOverride
		if err = rows.Scan(&date, &o.Amount, &o.Frozen); err != nil {
			rows.Close()
			return g, err
		}
		g.Overrides[date] = o
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	g.Allocations = map[int64][]goalAllocation{}
	rows, err = tx.QueryContext(ctx, "SELECT transaction_id,date,amount_minor FROM goal_payment_allocations WHERE account_id=? ORDER BY date", id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var transactionID int64
		var allocation goalAllocation
		if err = rows.Scan(&transactionID, &allocation.Date, &allocation.Amount); err != nil {
			rows.Close()
			return g, err
		}
		g.Allocations[transactionID] = append(g.Allocations[transactionID], allocation)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return g, err
	}
	rows, err = tx.QueryContext(ctx, "SELECT "+operationColumns+" FROM transactions WHERE deleted=0 AND (source_account_id=? OR destination_account_id=?) ORDER BY date,id", id, id)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		o, e := scanOperation(rows)
		if e != nil {
			rows.Close()
			return g, e
		}
		g.Operations = append(g.Operations, o)
	}
	err = rows.Err()
	rows.Close()
	return g, err
}
func saveGoal(ctx context.Context, tx *sql.Tx, id int64, c GoalConfig, now time.Time, create bool) error {
	raw, _ := json.Marshal(c)
	schedule, _ := json.Marshal(c.Schedule)
	if create {
		if c.Deadline < now.Format("2006-01-02") {
			return invalid("Дата новой цели не может быть в прошлом.")
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO goals(account_id,start_date,config) VALUES(?,?,?)", id, now.Format("2006-01-02"), string(raw)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO goal_schedules VALUES(?,?,?)", id, now.Format("2006-01-02"), string(schedule))
		return err
	}
	old, err := loadGoalDetails(ctx, tx, id)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(old.Config.Schedule, c.Schedule) || old.Config.TargetMinor != c.TargetMinor {
		calculated, err := calculateGoal(old, id, now)
		if err != nil {
			return err
		}
		// Snapshot all existing assignments, including earlier parts of the same receipt.
		if _, err = tx.ExecContext(ctx, "DELETE FROM goal_payment_allocations WHERE account_id=?", id); err != nil {
			return err
		}
		for _, row := range calculated.Installments {
			for _, payment := range row.Payments {
				if _, err = tx.ExecContext(ctx, "INSERT INTO goal_payment_allocations VALUES(?,?,?,?)", id, row.Date, payment.TransactionID, payment.AmountMinor); err != nil {
					return err
				}
			}
		}
		tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")
		for _, r := range calculated.Installments {
			if r.PaidMinor > 0 {
				if _, err = tx.ExecContext(ctx, "INSERT INTO goal_overrides VALUES(?,?,?,1) ON CONFLICT(account_id,date) DO UPDATE SET amount_minor=excluded.amount_minor,frozen=1", id, r.Date, r.AmountMinor); err != nil {
					return err
				}
			}
		}
		for date, o := range old.Overrides {
			d, _ := time.Parse("2006-01-02", date)
			if date >= tomorrow && !o.Frozen && c.Schedule.amount(d) == 0 {
				if _, err = tx.ExecContext(ctx, "DELETE FROM goal_overrides WHERE account_id=? AND date=? AND frozen=0", id, date); err != nil {
					return err
				}
			}
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO goal_schedules VALUES(?,?,?) ON CONFLICT(account_id,effective_date) DO UPDATE SET schedule=excluded.schedule", id, tomorrow, string(schedule)); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "UPDATE goals SET config=? WHERE account_id=?", string(raw), id)
	return err
}
func (s *Store) goal(ctx context.Context, id int64) (out GoalView, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		g, e := loadGoalDetails(ctx, tx, id)
		if e != nil {
			return e
		}
		out, e = calculateGoal(g, id, s.now())
		return e
	})
	return
}
func (s *Store) overrideGoal(ctx context.Context, id int64, date string, amount int64) error {
	if !validDate(date) || date <= s.now().Format("2006-01-02") || amount <= 0 || amount > maxMoney {
		return invalid("Изменять можно только будущие взносы; сумма должна быть положительной.")
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		g, err := loadGoalDetails(ctx, tx, id)
		if err != nil {
			return err
		}
		if g.Archived {
			return conflict("Цель находится в архиве.")
		}
		v, err := calculateGoal(g, id, s.now())
		if err != nil {
			return err
		}
		for _, row := range v.Installments {
			if row.Date == date {
				if row.PaidMinor > 0 {
					return conflict("У взноса уже есть оплата.")
				}
				_, err = tx.ExecContext(ctx, "INSERT INTO goal_overrides VALUES(?,?,?,0) ON CONFLICT(account_id,date) DO UPDATE SET amount_minor=excluded.amount_minor", id, date, amount)
				return err
			}
		}
		return conflict("Взнос больше не входит в план. Обновите страницу.")
	})
}
func registerGoalsAPI(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("POST /api/goals/preview", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			GoalConfig
			InitialMinor int64 `json:"initialMinor"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if err := in.GoalConfig.validate(s.now()); err != nil {
			apiFailure(w, err)
			return
		}
		if in.InitialMinor < 0 || in.InitialMinor > maxMoney {
			apiFailure(w, invalid("Некорректный начальный остаток."))
			return
		}
		start := s.now().Format("2006-01-02")
		out, err := calculateGoal(goalData{Config: in.GoalConfig, Start: start, Initial: in.InitialMinor, Balance: in.InitialMinor, Versions: []goalVersion{{start, in.Schedule}}}, 0, s.now())
		out.Installments = nil
		jsonResult(w, out, err)
	})
	mux.HandleFunc("GET /api/goals/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		out, err := s.goal(r.Context(), id)
		out.Total = len(out.Installments)
		out.Installments = nil
		jsonResult(w, out, err)
	})
	mux.HandleFunc("GET /api/goals/{id}/installments", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		page := 1
		var err error
		if raw := r.URL.Query().Get("page"); raw != "" {
			page, err = strconv.Atoi(raw)
		}
		if err != nil || page < 1 || page > 1000000 {
			apiFailure(w, invalid("Некорректная страница."))
			return
		}
		out, err := s.goal(r.Context(), id)
		if err != nil {
			apiFailure(w, err)
			return
		}
		total := len(out.Installments)
		from := min((page-1)*50, total)
		to := min(from+50, total)
		jsonResult(w, map[string]any{"installments": out.Installments[from:to], "total": total, "page": page, "pageSize": 50}, nil)
	})
	mux.HandleFunc("PUT /api/goals/{id}/installments/{date}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		var in struct {
			AmountMinor int64 `json:"amountMinor"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		err := s.overrideGoal(r.Context(), id, r.PathValue("date"), in.AmountMinor)
		jsonResult(w, map[string]bool{"ok": err == nil}, err)
	})
}
