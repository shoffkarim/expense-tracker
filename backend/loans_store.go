package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

const loansSchema = `
CREATE TABLE loans (
    category_id INTEGER PRIMARY KEY REFERENCES categories(id),
    initial_minor INTEGER NOT NULL CHECK(initial_minor BETWEEN 1 AND 9007199254740991),
    start_date TEXT NOT NULL,
    first_payment_date TEXT NOT NULL,
    monthly_minor INTEGER NOT NULL CHECK(monthly_minor BETWEEN 1 AND 9007199254740991),
    annual_rate_bps INTEGER NOT NULL CHECK(annual_rate_bps BETWEEN 0 AND 1000000),
    deadline TEXT NOT NULL
);
PRAGMA user_version=9;
`

type LoanInput struct {
	LoanTerms
	Name  string `json:"name"`
	Color string `json:"color"`
	Icon  string `json:"icon"`
}

func (s *Store) createLoan(ctx context.Context, in LoanInput) (int64, error) {
	today := s.now().Format(loanDateLayout)
	if err := in.LoanTerms.validate(today); err != nil {
		return 0, err
	}
	if err := validAppearance(in.Name, in.Color, in.Icon); err != nil {
		return 0, err
	}
	if _, err := calculateLoan(in.LoanTerms, today, nil); err != nil {
		return 0, err
	}
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = insertCategory(ctx, tx, "expense", in.Name, in.Color, in.Icon)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO loans
			(category_id,initial_minor,start_date,first_payment_date,monthly_minor,annual_rate_bps,deadline)
			VALUES(?,?,?,?,?,?,?)`, id, in.InitialMinor, in.StartDate, in.FirstPaymentDate, in.MonthlyMinor, in.AnnualRateBps, in.Deadline)
		return err
	})
	return id, err
}

func insertCategory(ctx context.Context, tx *sql.Tx, kind, name, color, icon string) (int64, error) {
	result, err := tx.ExecContext(ctx, "INSERT INTO categories(kind,name,color,icon) VALUES(?,?,?,?)", kind, strings.TrimSpace(name), color, icon)
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

func loadLoan(ctx context.Context, tx *sql.Tx, id int64, today string) (LoanTerms, []loanPayment, error) {
	var c LoanTerms
	err := tx.QueryRowContext(ctx, `SELECT initial_minor,start_date,first_payment_date,monthly_minor,annual_rate_bps,deadline
		FROM loans WHERE category_id=?`, id).Scan(&c.InitialMinor, &c.StartDate, &c.FirstPaymentDate, &c.MonthlyMinor, &c.AnnualRateBps, &c.Deadline)
	if err != nil {
		return c, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT date,amount_minor FROM transactions
		WHERE category_id=? AND kind='expense' AND deleted=0 AND date BETWEEN ? AND ? ORDER BY date,id`, id, c.StartDate, today)
	if err != nil {
		return c, nil, err
	}
	defer rows.Close()
	var payments []loanPayment
	for rows.Next() {
		var payment loanPayment
		if err := rows.Scan(&payment.date, &payment.amount); err != nil {
			return c, nil, err
		}
		payments = append(payments, payment)
	}
	return c, payments, rows.Err()
}

func (s *Store) loan(ctx context.Context, id int64) (LoanView, error) {
	today := s.now().Format(loanDateLayout)
	var view LoanView
	err := s.write(ctx, func(tx *sql.Tx) error {
		terms, payments, err := loadLoan(ctx, tx, id, today)
		if err != nil {
			return err
		}
		view, err = calculateLoan(terms, today, payments)
		return err
	})
	return view, err
}

func registerLoansAPI(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("POST /api/loans/preview", func(w http.ResponseWriter, r *http.Request) {
		var in LoanTerms
		if !readJSON(w, r, &in) {
			return
		}
		today := s.now().Format(loanDateLayout)
		if err := in.validate(today); err != nil {
			jsonResult(w, nil, err)
			return
		}
		view, err := calculateLoan(in, today, nil)
		jsonResult(w, view, err)
	})
	mux.HandleFunc("POST /api/loans", func(w http.ResponseWriter, r *http.Request) {
		var in LoanInput
		if !readJSON(w, r, &in) {
			return
		}
		id, err := s.createLoan(r.Context(), in)
		jsonResult(w, map[string]int64{"categoryId": id}, err)
	})
	mux.HandleFunc("GET /api/loans/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if !ok {
			return
		}
		view, err := s.loan(r.Context(), id)
		jsonResult(w, view, err)
	})
}
