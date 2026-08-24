package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/VilasGupta/transaction-infra-lab/internal/middleware"
	"github.com/VilasGupta/transaction-infra-lab/internal/model"
	"github.com/VilasGupta/transaction-infra-lab/internal/store"
)

// CreateTransaction creates a new transaction.
// @Summary Create transaction
// @Description Create a financial transaction for an account. Amount must be positive; the service applies the correct sign based on operation type (1: Normal Purchase, 2: Purchase with installments, 3: Withdrawal, 4: Credit Voucher).
// @Tags transactions
// @Accept json
// @Produce json
// @Param request body model.CreateTransactionRequest true "Transaction creation payload"
// @Param Idempotency-Key header string true "Idempotency Key for the request"
// @Success 201 {object} model.Transaction
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/transactions [post]
func (h *Handler) CreateTransaction(c *gin.Context) {
	log := middleware.LoggerFrom(c.Request.Context())

	idempotencyKey := c.GetHeader("Idempotency-Key")
	if idempotencyKey == "" {
		log.Warn("missing idempotency key")
		respondError(c, http.StatusBadRequest, CodeIdempotencyKeyRequired, "idempotency key is required")
		return
	}

	var req model.CreateTransactionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Warn("invalid request body", "error", err)
		respondError(c, http.StatusBadRequest, CodeInvalidBody, "invalid request body")
		return
	}

	if req.AccountID <= 0 {
		log.Warn("missing account_id")
		respondError(c, http.StatusBadRequest, CodeAccountIDRequired, "account_id is required")
		return
	}

	if req.Amount.LessThanOrEqual(decimal.Zero) {
		log.Warn("invalid amount", "account_id", req.AccountID, "amount", req.Amount)
		respondError(c, http.StatusBadRequest, CodeAmountInvalid, "amount must be greater than zero")
		return
	}

	signedAmount, err := model.ApplySign(req.OperationTypeID, req.Amount)
	if err != nil {
		log.Warn("invalid operation_type_id", "account_id", req.AccountID, "operation_type_id", req.OperationTypeID)
		respondError(c, http.StatusBadRequest, CodeInvalidOperationType, "invalid operation_type_id")
		return
	}

	account, err := h.store.GetAccount(c.Request.Context(), req.AccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			log.Warn("account not found", "account_id", req.AccountID)
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		log.Error("failed to get account", "account_id", req.AccountID, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	//inactive account status
	if account.Status == model.AccountStatusInactive {
		log.Warn("transaction attempted on deleted account", "account_id", req.AccountID)
		respondError(c, http.StatusConflict, CodeAccountDeleted, "account is deleted")
		return
	}

	tx, err := h.store.CreateTransaction(c.Request.Context(), req.AccountID, req.OperationTypeID, signedAmount, idempotencyKey)
	if err != nil {
		if errors.Is(err, store.ErrInsufficientBalance) {
			log.Warn("insufficient balance", "account_id", req.AccountID, "amount", signedAmount)
			respondError(c, http.StatusUnprocessableEntity, CodeInsufficientBalance, "insufficient balance")
			return
		}
		log.Error("failed to create transaction", "account_id", req.AccountID, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "failed to create transaction")
		return
	}

	respondJSON(c, http.StatusCreated, tx)
}

// Transfer sends money from one account to another.
// @Summary Transfer
// @Description Create a transfer request between 2 accounts with a positive amount
// @Tags transactions
// @Accept json
// @Produce json
// @Param request body model.TransferRequest true "Transfer creation payload"
// @Param Idempotency-Key header string true "Idempotency Key for the request"
// @Success 200 {object} []model.Transaction
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/transfer [post]
func (h *Handler) Transfer(c *gin.Context) {
	log := middleware.LoggerFrom(c.Request.Context())

	idempotencyKey := c.GetHeader("Idempotency-Key")
	if idempotencyKey == "" {
		log.Warn("missing idempotency key")
		respondError(c, http.StatusBadRequest, CodeIdempotencyKeyRequired, "idempotency key is required")
		return
	}

	var req model.TransferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Warn("invalid request body", "error", err)
		respondError(c, http.StatusBadRequest, CodeInvalidBody, "invalid request body")
		return
	}

	if req.FromAccountID <= 0 || req.ToAccountID <= 0 {
		log.Warn("missing account ids", "from_account_id", req.FromAccountID, "to_account_id", req.ToAccountID)
		respondError(c, http.StatusBadRequest, CodeAccountIDsRequired, "account ids are required")
		return
	}

	if req.Amount.LessThanOrEqual(decimal.Zero) {
		log.Warn("invalid amount", "amount", req.Amount)
		respondError(c, http.StatusBadRequest, CodeAmountInvalid, "amount must be greater than zero")
		return
	}

	if req.FromAccountID == req.ToAccountID {
		log.Warn("same account transfer attempted", "account_id", req.FromAccountID)
		respondError(c, http.StatusBadRequest, CodeSameAccountTransfer, "cannot send to your own account")
		return
	}

	fromAccount, err := h.store.GetAccount(c.Request.Context(), req.FromAccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			log.Warn("from account not found", "from_account_id", req.FromAccountID)
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		log.Error("failed to get from account", "from_account_id", req.FromAccountID, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	if fromAccount.Status == model.AccountStatusInactive {
		log.Warn("transfer attempted from deleted account", "from_account_id", req.FromAccountID)
		respondError(c, http.StatusConflict, CodeAccountDeleted, "account is deleted")
		return
	}

	toAccount, err := h.store.GetAccount(c.Request.Context(), req.ToAccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			log.Warn("to account not found", "to_account_id", req.ToAccountID)
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		log.Error("failed to get to account", "to_account_id", req.ToAccountID, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	if toAccount.Status == model.AccountStatusInactive {
		log.Warn("transfer attempted to deleted account", "to_account_id", req.ToAccountID)
		respondError(c, http.StatusConflict, CodeAccountDeleted, "account is deleted")
		return
	}

	tx, err := h.store.Transfer(c.Request.Context(), req.FromAccountID, req.ToAccountID, req.Amount, idempotencyKey)
	if err != nil {
		if errors.Is(err, store.ErrInsufficientBalance) {
			log.Warn("insufficient balance for transfer", "from_account_id", req.FromAccountID, "amount", req.Amount)
			respondError(c, http.StatusUnprocessableEntity, CodeInsufficientBalance, "insufficient balance")
			return
		}
		log.Error("failed to create transfer", "from_account_id", req.FromAccountID, "to_account_id", req.ToAccountID, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "failed to create transfer")
		return
	}

	respondJSON(c, http.StatusOK, tx)
}
