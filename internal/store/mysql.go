package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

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
		"SELECT account_id, document_number, balance, status FROM accounts WHERE account_id = ?", id,
	).Scan(&account.AccountID, &account.DocumentNumber, &account.Balance, &account.Status)

	// Map sql.ErrNoRows to our sentinel so the handler can return 404
	if err == sql.ErrNoRows {
		return model.Account{}, ErrNotFound
	}
	return account, err
}

// DeleteAccount soft-deletes an account by setting status to inactive. Returns ErrNotFound if it doesn't exist.
func (s *MySQLStore) DeleteAccount(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx,
		"UPDATE accounts SET status = ? WHERE account_id = ?", model.AccountStatusInactive, id)
	if err != nil {
		return err
	}

	rows, err := result.RowsAffected()
	if err != nil {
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
	if _, err := s.GetAccount(ctx, id); err != nil {
		return model.Account{}, err
	}

	_, err := s.db.ExecContext(ctx,
		"UPDATE accounts SET document_number = ? WHERE account_id = ?", documentNumber, id)
	if err != nil {
		if isDuplicateKey(err) {
			return model.Account{}, ErrDuplicate
		}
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
		return 0, err
	}
	return result.RowsAffected()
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

func (s *MySQLStore) Transfer(ctx context.Context, fromAccountID int64, toAccountID int64, amount decimal.Decimal, transferID string) ([]model.Transaction, error) {
	//being txn
	dbTx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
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

	//Deterministic locking
	//lock first row
	err = dbTx.QueryRowContext(ctx,
		"SELECT balance from accounts where account_id = ? for update", firstID,
	).Scan(&tx1.Balance)

	if err != nil {
		return nil, err
	}

	//lock 2nd row
	err = dbTx.QueryRowContext(ctx,
		"SELECT balance from accounts where account_id = ? for update", secondID,
	).Scan(&tx2.Balance)

	if err != nil {
		return nil, err
	}

	//check for idempotency - safe here because both accounts are locked,
	//so a concurrent request for the same transfer_id has either already
	//committed (and is now visible) or is blocked waiting on these locks
	rows, err := dbTx.QueryContext(ctx,
		"SELECT transaction_id, account_id, transfer_id, operation_type_id, amount, event_date from transactions where transfer_id = ?", transferID)

	if err != nil {
		return nil, err
	}

	defer rows.Close()

	var existingTransactions []model.Transaction
	for rows.Next() {
		var t model.Transaction
		if err := rows.Scan(&t.TransactionID, &t.AccountID, &t.TransferID, &t.OperationTypeID, &t.Amount, &t.EventDate); err != nil {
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
		return existingTransactions, nil
	}

	//validate from account balance
	var fromAccountCurBalance, toAccountCurBalance decimal.Decimal

	if firstID == fromAccountID {
		fromAccountCurBalance = tx1.Balance
		toAccountCurBalance = tx2.Balance
	} else {
		fromAccountCurBalance = tx2.Balance
		toAccountCurBalance = tx1.Balance
	}

	fromAccountNewBalance := fromAccountCurBalance.Sub(amount)
	toAccountNewBalance := toAccountCurBalance.Add(amount)
	if fromAccountCurBalance.LessThan(amount) {
		return nil, ErrInsufficientBalance
	}

	//update from account balance
	_, err = dbTx.ExecContext(ctx,
		"UPDATE accounts set balance = ? where account_id = ?", fromAccountNewBalance.StringFixed(2), fromAccountID,
	)

	if err != nil {
		return nil, err
	}

	//update to account balance
	_, err = dbTx.ExecContext(ctx,
		"UPDATE accounts set balance = ? where account_id = ?", toAccountNewBalance.StringFixed(2), toAccountID,
	)

	if err != nil {
		return nil, err
	}

	//create an entry in transaction table for from account
	now := time.Now()

	fromResult, err := dbTx.ExecContext(ctx,
		"INSERT INTO transactions (account_id, transfer_id, operation_type_id, amount, event_date) VALUES (?, ?, ?, ?, ?)",
		fromAccountID, transferID, model.OperationTransferOut, amount.Neg(), now,
	)

	if err != nil {
		return nil, err
	}

	//create an entry in transaction table for to account
	toResult, err := dbTx.ExecContext(ctx,
		"INSERT INTO transactions (account_id, transfer_id, operation_type_id, amount, event_date) VALUES (?, ?, ?, ?, ?)",
		toAccountID, transferID, model.OperationTransferIn, amount.Abs(), now,
	)

	if err != nil {
		return nil, err
	}

	err = dbTx.Commit()
	if err != nil {
		return nil, err
	}

	//prepare result
	var result []model.Transaction

	fromID, err := fromResult.LastInsertId()
	if err != nil {
		return nil, err
	}

	toID, err := toResult.LastInsertId()
	if err != nil {
		return nil, err
	}

	result = append(result, model.Transaction{
		TransactionID:   fromID,
		AccountID:       fromAccountID,
		TransferID:      transferID,
		OperationTypeID: model.OperationTransferOut,
		Amount:          amount.Neg(),
		EventDate:       now,
	})

	result = append(result, model.Transaction{
		TransactionID:   toID,
		AccountID:       toAccountID,
		TransferID:      transferID,
		OperationTypeID: model.OperationTransferIn,
		Amount:          amount.Abs(),
		EventDate:       now,
	})

	return result, nil
}
