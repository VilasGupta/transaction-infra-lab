package store

import (
	"context"
	"errors"

	"github.com/VilasGupta/transaction-infra-lab/internal/model"
	"github.com/shopspring/decimal"
)

var (
	ErrNotFound            = errors.New("not found")
	ErrDuplicate           = errors.New("duplicate")
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrAccountDeleted      = errors.New("account deleted")
)

// Store defines the persistence operations for accounts and transactions.
type Store interface {
	CreateAccount(ctx context.Context, documentNumber string) (model.Account, error)
	GetAccount(ctx context.Context, id int64) (model.Account, error)
	DeleteAccount(ctx context.Context, id int64) error
	PatchAccount(ctx context.Context, id int64, documentNumber string) (model.Account, error)
	Transfer(ctx context.Context, fromAccountID int64, toAccountID int64, amount decimal.Decimal, transferID string) ([]model.Transaction, error)
	CreateTransaction(ctx context.Context, accountID int64, operationTypeID int, amount decimal.Decimal, idempotencyKey string) (model.Transaction, error)
	AccountStatement(ctx context.Context, accountID int64, limit int, offset int) ([]model.StatementTransaction, int, error)
	PurgeDeletedAccounts(ctx context.Context) (int64, error)
}
