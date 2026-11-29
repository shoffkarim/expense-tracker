package main

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode/utf8"
)

type OperationInput struct {
	Tags                 []string `json:"tags,omitempty"`
	Kind                 string   `json:"kind"`
	Date                 string   `json:"date"`
	AmountMinor          int64    `json:"amountMinor"`
	SourceAccountID      int64    `json:"sourceAccountId,omitempty"`
	DestinationAccountID int64    `json:"destinationAccountId,omitempty"`
	CategoryID           int64    `json:"categoryId,omitempty"`
	Description          string   `json:"description"`
	Comment              string   `json:"comment"`
}
type Operation struct {
	ID int64 `json:"id"`
	OperationInput
	ImportID   int64 `json:"importId,omitempty"`
	SourcePage int   `json:"sourcePage,omitempty"`
	RowNumber  int   `json:"rowNumber,omitempty"`
}

const operationColumns = `id,kind,date,amount_minor,COALESCE(source_account_id,0),COALESCE(destination_account_id,0),COALESCE(category_id,0),description,comment,COALESCE(import_id,0),source_page,row_number`

type operationClockKey struct{}

func operationTime(ctx context.Context) time.Time {
	if now, ok := ctx.Value(operationClockKey{}).(time.Time); ok {
		return now
	}
	return time.Now()
}

type scanner interface{ Scan(...any) error }

func scanOperation(row scanner) (Operation, error) {
	var o Operation
	err := row.Scan(&o.ID, &o.Kind, &o.Date, &o.AmountMinor, &o.SourceAccountID, &o.DestinationAccountID, &o.CategoryID, &o.Description, &o.Comment, &o.ImportID, &o.SourcePage, &o.RowNumber)
	return o, err
}

func validDate(date string) bool {
	parsed, err := time.Parse("2006-01-02", date)
	return err == nil && parsed.Format("2006-01-02") == date && parsed.Year() >= 1900
}

func validateOperation(ctx context.Context, tx *sql.Tx, in OperationInput, old *Operation) error {
	if _, err := normalizeTags(in.Tags); err != nil {
		return err
	}
	if !validDate(in.Date) {
		return invalid("Укажите дату в формате ГГГГ-ММ-ДД, начиная с 1900 года.")
	}
	if in.AmountMinor <= 0 || in.AmountMinor > maxMoney {
		return invalid("Сумма операции должна быть положительным целым числом копеек.")
	}
	if utf8.RuneCountInString(in.Description) > 4000 || utf8.RuneCountInString(in.Comment) > 2000 {
		return invalid("Слишком длинное описание или комментарий.")
	}
	switch in.Kind {
	case "expense":
		if in.SourceAccountID <= 0 || in.DestinationAccountID != 0 || in.CategoryID <= 0 {
			return invalid("Для расхода выберите счёт и категорию расхода.")
		}
	case "income":
		if in.DestinationAccountID <= 0 || in.SourceAccountID != 0 || in.CategoryID <= 0 {
			return invalid("Для дохода выберите категорию дохода и счёт.")
		}
	case "transfer":
		if in.SourceAccountID <= 0 || in.DestinationAccountID <= 0 || in.SourceAccountID == in.DestinationAccountID || in.CategoryID != 0 {
			return invalid("Для перевода выберите два разных счёта.")
		}
	default:
		return invalid("Неизвестный тип операции.")
	}
	for _, id := range []int64{in.SourceAccountID, in.DestinationAccountID} {
		if id == 0 {
			continue
		}
		var archived bool
		var accountType string
		if err := tx.QueryRowContext(ctx, "SELECT archived,type FROM accounts WHERE id=?", id).Scan(&archived, &accountType); err != nil {
			if err == sql.ErrNoRows {
				return invalid("Выбранный счёт не найден.")
			}
			return err
		}
		if accountType == "goal" {
			var start string
			if err := tx.QueryRowContext(ctx, "SELECT start_date FROM goals WHERE account_id=?", id).Scan(&start); err != nil {
				return err
			}
			now := operationTime(ctx)
			if in.Date < start || in.Date > now.Format("2006-01-02") {
				return invalid("Дата операции цели должна быть между датой создания цели и сегодняшним днём.")
			}
		}
		// Existing historical links may remain archived, but cannot be newly selected.
		if archived && (old == nil || (id != old.SourceAccountID && id != old.DestinationAccountID)) {
			return conflict("Выбранный счёт находится в архиве. Обновите справочник.")
		}
	}
	if in.CategoryID > 0 {
		var kind string
		var archived bool
		var loanStart sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT c.kind,c.archived,l.start_date
			FROM categories c LEFT JOIN loans l ON l.category_id=c.id WHERE c.id=?`, in.CategoryID).Scan(&kind, &archived, &loanStart); err != nil {
			if err == sql.ErrNoRows {
				return invalid("Выбранная категория не найдена.")
			}
			return err
		}
		if loanStart.Valid && (in.Date < loanStart.String || in.Date > operationTime(ctx).Format(loanDateLayout)) {
			return invalid("Дата платежа по кредиту должна быть между датой начального остатка и сегодняшним днём.")
		}
		if kind != in.Kind {
			return invalid("Тип категории не соответствует операции.")
		}
		if archived && (old == nil || in.CategoryID != old.CategoryID) {
			return conflict("Выбранная категория находится в архиве. Обновите справочник.")
		}
	}
	return nil
}

func applyOperation(ctx context.Context, tx *sql.Tx, in OperationInput, direction int64) error {
	return applyChanges(ctx, tx, operationChange{in, direction})
}

type operationChange struct {
	operation OperationInput
	direction int64
}

// Apply the net edit, so reverting the old operation cannot transiently overflow
// an account after a manual balance correction. Each call has at most two changes.
func applyChanges(ctx context.Context, tx *sql.Tx, changes ...operationChange) error {
	accounts := map[int64]int64{}
	type monthKey struct {
		categoryID int64
		month      string
	}
	months := map[monthKey]int64{}
	for _, change := range changes {
		in := change.operation
		delta := in.AmountMinor * change.direction
		accounts[in.SourceAccountID] -= delta
		accounts[in.DestinationAccountID] += delta
		if in.CategoryID != 0 {
			months[monthKey{in.CategoryID, in.Date[:7]}] += delta
		}
	}
	for id, delta := range accounts {
		if id == 0 || delta == 0 {
			continue
		}
		var balance int64
		if err := tx.QueryRowContext(ctx, "SELECT balance_minor FROM accounts WHERE id=?", id).Scan(&balance); err != nil {
			return err
		}
		next, err := checkedAdd(balance, delta)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE accounts SET balance_minor=? WHERE id=?", next, id); err != nil {
			return err
		}
	}
	for key, delta := range months {
		if delta == 0 {
			continue
		}
		var current int64
		err := tx.QueryRowContext(ctx, "SELECT amount_minor FROM category_months WHERE category_id=? AND month=?", key.categoryID, key.month).Scan(&current)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		next, err := checkedAdd(current, delta)
		if err != nil {
			return err
		}
		if next < 0 {
			return invalid("Нарушена согласованность итогов категории.")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO category_months(category_id,month,amount_minor) VALUES(?,?,?)
			ON CONFLICT(category_id,month) DO UPDATE SET amount_minor=excluded.amount_minor`, key.categoryID, key.month, next)
		if err != nil {
			return err
		}
	}
	return nil
}

func insertOperation(ctx context.Context, tx *sql.Tx, in OperationInput, importID int64, page, row int) (int64, error) {
	if err := validateOperation(ctx, tx, in, nil); err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO transactions(kind,date,amount_minor,source_account_id,destination_account_id,category_id,description,comment,import_id,source_page,row_number)
		VALUES(?,?,?,NULLIF(?,0),NULLIF(?,0),NULLIF(?,0),?,?,NULLIF(?,0),?,?)`,
		in.Kind, in.Date, in.AmountMinor, in.SourceAccountID, in.DestinationAccountID, in.CategoryID, in.Description, in.Comment, importID, page, row)
	if err != nil {
		return 0, err
	}
	if err = applyOperation(ctx, tx, in, 1); err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	_, err = saveTags(ctx, tx, in.Tags, id)
	return id, err
}

func (s *Store) saveOperation(ctx context.Context, id int64, in OperationInput) (int64, error) {
	ctx = context.WithValue(ctx, operationClockKey{}, s.now())
	err := s.write(ctx, func(tx *sql.Tx) error {
		if id == 0 {
			var err error
			id, err = insertOperation(ctx, tx, in, 0, 0, 0)
			return err
		}
		old, err := scanOperation(tx.QueryRowContext(ctx, "SELECT "+operationColumns+" FROM transactions WHERE id=? AND deleted=0", id))
		if err != nil {
			return err
		}
		if err = validateOperation(ctx, tx, in, &old); err != nil {
			return err
		}
		if old.Kind != in.Kind || old.Date != in.Date || old.AmountMinor != in.AmountMinor || old.SourceAccountID != in.SourceAccountID || old.DestinationAccountID != in.DestinationAccountID {
			if _, err = tx.ExecContext(ctx, "DELETE FROM goal_payment_allocations WHERE transaction_id=?", id); err != nil {
				return err
			}
		}
		if err = applyChanges(ctx, tx, operationChange{old.OperationInput, -1}, operationChange{in, 1}); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE transactions SET kind=?,date=?,amount_minor=?,source_account_id=NULLIF(?,0),destination_account_id=NULLIF(?,0),category_id=NULLIF(?,0),description=?,comment=? WHERE id=?`,
			in.Kind, in.Date, in.AmountMinor, in.SourceAccountID, in.DestinationAccountID, in.CategoryID, in.Description, in.Comment, id)
		if err != nil {
			return err
		}
		if in.Tags != nil {
			_, err = saveTags(ctx, tx, in.Tags, id)
		}
		return err
	})
	return id, err
}

func (s *Store) deleteOperation(ctx context.Context, id int64) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		old, err := scanOperation(tx.QueryRowContext(ctx, "SELECT "+operationColumns+" FROM transactions WHERE id=? AND deleted=0", id))
		if err != nil {
			return err
		}
		if err = applyOperation(ctx, tx, old.OperationInput, -1); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM goal_payment_allocations WHERE transaction_id=?", id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE transactions SET deleted=1 WHERE id=?", id)
		return err
	})
}

type HistoryFilter struct {
	AccountID, CategoryID int64
	From, To              string
	Tag                   string
	Kind                  string
	Page                  int
}
type History struct {
	Transactions []Operation `json:"transactions"`
	Total        int         `json:"total"`
	Page         int         `json:"page"`
	PageSize     int         `json:"pageSize"`
}

func (s *Store) history(ctx context.Context, f HistoryFilter) (History, error) {
	out := History{Transactions: []Operation{}, Page: f.Page, PageSize: 20}
	if f.Page < 1 || f.Page > 1000000 || f.AccountID < 0 || f.CategoryID < 0 || (f.From != "" && !validDate(f.From)) || (f.To != "" && !validDate(f.To)) || (f.From != "" && f.To != "" && f.From > f.To) ||
		(f.Kind != "" && f.Kind != "expense" && f.Kind != "income" && f.Kind != "transfer") {
		return out, invalid("Некорректные параметры истории.")
	}
	clause, args := transactionConditions(f)
	err := s.write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM transactions WHERE "+clause, args...).Scan(&out.Total); err != nil {
			return err
		}
		queryArgs := append(append([]any{}, args...), out.PageSize, (f.Page-1)*out.PageSize)
		rows, err := tx.QueryContext(ctx, "SELECT "+operationColumns+" FROM transactions WHERE "+clause+" ORDER BY date DESC,id DESC LIMIT ? OFFSET ?", queryArgs...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			o, err := scanOperation(rows)
			if err != nil {
				return err
			}
			out.Transactions = append(out.Transactions, o)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for i := range out.Transactions {
			out.Transactions[i].Tags, err = operationTags(ctx, tx, out.Transactions[i].ID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func transactionConditions(f HistoryFilter) (string, []any) {
	where := []string{"deleted=0"}
	args := []any{}
	if f.AccountID != 0 {
		where = append(where, "(source_account_id=? OR destination_account_id=?)")
		args = append(args, f.AccountID, f.AccountID)
	}
	if f.CategoryID != 0 {
		where = append(where, "category_id=?")
		args = append(args, f.CategoryID)
	}
	if f.Kind != "" {
		where = append(where, "transactions.kind=?")
		args = append(args, f.Kind)
	}
	if f.Tag != "" {
		where = append(where, "EXISTS (SELECT 1 FROM transaction_tags tt JOIN tags tg ON tg.id=tt.tag_id WHERE tt.transaction_id=transactions.id AND tg.key=?)")
		args = append(args, descriptionKey(f.Tag))
	}
	if f.From != "" {
		where = append(where, "date>=?")
		args = append(args, f.From)
	}
	if f.To != "" {
		where = append(where, "date<=?")
		args = append(args, f.To)
	}
	clause := strings.Join(where, " AND ")
	return clause, args
}
