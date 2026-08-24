package store

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/VilasGupta/transaction-infra-lab/internal/middleware"
	"github.com/VilasGupta/transaction-infra-lab/internal/model"
	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
)

var tracer = otel.Tracer("store")

// MySQLStore implements Store using a MySQL database.
type MySQLStore struct {
	db *sql.DB
}

// NewMySQLStore returns a new MySQLStore backed by the given connection pool.
func NewMySQLStore(db *sql.DB) *MySQLStore {
	return &MySQLStore{db: db}
}

func (s *MySQLStore) log(ctx context.Context) *slog.Logger {
	return middleware.LoggerFrom(ctx)
}

// CreateAccount inserts a new account. Returns the existing account with ErrDuplicate if the document number is already taken.
func (s *MySQLStore) CreateAccount(ctx context.Context, documentNumber string) (model.Account, error) {
	ctx, span := tracer.Start(ctx, "store.CreateAccount")
	defer span.End()

	result, err := s.db.ExecContext(ctx,
		"INSERT INTO accounts (document_number) VALUES (?)", documentNumber)
	if err != nil {
		if isDuplicateKey(err) {
			var account model.Account
			qErr := s.db.QueryRowContext(ctx,
				"SELECT account_id, document_number FROM accounts WHERE document_number = ?", documentNumber,
			).Scan(&account.AccountID, &account.DocumentNumber)
			if qErr != nil {
				s.log(ctx).Error("failed to fetch existing account after duplicate", "error", qErr)
				return model.Account{}, qErr
			}
			return account, ErrDuplicate
		}
		s.log(ctx).Error("failed to insert account", "error", err)
		return model.Account{}, err
	}

	id, err := result.LastInsertId()
	if err != nil {
		s.log(ctx).Error("failed to get last insert id for account", "error", err)
		return model.Account{}, err
	}

	return model.Account{
		AccountID:      id,
		DocumentNumber: documentNumber,
	}, nil
}

// isDuplicateKey checks for MySQL error 1062 (duplicate entry).
func isDuplicateKey(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	return false
}

// GetAccount retrieves an account by ID. Returns ErrNotFound if it doesn't exist.
func (s *MySQLStore) GetAccount(ctx context.Context, id int64) (model.Account, error) {
	ctx, span := tracer.Start(ctx, "store.GetAccount")
	defer span.End()
	span.SetAttributes(attribute.Int64("account_id", id))

	var account model.Account
	err := s.db.QueryRowContext(ctx,
		"SELECT account_id, document_number, balance, status FROM accounts WHERE account_id = ?", id,
	).Scan(&account.AccountID, &account.DocumentNumber, &account.Balance, &account.Status)

	if err == sql.ErrNoRows {
		return model.Account{}, ErrNotFound
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		s.log(ctx).Error("failed to get account", "account_id", id, "error", err)
	}
	return account, err
}

// DeleteAccount soft-deletes an account by setting status to inactive. Returns ErrNotFound if it doesn't exist.
func (s *MySQLStore) DeleteAccount(ctx context.Context, id int64) error {
	ctx, span := tracer.Start(ctx, "store.DeleteAccount")
	defer span.End()
	span.SetAttributes(attribute.Int64("account_id", id))

	result, err := s.db.ExecContext(ctx,
		"UPDATE accounts SET status = ? WHERE account_id = ?", model.AccountStatusInactive, id)
	if err != nil {
		s.log(ctx).Error("failed to delete account", "account_id", id, "error", err)
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
		s.log(ctx).Error("failed to get rows affected for delete", "account_id", id, "error", err)
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// PatchAccount updates an account's document number. Returns ErrNotFound if it doesn't exist,
// ErrDuplicate if the document number is already taken by another account.
func (s *MySQLStore) PatchAccount(ctx context.Context, id int64, documentNumber string) (model.Account, error) {
	ctx, span := tracer.Start(ctx, "store.PatchAccount")
	defer span.End()
	span.SetAttributes(attribute.Int64("account_id", id))

	if _, err := s.GetAccount(ctx, id); err != nil {
		return model.Account{}, err
	}

	_, err := s.db.ExecContext(ctx,
		"UPDATE accounts SET document_number = ? WHERE account_id = ?", documentNumber, id)
	if err != nil {
		if isDuplicateKey(err) {
			return model.Account{}, ErrDuplicate
		}
		s.log(ctx).Error("failed to patch account", "account_id", id, "error", err)
		return model.Account{}, err
	}

	return s.GetAccount(ctx, id)
}

// PurgeDeletedAccounts hard-deletes soft-deleted accounts that have no transaction history.
// Accounts with transactions are left alone since the FOREIGN KEY would reject the delete anyway.
func (s *MySQLStore) PurgeDeletedAccounts(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`DELETE a FROM accounts a
		 LEFT JOIN transactions t ON t.account_id = a.account_id
		 WHERE a.status = ? AND t.transaction_id IS NULL`,
		model.AccountStatusInactive)
	if err != nil {
		s.log(ctx).Error("failed to purge deleted accounts", "error", err)
		return 0, err
	}
	return result.RowsAffected()
}

func (s *MySQLStore) AccountStatement(ctx context.Context, accountID int64, limit int, offset int) ([]model.StatementTransaction, int, error) {
	ctx, span := tracer.Start(ctx, "store.AccountStatement")
	defer span.End()
	span.SetAttributes(attribute.Int64("account_id", accountID))

	var total int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID,
	).Scan(&total)
	if err != nil {
		s.log(ctx).Error("failed to count transactions for statement", "account_id", accountID, "error", err)
		return nil, 0, err
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT transaction_id, operation_type_id, amount, event_date,
		        SUM(amount) OVER (ORDER BY event_date ASC, transaction_id ASC) AS running_balance
		 FROM transactions
		 WHERE account_id = ?
		 ORDER BY event_date DESC, transaction_id DESC
		 LIMIT ? OFFSET ?`,
		accountID, limit, offset)
	if err != nil {
		s.log(ctx).Error("failed to query statement", "account_id", accountID, "error", err)
		return nil, 0, err
	}
	defer rows.Close()

	var transactions []model.StatementTransaction
	for rows.Next() {
		var t model.StatementTransaction
		if err := rows.Scan(&t.TransactionID, &t.OperationTypeID, &t.Amount, &t.EventDate, &t.RunningBalance); err != nil {
			s.log(ctx).Error("failed to scan statement row", "account_id", accountID, "error", err)
			return nil, 0, err
		}
		transactions = append(transactions, t)
	}
	if err := rows.Err(); err != nil {
		s.log(ctx).Error("statement rows iteration error", "account_id", accountID, "error", err)
		return nil, 0, err
	}

	return transactions, total, nil
}

// CreateTransaction inserts a transaction and re-queries it to capture the server-generated event_date.
func (s *MySQLStore) CreateTransaction(ctx context.Context, accountID int64, operationTypeID int, amount decimal.Decimal, idempotencyKey string) (model.Transaction, error) {
	ctx, span := tracer.Start(ctx, "store.CreateTransaction")
	defer span.End()
	span.SetAttributes(
		attribute.Int64("account_id", accountID),
		attribute.Int("operation_type_id", operationTypeID),
		attribute.String("amount", amount.String()),
		attribute.String("idempotency_key", idempotencyKey),
	)

	dbTX, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.log(ctx).Error("failed to begin transaction", "account_id", accountID, "error", err)
		return model.Transaction{}, err
	}

	defer dbTX.Rollback()

	var currentBalance decimal.Decimal
	err = dbTX.QueryRowContext(ctx,
		"SELECT balance from accounts where account_id = ? for UPDATE", accountID,
	).Scan(&currentBalance)
	if err != nil {
		s.log(ctx).Error("failed to lock account for transaction", "account_id", accountID, "error", err)
		return model.Transaction{}, err
	}

	var existing model.Transaction
	err = dbTX.QueryRowContext(ctx,
		"SELECT transaction_id, account_id, idempotency_key, operation_type_id, amount, event_date FROM transactions WHERE idempotency_key = ?", idempotencyKey,
	).Scan(&existing.TransactionID, &existing.AccountID, &existing.IdempotencyKey, &existing.OperationTypeID, &existing.Amount, &existing.EventDate)
	if err == nil {
		s.log(ctx).Info("duplicate transaction request, returning existing result", "idempotency_key", idempotencyKey)
		if err := dbTX.Commit(); err != nil {
			s.log(ctx).Error("failed to commit idempotent transaction lookup", "account_id", accountID, "error", err)
			return model.Transaction{}, err
		}
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		s.log(ctx).Error("failed to check idempotency for transaction", "idempotency_key", idempotencyKey, "error", err)
		return model.Transaction{}, err
	}

	newBalance := currentBalance.Add(amount)
	if newBalance.IsNegative() {
		return model.Transaction{}, ErrInsufficientBalance
	}

	_, err = dbTX.ExecContext(ctx,
		"UPDATE accounts SET balance = ? where account_id = ?", newBalance.StringFixed(2), accountID)
	if err != nil {
		s.log(ctx).Error("failed to update balance", "account_id", accountID, "error", err)
		return model.Transaction{}, err
	}

	result, err := dbTX.ExecContext(ctx,
		"INSERT INTO transactions (account_id, idempotency_key, operation_type_id, amount) VALUES (?, ?, ?, ?)",
		accountID, idempotencyKey, operationTypeID, amount.StringFixed(2))
	if err != nil {
		s.log(ctx).Error("failed to insert transaction", "account_id", accountID, "error", err)
		return model.Transaction{}, err
	}

	id, err := result.LastInsertId()
	if err != nil {
		s.log(ctx).Error("failed to get last insert id for transaction", "account_id", accountID, "error", err)
		return model.Transaction{}, err
	}

	var tx model.Transaction
	err = dbTX.QueryRowContext(ctx,
		"SELECT transaction_id, account_id, idempotency_key, operation_type_id, amount, event_date FROM transactions WHERE transaction_id = ?", id,
	).Scan(&tx.TransactionID, &tx.AccountID, &tx.IdempotencyKey, &tx.OperationTypeID, &tx.Amount, &tx.EventDate)
	if err != nil {
		s.log(ctx).Error("failed to re-query transaction after insert", "transaction_id", id, "error", err)
		return model.Transaction{}, err
	}

	if err := dbTX.Commit(); err != nil {
		s.log(ctx).Error("failed to commit transaction", "account_id", accountID, "error", err)
		return model.Transaction{}, err
	}

	return tx, nil
}

func (s *MySQLStore) Transfer(ctx context.Context, fromAccountID int64, toAccountID int64, amount decimal.Decimal, transferID string) ([]model.Transaction, error) {
	ctx, span := tracer.Start(ctx, "store.Transfer")
	defer span.End()
	span.SetAttributes(
		attribute.Int64("from_account_id", fromAccountID),
		attribute.Int64("to_account_id", toAccountID),
		attribute.String("amount", amount.String()),
		attribute.String("transfer_id", transferID),
	)

	dbTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		s.log(ctx).Error("failed to begin transfer transaction", "from_account_id", fromAccountID, "to_account_id", toAccountID, "error", err)
		return nil, err
	}

	defer dbTx.Rollback()

	var firstID, secondID int64
	var tx1 model.Account
	var tx2 model.Account

	if fromAccountID > toAccountID {
		firstID, secondID = toAccountID, fromAccountID
	} else {
		firstID, secondID = fromAccountID, toAccountID
	}

	err = dbTx.QueryRowContext(ctx,
		"SELECT balance from accounts where account_id = ? for update", firstID,
	).Scan(&tx1.Balance)
	if err != nil {
		s.log(ctx).Error("failed to lock first account for transfer", "account_id", firstID, "error", err)
		return nil, err
	}

	err = dbTx.QueryRowContext(ctx,
		"SELECT balance from accounts where account_id = ? for update", secondID,
	).Scan(&tx2.Balance)
	if err != nil {
		s.log(ctx).Error("failed to lock second account for transfer", "account_id", secondID, "error", err)
		return nil, err
	}

	rows, err := dbTx.QueryContext(ctx,
		"SELECT transaction_id, account_id, transfer_id, operation_type_id, amount, event_date from transactions where transfer_id = ?", transferID)
	if err != nil {
		s.log(ctx).Error("failed to check idempotency for transfer", "transfer_id", transferID, "error", err)
		return nil, err
	}
	defer rows.Close()

	var existingTransactions []model.Transaction
	for rows.Next() {
		var t model.Transaction
		if err := rows.Scan(&t.TransactionID, &t.AccountID, &t.TransferID, &t.OperationTypeID, &t.Amount, &t.EventDate); err != nil {
			s.log(ctx).Error("failed to scan existing transfer rows", "transfer_id", transferID, "error", err)
			return nil, err
		}
		existingTransactions = append(existingTransactions, model.Transaction{
			TransactionID:   t.TransactionID,
			AccountID:       t.AccountID,
			TransferID:      transferID,
			OperationTypeID: t.OperationTypeID,
			Amount:          t.Amount,
			EventDate:       t.EventDate,
		})
	}
	if len(existingTransactions) > 0 {
		s.log(ctx).Info("duplicate transfer request, returning existing result", "transfer_id", transferID)
		return existingTransactions, nil
	}

	var fromAccountCurBalance, toAccountCurBalance decimal.Decimal
	if firstID == fromAccountID {
		fromAccountCurBalance = tx1.Balance
		toAccountCurBalance = tx2.Balance
	} else {
		fromAccountCurBalance = tx2.Balance
		toAccountCurBalance = tx1.Balance
	}

	if fromAccountCurBalance.LessThan(amount) {
		return nil, ErrInsufficientBalance
	}

	fromAccountNewBalance := fromAccountCurBalance.Sub(amount)
	toAccountNewBalance := toAccountCurBalance.Add(amount)

	_, err = dbTx.ExecContext(ctx,
		"UPDATE accounts set balance = ? where account_id = ?", fromAccountNewBalance.StringFixed(2), fromAccountID)
	if err != nil {
		s.log(ctx).Error("failed to update from account balance", "from_account_id", fromAccountID, "error", err)
		return nil, err
	}

	_, err = dbTx.ExecContext(ctx,
		"UPDATE accounts set balance = ? where account_id = ?", toAccountNewBalance.StringFixed(2), toAccountID)
	if err != nil {
		s.log(ctx).Error("failed to update to account balance", "to_account_id", toAccountID, "error", err)
		return nil, err
	}

	now := time.Now()

	fromResult, err := dbTx.ExecContext(ctx,
		"INSERT INTO transactions (account_id, transfer_id, operation_type_id, amount, event_date) VALUES (?, ?, ?, ?, ?)",
		fromAccountID, transferID, model.OperationTransferOut, amount.Neg(), now)
	if err != nil {
		s.log(ctx).Error("failed to insert debit transaction for transfer", "from_account_id", fromAccountID, "error", err)
		return nil, err
	}

	toResult, err := dbTx.ExecContext(ctx,
		"INSERT INTO transactions (account_id, transfer_id, operation_type_id, amount, event_date) VALUES (?, ?, ?, ?, ?)",
		toAccountID, transferID, model.OperationTransferIn, amount.Abs(), now)
	if err != nil {
		s.log(ctx).Error("failed to insert credit transaction for transfer", "to_account_id", toAccountID, "error", err)
		return nil, err
	}

	if err = dbTx.Commit(); err != nil {
		s.log(ctx).Error("failed to commit transfer", "from_account_id", fromAccountID, "to_account_id", toAccountID, "error", err)
		return nil, err
	}

	fromID, err := fromResult.LastInsertId()
	if err != nil {
		s.log(ctx).Error("failed to get last insert id for debit transaction", "error", err)
		return nil, err
	}

	toID, err := toResult.LastInsertId()
	if err != nil {
		s.log(ctx).Error("failed to get last insert id for credit transaction", "error", err)
		return nil, err
	}

	return []model.Transaction{
		{
			TransactionID:   fromID,
			AccountID:       fromAccountID,
			TransferID:      transferID,
			OperationTypeID: model.OperationTransferOut,
			Amount:          amount.Neg(),
			EventDate:       now,
		},
		{
			TransactionID:   toID,
			AccountID:       toAccountID,
			TransferID:      transferID,
			OperationTypeID: model.OperationTransferIn,
			Amount:          amount.Abs(),
			EventDate:       now,
		},
	}, nil
}
