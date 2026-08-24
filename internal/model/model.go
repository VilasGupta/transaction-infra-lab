package model

import (
	"fmt"
	"time"

	"github.com/shopspring/decimal"
)

const (
	OperationNormalPurchase      = 1
	OperationPurchaseInstallment = 2
	OperationWithdrawal          = 3
	OperationCreditVoucher       = 4
	OperationTransferIn          = 5
	OperationTransferOut         = 6
)

const (
	AccountStatusInactive = 0
	AccountStatusActive   = 1
)

type Account struct {
	AccountID      int64           `json:"account_id"`
	DocumentNumber string          `json:"document_number"`
	Balance        decimal.Decimal `json:"balance"`
	Status         int             `json:"status"`
}

type Transaction struct {
	TransactionID   int64           `json:"transaction_id"`
	AccountID       int64           `json:"account_id"`
	TransferID      string          `json:"transfer_id"`
	IdempotencyKey  string          `json:"idempotency_key"`
	OperationTypeID int             `json:"operation_type_id"`
	Amount          decimal.Decimal `json:"amount"`
	EventDate       time.Time       `json:"event_date"`
}

type StatementTransaction struct {
	TransactionID   int64           `json:"transaction_id"`
	OperationTypeID int             `json:"operation_type_id"`
	Amount          decimal.Decimal `json:"amount"`
	EventDate       time.Time       `json:"event_date"`
	RunningBalance  decimal.Decimal `json:"running_balance"`
}

type StatementResponse struct {
	AccountID    int64                  `json:"account_id"`
	Balance      decimal.Decimal        `json:"balance"`
	Transactions []StatementTransaction `json:"transactions"`
	Pagination   Pagination             `json:"pagination"`
}

type Pagination struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
	Total  int `json:"total"`
}

type CreateAccountRequest struct {
	DocumentNumber string `json:"document_number"`
}

type PatchAccountRequest struct {
	DocumentNumber *string `json:"document_number"`
}

type CreateTransactionRequest struct {
	AccountID       int64           `json:"account_id"`
	OperationTypeID int             `json:"operation_type_id"`
	Amount          decimal.Decimal `json:"amount"`
}

type TransferRequest struct {
	FromAccountID int64           `json:"from_account_id"`
	ToAccountID   int64           `json:"to_account_id"`
	Amount        decimal.Decimal `json:"amount"`
}

// operationTypeSigns maps each operation type to its sign multiplier: purchases and withdrawals are negative, credit vouchers are positive.
var operationTypeSigns = map[int]decimal.Decimal{
	OperationNormalPurchase:      decimal.NewFromInt(-1),
	OperationPurchaseInstallment: decimal.NewFromInt(-1),
	OperationWithdrawal:          decimal.NewFromInt(-1),
	OperationCreditVoucher:       decimal.NewFromInt(1),
	OperationTransferIn:          decimal.NewFromInt(1),
	OperationTransferOut:         decimal.NewFromInt(-1),
}

// ApplySign forces the correct sign on amount based on operation type. Always uses the absolute value of amount to prevent double-negation.
func ApplySign(operationTypeID int, amount decimal.Decimal) (decimal.Decimal, error) {
	sign, ok := operationTypeSigns[operationTypeID]
	if !ok {
		return decimal.Zero, fmt.Errorf("invalid operation_type_id: %d", operationTypeID)
	}
	return sign.Mul(amount.Abs()), nil
}
