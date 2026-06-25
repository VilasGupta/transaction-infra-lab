package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/VilasGupta/transaction-infra-lab/internal/model"
	"github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
)

// MySQLStore implements Store using a MySQL database.
type MySQLStore struct {
	db *sql.DB
}

// NewMySQLStore returns a new MySQLStore backed by the given connection pool.
func NewMySQLStore(db *sql.DB) *MySQLStore {
	return &MySQLStore{db: db}
}

// CreateAccount inserts a new account. Returns the existing account with ErrDuplicate if the document number is already taken.
func (s *MySQLStore) CreateAccount(ctx context.Context, documentNumber string) (model.Account, error) {
	result, err := s.db.ExecContext(ctx,
		"INSERT INTO accounts (document_number) VALUES (?)", documentNumber)
	if err != nil {
		// Duplicate document_number — fetch and return the existing account for idempotency
		if isDuplicateKey(err) {
			var account model.Account
			qErr := s.db.QueryRowContext(ctx,
				"SELECT account_id, document_number FROM accounts WHERE document_number = ?", documentNumber,
			).Scan(&account.AccountID, &account.DocumentNumber)
			if qErr != nil {
				return model.Account{}, qErr
			}
			return account, ErrDuplicate
		}
		return model.Account{}, err
	}

	id, err := result.LastInsertId()
	if err != nil {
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
	var account model.Account
	err := s.db.QueryRowContext(ctx,
		"SELECT account_id, document_number, balance FROM accounts WHERE account_id = ?", id,
	).Scan(&account.AccountID, &account.DocumentNumber, &account.Balance)

	// Map sql.ErrNoRows to our sentinel so the handler can return 404
	if err == sql.ErrNoRows {
		return model.Account{}, ErrNotFound
	}
	return account, err
}

func (s *MySQLStore) AccountStatement(ctx context.Context, accountID int64, limit int, offset int) ([]model.StatementTransaction, int, error) {
	var total int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID,
	).Scan(&total)
	if err != nil {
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
		return nil, 0, err
	}
	defer rows.Close()

	var transactions []model.StatementTransaction
	for rows.Next() {
		var t model.StatementTransaction
		if err := rows.Scan(&t.TransactionID, &t.OperationTypeID, &t.Amount, &t.EventDate, &t.RunningBalance); err != nil {
			return nil, 0, err
		}
		transactions = append(transactions, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	return transactions, total, nil
}

// CreateTransaction inserts a transaction and re-queries it to capture the server-generated event_date.
func (s *MySQLStore) CreateTransaction(ctx context.Context, accountID int64, operationTypeID int, amount decimal.Decimal) (model.Transaction, error) {
	dbTX, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Transaction{}, err
	}

	defer dbTX.Rollback()

	var currentBalance decimal.Decimal

	err = dbTX.QueryRowContext(ctx,
		"SELECT balance from accounts where account_id = ? for UPDATE", accountID,
	).Scan(&currentBalance)

	if err != nil {
		return model.Transaction{}, err
	}

	newBalance := currentBalance.Add(amount)

	if newBalance.IsNegative() {
		return model.Transaction{}, ErrInsufficientBalance
	}

	_, err = dbTX.ExecContext(ctx,
		"UPDATE accounts SET balance = ? where account_id = ?", newBalance.StringFixed(2), accountID)

	if err != nil {
		return model.Transaction{}, err
	}

	// Insert with StringFixed(2) to match the DECIMAL(15,2) column precision
	result, err := dbTX.ExecContext(ctx,
		"INSERT INTO transactions (account_id, operation_type_id, amount) VALUES (?, ?, ?)",
		accountID, operationTypeID, amount.StringFixed(2))
	if err != nil {
		return model.Transaction{}, err
	}

	id, err := result.LastInsertId()
	if err != nil {
		return model.Transaction{}, err
	}

	// Re-query to get the server-generated event_date (DEFAULT CURRENT_TIMESTAMP)
	var tx model.Transaction
	err = dbTX.QueryRowContext(ctx,
		"SELECT transaction_id, account_id, operation_type_id, amount, event_date FROM transactions WHERE transaction_id = ?", id,
	).Scan(&tx.TransactionID, &tx.AccountID, &tx.OperationTypeID, &tx.Amount, &tx.EventDate)

	if err != nil {
		return model.Transaction{}, err
	}

	if err := dbTX.Commit(); err != nil {
		return model.Transaction{}, err
	}

	return tx, err
}
