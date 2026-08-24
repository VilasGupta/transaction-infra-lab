package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/VilasGupta/transaction-infra-lab/internal/model"
	"github.com/VilasGupta/transaction-infra-lab/internal/store"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type mockStore struct {
	createAccountFn     func(ctx context.Context, docNum string) (model.Account, error)
	getAccountFn        func(ctx context.Context, id int64) (model.Account, error)
	deleteAccountFn     func(ctx context.Context, id int64) error
	patchAccountFn      func(ctx context.Context, id int64, documentNumber string) (model.Account, error)
	createTransactionFn func(ctx context.Context, accountID int64, opTypeID int, amount decimal.Decimal, idempotencyKey string) (model.Transaction, error)
	transferFn          func(ctx context.Context, fromAccountID int64, toAccountID int64, amount decimal.Decimal, transferID string) ([]model.Transaction, error)
	accountStatementFn  func(ctx context.Context, accountID int64, limit int, offset int) ([]model.StatementTransaction, int, error)
}

func (m *mockStore) CreateAccount(ctx context.Context, docNum string) (model.Account, error) {
	return m.createAccountFn(ctx, docNum)
}

func (m *mockStore) GetAccount(ctx context.Context, id int64) (model.Account, error) {
	return m.getAccountFn(ctx, id)
}

func (m *mockStore) DeleteAccount(ctx context.Context, id int64) error {
	return m.deleteAccountFn(ctx, id)
}

func (m *mockStore) PatchAccount(ctx context.Context, id int64, documentNumber string) (model.Account, error) {
	return m.patchAccountFn(ctx, id, documentNumber)
}

func (m *mockStore) CreateTransaction(ctx context.Context, accountID int64, opTypeID int, amount decimal.Decimal, idempotencyKey string) (model.Transaction, error) {
	return m.createTransactionFn(ctx, accountID, opTypeID, amount, idempotencyKey)
}

func (m *mockStore) AccountStatement(ctx context.Context, accountID int64, limit int, offset int) ([]model.StatementTransaction, int, error) {
	return m.accountStatementFn(ctx, accountID, limit, offset)
}

func (m *mockStore) Transfer(ctx context.Context, fromAccountID int64, toAccountID int64, amount decimal.Decimal, transferID string) ([]model.Transaction, error) {
	return m.transferFn(ctx, fromAccountID, toAccountID, amount, transferID)
}

// PurgeDeletedAccounts is not exercised by any handler; it exists only to satisfy store.Store.
func (m *mockStore) PurgeDeletedAccounts(ctx context.Context) (int64, error) {
	return 0, nil
}

func setupRouter(h *Handler) *gin.Engine {
	r := gin.New()
	r.POST("/accounts", h.CreateAccount)
	r.GET("/accounts/:accountId", h.GetAccount)
	r.DELETE("/accounts/:accountId", h.DeleteAccount)
	r.PATCH("/accounts/:accountId", h.PatchAccount)
	r.GET("/accounts/:accountId/statement", h.AccountStatement)
	r.POST("/transactions", h.CreateTransaction)
	r.POST("/transfer", h.Transfer)
	return r
}

func TestCreateAccount(t *testing.T) {
	tests := []struct {
		name        string
		body        string
		mockFn      func(ctx context.Context, docNum string) (model.Account, error)
		wantStatus  int
		wantAccount *model.Account
		wantCode    string
		wantErrMsg  string
	}{
		{
			name: "success",
			body: `{"document_number": "12345678900"}`,
			mockFn: func(_ context.Context, docNum string) (model.Account, error) {
				return model.Account{AccountID: 1, DocumentNumber: docNum}, nil
			},
			wantStatus:  http.StatusCreated,
			wantAccount: &model.Account{AccountID: 1, DocumentNumber: "12345678900", Balance: decimal.NewFromInt(0)},
		},
		{
			name:       "missing document_number",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeDocumentNumberRequired,
			wantErrMsg: "document_number is required",
		},
		{
			name:       "invalid json",
			body:       `{invalid}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeInvalidBody,
			wantErrMsg: "invalid request body",
		},
		{
			name: "duplicate document_number returns existing account",
			body: `{"document_number": "12345678900"}`,
			mockFn: func(_ context.Context, _ string) (model.Account, error) {
				return model.Account{AccountID: 1, DocumentNumber: "12345678900"}, store.ErrDuplicate
			},
			wantStatus:  http.StatusOK,
			wantAccount: &model.Account{AccountID: 1, DocumentNumber: "12345678900", Balance: decimal.NewFromInt(0)},
		},
		{
			name: "store error",
			body: `{"document_number": "12345678900"}`,
			mockFn: func(_ context.Context, _ string) (model.Account, error) {
				return model.Account{}, assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   CodeInternalError,
			wantErrMsg: "failed to create account",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ms := &mockStore{createAccountFn: tt.mockFn}
			if ms.createAccountFn == nil {
				ms.createAccountFn = func(_ context.Context, _ string) (model.Account, error) {
					return model.Account{}, nil
				}
			}

			h := New(ms)
			router := setupRouter(h)

			req := httptest.NewRequest(http.MethodPost, "/accounts", bytes.NewBufferString(tt.body))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			if tt.wantAccount != nil {
				var got model.Account
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, *tt.wantAccount, got)
			}

			if tt.wantErrMsg != "" {
				var got errorResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, tt.wantErrMsg, got.Message)
				assert.Equal(t, tt.wantCode, got.Code)
			}
		})
	}
}

func TestTransfer(t *testing.T) {
	uuid := "uuid_123"
	now := time.Date(2026, 6, 26, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		body           string
		idempotencyKey string
		getAccFn       func(ctx context.Context, id int64) (model.Account, error)
		transferFn     func(ctx context.Context, fromID int64, toID int64, amount decimal.Decimal, transferID string) ([]model.Transaction, error)
		wantStatus     int
		wantCode       string
		wantErrMsg     string
	}{
		{
			name:           "success",
			body:           `{"from_account_id": 1, "to_account_id": 2, "amount": 100}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			transferFn: func(_ context.Context, _ int64, _ int64, _ decimal.Decimal, _ string) ([]model.Transaction, error) {
				return []model.Transaction{
					{TransactionID: 1, AccountID: 1, TransferID: uuid, OperationTypeID: 6, Amount: decimal.NewFromInt(-100), EventDate: now},
					{TransactionID: 2, AccountID: 2, TransferID: uuid, OperationTypeID: 5, Amount: decimal.NewFromInt(100), EventDate: now},
				}, nil
			},
			wantStatus: http.StatusOK,
		},
		{
			name:           "missing idempotency key",
			body:           `{"from_account_id": 1, "to_account_id": 2, "amount": 100}`,
			idempotencyKey: "",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeIdempotencyKeyRequired,
			wantErrMsg:     "idempotency key is required",
		},
		{
			name:           "invalid json",
			body:           `{bad}`,
			idempotencyKey: "uuid_456",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeInvalidBody,
			wantErrMsg:     "invalid request body",
		},
		{
			name:           "missing account ids",
			body:           `{"amount": 100}`,
			idempotencyKey: "uuid_456",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeAccountIDsRequired,
			wantErrMsg:     "account ids are required",
		},
		{
			name:           "zero amount",
			body:           `{"from_account_id": 1, "to_account_id": 2, "amount": 0}`,
			idempotencyKey: "uuid_456",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeAmountInvalid,
			wantErrMsg:     "amount must be greater than zero",
		},
		{
			name:           "same account",
			body:           `{"from_account_id": 1, "to_account_id": 1, "amount": 100}`,
			idempotencyKey: "uuid_456",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeSameAccountTransfer,
			wantErrMsg:     "cannot send to your own account",
		},
		{
			name:           "from account not found",
			body:           `{"from_account_id": 999, "to_account_id": 2, "amount": 100}`,
			idempotencyKey: "uuid_456",
			getAccFn: func(_ context.Context, id int64) (model.Account, error) {
				if id == 999 {
					return model.Account{}, store.ErrNotFound
				}
				return model.Account{AccountID: id, Status: model.AccountStatusActive}, nil
			},
			wantStatus: http.StatusNotFound,
			wantCode:   CodeAccountNotFound,
			wantErrMsg: "account not found",
		},
		{
			name:           "to account not found",
			body:           `{"from_account_id": 1, "to_account_id": 999, "amount": 100}`,
			idempotencyKey: "uuid_456",
			getAccFn: func(_ context.Context, id int64) (model.Account, error) {
				if id == 999 {
					return model.Account{}, store.ErrNotFound
				}
				return model.Account{AccountID: id, Status: model.AccountStatusActive}, nil
			},
			wantStatus: http.StatusNotFound,
			wantCode:   CodeAccountNotFound,
			wantErrMsg: "account not found",
		},
		{
			name:           "insufficient balance",
			body:           `{"from_account_id": 1, "to_account_id": 2, "amount": 10000}`,
			idempotencyKey: "uuid_456",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			transferFn: func(_ context.Context, _ int64, _ int64, _ decimal.Decimal, _ string) ([]model.Transaction, error) {
				return nil, store.ErrInsufficientBalance
			},
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   CodeInsufficientBalance,
			wantErrMsg: "insufficient balance",
		},
		{
			name:           "store transfer error",
			body:           `{"from_account_id": 1, "to_account_id": 2, "amount": 100}`,
			idempotencyKey: "uuid_456",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			transferFn: func(_ context.Context, _ int64, _ int64, _ decimal.Decimal, _ string) ([]model.Transaction, error) {
				return nil, assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   CodeInternalError,
			wantErrMsg: "failed to create transfer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ms := &mockStore{
				getAccountFn: tt.getAccFn,
				transferFn:   tt.transferFn,
			}
			if ms.getAccountFn == nil {
				ms.getAccountFn = func(_ context.Context, _ int64) (model.Account, error) {
					return model.Account{Status: model.AccountStatusActive}, nil
				}
			}
			if ms.transferFn == nil {
				ms.transferFn = func(_ context.Context, _ int64, _ int64, _ decimal.Decimal, _ string) ([]model.Transaction, error) {
					return nil, nil
				}
			}

			h := New(ms)
			router := setupRouter(h)

			req := httptest.NewRequest(http.MethodPost, "/transfer", bytes.NewBufferString(tt.body))
			if tt.idempotencyKey != "" {
				req.Header.Set("Idempotency-Key", tt.idempotencyKey)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			if tt.wantErrMsg != "" {
				var got errorResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, tt.wantErrMsg, got.Message)
				assert.Equal(t, tt.wantCode, got.Code)
			}
		})
	}
}

func TestGetAccount(t *testing.T) {
	tests := []struct {
		name        string
		accountID   string
		mockFn      func(ctx context.Context, id int64) (model.Account, error)
		wantStatus  int
		wantAccount *model.Account
		wantCode    string
		wantErrMsg  string
	}{
		{
			name:      "success",
			accountID: "1",
			mockFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, DocumentNumber: "12345678900"}, nil
			},
			wantStatus:  http.StatusOK,
			wantAccount: &model.Account{AccountID: 1, DocumentNumber: "12345678900", Balance: decimal.NewFromInt(0)},
		},
		{
			name:      "not found",
			accountID: "999",
			mockFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{}, store.ErrNotFound
			},
			wantStatus: http.StatusNotFound,
			wantCode:   CodeAccountNotFound,
			wantErrMsg: "account not found",
		},
		{
			name:       "invalid id",
			accountID:  "abc",
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeInvalidAccountID,
			wantErrMsg: "invalid account id",
		},
		{
			name:      "store error",
			accountID: "1",
			mockFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{}, assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   CodeInternalError,
			wantErrMsg: "internal server error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ms := &mockStore{getAccountFn: tt.mockFn}
			if ms.getAccountFn == nil {
				ms.getAccountFn = func(_ context.Context, _ int64) (model.Account, error) {
					return model.Account{}, nil
				}
			}

			h := New(ms)
			router := setupRouter(h)

			req := httptest.NewRequest(http.MethodGet, "/accounts/"+tt.accountID, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			if tt.wantAccount != nil {
				var got model.Account
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, *tt.wantAccount, got)
			}

			if tt.wantErrMsg != "" {
				var got errorResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, tt.wantErrMsg, got.Message)
				assert.Equal(t, tt.wantCode, got.Code)
			}
		})
	}
}

func TestGetAccountStatement(t *testing.T) {
	fixedTime := time.Date(2026, 6, 24, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name              string
		url               string
		getAccFn          func(ctx context.Context, id int64) (model.Account, error)
		getAccStatementFn func(ctx context.Context, accountID int64, limit int, offset int) ([]model.StatementTransaction, int, error)
		wantStatus        int
		wantResponse      *model.StatementResponse
		wantCode          string
		wantErrMsg        string
	}{
		{
			name: "success",
			url:  "/accounts/1/statement?limit=10&offset=0",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, DocumentNumber: "12345678900", Balance: decimal.NewFromInt(100)}, nil
			},
			getAccStatementFn: func(_ context.Context, _ int64, _ int, _ int) ([]model.StatementTransaction, int, error) {
				return []model.StatementTransaction{
					{TransactionID: 1, OperationTypeID: 4, Amount: decimal.NewFromInt(100), EventDate: fixedTime, RunningBalance: decimal.NewFromInt(100)},
				}, 1, nil
			},
			wantStatus: http.StatusOK,
			wantResponse: &model.StatementResponse{
				AccountID: 1,
				Balance:   decimal.NewFromInt(100),
				Transactions: []model.StatementTransaction{
					{TransactionID: 1, OperationTypeID: 4, Amount: decimal.NewFromInt(100), EventDate: fixedTime, RunningBalance: decimal.NewFromInt(100)},
				},
				Pagination: model.Pagination{Limit: 10, Offset: 0, Total: 1},
			},
		},
		{
			name: "empty transactions",
			url:  "/accounts/1/statement",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, DocumentNumber: "12345678900", Balance: decimal.NewFromInt(0)}, nil
			},
			getAccStatementFn: func(_ context.Context, _ int64, _ int, _ int) ([]model.StatementTransaction, int, error) {
				return []model.StatementTransaction{}, 0, nil
			},
			wantStatus: http.StatusOK,
			wantResponse: &model.StatementResponse{
				AccountID:    1,
				Balance:      decimal.NewFromInt(0),
				Transactions: []model.StatementTransaction{},
				Pagination:   model.Pagination{Limit: 10, Offset: 0, Total: 0},
			},
		},
		{
			name: "account not found",
			url:  "/accounts/999/statement",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{}, store.ErrNotFound
			},
			wantStatus: http.StatusNotFound,
			wantCode:   CodeAccountNotFound,
			wantErrMsg: "account not found",
		},
		{
			name:       "invalid account id",
			url:        "/accounts/abc/statement",
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeInvalidAccountID,
			wantErrMsg: "invalid account id",
		},
		{
			name:       "limit exceeds max",
			url:        "/accounts/1/statement?limit=999",
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeLimitExceeded,
			wantErrMsg: "limit upto 100 only",
		},
		{
			name: "store statement error",
			url:  "/accounts/1/statement",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1}, nil
			},
			getAccStatementFn: func(_ context.Context, _ int64, _ int, _ int) ([]model.StatementTransaction, int, error) {
				return nil, 0, assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   CodeInternalError,
			wantErrMsg: "failed to fetch statement",
		},
		{
			name: "defaults limit and offset when not provided",
			url:  "/accounts/1/statement",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Balance: decimal.NewFromInt(0)}, nil
			},
			getAccStatementFn: func(_ context.Context, _ int64, _ int, _ int) ([]model.StatementTransaction, int, error) {
				return []model.StatementTransaction{}, 0, nil
			},
			wantStatus: http.StatusOK,
			wantResponse: &model.StatementResponse{
				AccountID:    1,
				Balance:      decimal.NewFromInt(0),
				Transactions: []model.StatementTransaction{},
				Pagination:   model.Pagination{Limit: 10, Offset: 0, Total: 0},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ms := &mockStore{
				getAccountFn:       tt.getAccFn,
				accountStatementFn: tt.getAccStatementFn,
			}
			if ms.getAccountFn == nil {
				ms.getAccountFn = func(_ context.Context, _ int64) (model.Account, error) {
					return model.Account{}, nil
				}
			}
			if ms.accountStatementFn == nil {
				ms.accountStatementFn = func(_ context.Context, _ int64, _ int, _ int) ([]model.StatementTransaction, int, error) {
					return []model.StatementTransaction{}, 0, nil
				}
			}

			h := New(ms)
			router := setupRouter(h)

			req := httptest.NewRequest(http.MethodGet, tt.url, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			if tt.wantResponse != nil {
				var got model.StatementResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, *tt.wantResponse, got)
			}

			if tt.wantErrMsg != "" {
				var got errorResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, tt.wantErrMsg, got.Message)
				assert.Equal(t, tt.wantCode, got.Code)
			}
		})
	}
}

func TestCreateTransaction(t *testing.T) {
	fixedTime := time.Date(2020, 1, 1, 10, 32, 7, 0, time.UTC)

	tests := []struct {
		name           string
		body           string
		idempotencyKey string
		getAccFn       func(ctx context.Context, id int64) (model.Account, error)
		createTxFn     func(ctx context.Context, accountID int64, opTypeID int, amount decimal.Decimal, idempotencyKey string) (model.Transaction, error)
		wantStatus     int
		wantAmount     *decimal.Decimal
		wantCode       string
		wantErrMsg     string
	}{
		{
			name:           "credit voucher stores positive amount",
			body:           `{"account_id": 1, "operation_type_id": 4, "amount": 123.45}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			createTxFn: func(_ context.Context, _ int64, _ int, amount decimal.Decimal, _ string) (model.Transaction, error) {
				return model.Transaction{
					TransactionID: 1, AccountID: 1, OperationTypeID: 4,
					Amount: amount, EventDate: fixedTime,
				}, nil
			},
			wantStatus: http.StatusCreated,
			wantAmount: decPtr(decimal.NewFromFloat(123.45)),
		},
		{
			name:           "normal purchase stores negative amount",
			body:           `{"account_id": 1, "operation_type_id": 1, "amount": 50.0}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			createTxFn: func(_ context.Context, _ int64, _ int, amount decimal.Decimal, _ string) (model.Transaction, error) {
				return model.Transaction{
					TransactionID: 1, AccountID: 1, OperationTypeID: 1,
					Amount: amount, EventDate: fixedTime,
				}, nil
			},
			wantStatus: http.StatusCreated,
			wantAmount: decPtr(decimal.NewFromFloat(-50.0)),
		},
		{
			name:           "purchase with installments stores negative amount",
			body:           `{"account_id": 1, "operation_type_id": 2, "amount": 23.5}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			createTxFn: func(_ context.Context, _ int64, _ int, amount decimal.Decimal, _ string) (model.Transaction, error) {
				return model.Transaction{
					TransactionID: 1, AccountID: 1, OperationTypeID: 2,
					Amount: amount, EventDate: fixedTime,
				}, nil
			},
			wantStatus: http.StatusCreated,
			wantAmount: decPtr(decimal.NewFromFloat(-23.5)),
		},
		{
			name:           "withdrawal stores negative amount",
			body:           `{"account_id": 1, "operation_type_id": 3, "amount": 18.7}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			createTxFn: func(_ context.Context, _ int64, _ int, amount decimal.Decimal, _ string) (model.Transaction, error) {
				return model.Transaction{
					TransactionID: 1, AccountID: 1, OperationTypeID: 3,
					Amount: amount, EventDate: fixedTime,
				}, nil
			},
			wantStatus: http.StatusCreated,
			wantAmount: decPtr(decimal.NewFromFloat(-18.7)),
		},
		{
			name:           "missing idempotency key",
			body:           `{"account_id": 1, "operation_type_id": 1, "amount": 10}`,
			idempotencyKey: "",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeIdempotencyKeyRequired,
			wantErrMsg:     "idempotency key is required",
		},
		{
			name:           "invalid json",
			body:           `{bad}`,
			idempotencyKey: "uuid_123",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeInvalidBody,
			wantErrMsg:     "invalid request body",
		},
		{
			name:           "missing account_id",
			body:           `{"operation_type_id": 1, "amount": 10}`,
			idempotencyKey: "uuid_123",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeAccountIDRequired,
			wantErrMsg:     "account_id is required",
		},
		{
			name:           "zero amount",
			body:           `{"account_id": 1, "operation_type_id": 1, "amount": 0}`,
			idempotencyKey: "uuid_123",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeAmountInvalid,
			wantErrMsg:     "amount must be greater than zero",
		},
		{
			name:           "negative amount",
			body:           `{"account_id": 1, "operation_type_id": 1, "amount": -10}`,
			idempotencyKey: "uuid_123",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeAmountInvalid,
			wantErrMsg:     "amount must be greater than zero",
		},
		{
			name:           "invalid operation type",
			body:           `{"account_id": 1, "operation_type_id": 99, "amount": 10}`,
			idempotencyKey: "uuid_123",
			wantStatus:     http.StatusBadRequest,
			wantCode:       CodeInvalidOperationType,
			wantErrMsg:     "invalid operation_type_id",
		},
		{
			name:           "account not found",
			body:           `{"account_id": 999, "operation_type_id": 1, "amount": 10}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{}, store.ErrNotFound
			},
			wantStatus: http.StatusNotFound,
			wantCode:   CodeAccountNotFound,
			wantErrMsg: "account not found",
		},
		{
			name:           "store create transaction error",
			body:           `{"account_id": 1, "operation_type_id": 1, "amount": 10}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			createTxFn: func(_ context.Context, _ int64, _ int, _ decimal.Decimal, _ string) (model.Transaction, error) {
				return model.Transaction{}, assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   CodeInternalError,
			wantErrMsg: "failed to create transaction",
		},
		{
			name:           "insufficient balance",
			body:           `{"account_id":1, "operation_type_id":1, "amount":1000}`,
			idempotencyKey: "uuid_123",
			getAccFn: func(_ context.Context, _ int64) (model.Account, error) {
				return model.Account{AccountID: 1, Status: model.AccountStatusActive}, nil
			},
			createTxFn: func(_ context.Context, _ int64, _ int, _ decimal.Decimal, _ string) (model.Transaction, error) {
				return model.Transaction{}, store.ErrInsufficientBalance
			},
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   CodeInsufficientBalance,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ms := &mockStore{
				getAccountFn:        tt.getAccFn,
				createTransactionFn: tt.createTxFn,
			}
			if ms.getAccountFn == nil {
				ms.getAccountFn = func(_ context.Context, _ int64) (model.Account, error) {
					return model.Account{}, nil
				}
			}
			if ms.createTransactionFn == nil {
				ms.createTransactionFn = func(_ context.Context, _ int64, _ int, _ decimal.Decimal, _ string) (model.Transaction, error) {
					return model.Transaction{}, nil
				}
			}

			h := New(ms)
			router := setupRouter(h)

			req := httptest.NewRequest(http.MethodPost, "/transactions", bytes.NewBufferString(tt.body))
			if tt.idempotencyKey != "" {
				req.Header.Set("Idempotency-Key", tt.idempotencyKey)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			if tt.wantAmount != nil {
				var got model.Transaction
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.True(t, tt.wantAmount.Equal(got.Amount), "expected amount %s, got %s", tt.wantAmount, got.Amount)
			}

			if tt.wantErrMsg != "" {
				var got errorResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, tt.wantErrMsg, got.Message)
				assert.Equal(t, tt.wantCode, got.Code)
			}
		})
	}
}

func TestDeleteAccount(t *testing.T) {
	tests := []struct {
		name       string
		accountID  string
		mockFn     func(ctx context.Context, id int64) error
		wantStatus int
		wantCode   string
		wantErrMsg string
	}{
		{
			name:      "success",
			accountID: "1",
			mockFn: func(_ context.Context, _ int64) error {
				return nil
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:      "not found",
			accountID: "999",
			mockFn: func(_ context.Context, _ int64) error {
				return store.ErrNotFound
			},
			wantStatus: http.StatusNotFound,
			wantCode:   CodeAccountNotFound,
			wantErrMsg: "account not found",
		},
		{
			name:       "invalid id",
			accountID:  "abc",
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeInvalidAccountID,
			wantErrMsg: "invalid account id",
		},
		{
			name:      "store error",
			accountID: "1",
			mockFn: func(_ context.Context, _ int64) error {
				return assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   CodeFailedToDeleteAccount,
			wantErrMsg: "failed to delete account",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ms := &mockStore{deleteAccountFn: tt.mockFn}
			if ms.deleteAccountFn == nil {
				ms.deleteAccountFn = func(_ context.Context, _ int64) error {
					return nil
				}
			}

			h := New(ms)
			router := setupRouter(h)

			req := httptest.NewRequest(http.MethodDelete, "/accounts/"+tt.accountID, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			if tt.wantErrMsg != "" {
				var got errorResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, tt.wantErrMsg, got.Message)
				assert.Equal(t, tt.wantCode, got.Code)
			}
		})
	}
}

func TestPatchAccount(t *testing.T) {
	tests := []struct {
		name        string
		accountID   string
		body        string
		mockFn      func(ctx context.Context, id int64, documentNumber string) (model.Account, error)
		wantStatus  int
		wantAccount *model.Account
		wantCode    string
		wantErrMsg  string
	}{
		{
			name:      "success",
			accountID: "1",
			body:      `{"document_number": "98765432100"}`,
			mockFn: func(_ context.Context, id int64, documentNumber string) (model.Account, error) {
				return model.Account{AccountID: id, DocumentNumber: documentNumber, Status: model.AccountStatusActive}, nil
			},
			wantStatus:  http.StatusOK,
			wantAccount: &model.Account{AccountID: 1, DocumentNumber: "98765432100", Balance: decimal.NewFromInt(0), Status: model.AccountStatusActive},
		},
		{
			name:       "invalid id",
			accountID:  "abc",
			body:       `{"document_number": "98765432100"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeInvalidAccountID,
			wantErrMsg: "invalid account id",
		},
		{
			name:       "invalid json",
			accountID:  "1",
			body:       `{bad}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeInvalidBody,
			wantErrMsg: "invalid request body",
		},
		{
			name:       "missing document_number",
			accountID:  "1",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeDocumentNumberRequired,
			wantErrMsg: "document_number is required",
		},
		{
			name:       "empty document_number",
			accountID:  "1",
			body:       `{"document_number": ""}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   CodeDocumentNumberRequired,
			wantErrMsg: "document_number is required",
		},
		{
			name:      "not found",
			accountID: "999",
			body:      `{"document_number": "98765432100"}`,
			mockFn: func(_ context.Context, _ int64, _ string) (model.Account, error) {
				return model.Account{}, store.ErrNotFound
			},
			wantStatus: http.StatusNotFound,
			wantCode:   CodeAccountNotFound,
			wantErrMsg: "account not found",
		},
		{
			name:      "duplicate document_number",
			accountID: "1",
			body:      `{"document_number": "98765432100"}`,
			mockFn: func(_ context.Context, _ int64, _ string) (model.Account, error) {
				return model.Account{}, store.ErrDuplicate
			},
			wantStatus: http.StatusConflict,
			wantCode:   CodeDocumentNumberInUse,
			wantErrMsg: "document_number already in use",
		},
		{
			name:      "store error",
			accountID: "1",
			body:      `{"document_number": "98765432100"}`,
			mockFn: func(_ context.Context, _ int64, _ string) (model.Account, error) {
				return model.Account{}, assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   CodeFailedToUpdateAccount,
			wantErrMsg: "failed to update account",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ms := &mockStore{patchAccountFn: tt.mockFn}
			if ms.patchAccountFn == nil {
				ms.patchAccountFn = func(_ context.Context, _ int64, _ string) (model.Account, error) {
					return model.Account{}, nil
				}
			}

			h := New(ms)
			router := setupRouter(h)

			req := httptest.NewRequest(http.MethodPatch, "/accounts/"+tt.accountID, bytes.NewBufferString(tt.body))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			assert.Equal(t, tt.wantStatus, rec.Code)

			if tt.wantAccount != nil {
				var got model.Account
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, *tt.wantAccount, got)
			}

			if tt.wantErrMsg != "" {
				var got errorResponse
				require.NoError(t, json.NewDecoder(rec.Body).Decode(&got))
				assert.Equal(t, tt.wantErrMsg, got.Message)
				assert.Equal(t, tt.wantCode, got.Code)
			}
		})
	}
}

func decPtr(d decimal.Decimal) *decimal.Decimal {
	return &d
}
