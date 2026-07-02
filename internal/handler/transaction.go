package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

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
// @Success 201 {object} model.Transaction
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/transactions [post]
func (h *Handler) CreateTransaction(c *gin.Context) {
	var req model.CreateTransactionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, CodeInvalidBody, "invalid request body")
		return
	}

	if req.AccountID <= 0 {
		respondError(c, http.StatusBadRequest, CodeAccountIDRequired, "account_id is required")
		return
	}

	if req.Amount.LessThanOrEqual(decimal.Zero) {
		respondError(c, http.StatusBadRequest, CodeAmountInvalid, "amount must be greater than zero")
		return
	}

	signedAmount, err := model.ApplySign(req.OperationTypeID, req.Amount)
	if err != nil {
		respondError(c, http.StatusBadRequest, CodeInvalidOperationType, "invalid operation_type_id")
		return
	}

	account, err := h.store.GetAccount(c.Request.Context(), req.AccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	if account.Status == model.AccountStatusInactive {
		respondError(c, http.StatusConflict, CodeAccountDeleted, "account is deleted")
		return
	}

	tx, err := h.store.CreateTransaction(c.Request.Context(), req.AccountID, req.OperationTypeID, signedAmount)
	if err != nil {
		if errors.Is(err, store.ErrInsufficientBalance) {
			respondError(c, http.StatusUnprocessableEntity, CodeInsufficientBalance, "insufficient balance")
			return
		}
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
	idempotencyKey := c.GetHeader("Idempotency-Key")
	if idempotencyKey == "" {
		respondError(c, http.StatusBadRequest, CodeIdempotencyKeyRequired, "idempotency key is required")
		return
	}

	var req model.TransferRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondError(c, http.StatusBadRequest, CodeInvalidBody, "invalid request body")
		return
	}

	if req.FromAccountID <= 0 || req.ToAccountID <= 0 {
		respondError(c, http.StatusBadRequest, CodeAccountIDsRequired, "account ids are required")
		return
	}

	if req.Amount.LessThanOrEqual(decimal.Zero) {
		respondError(c, http.StatusBadRequest, CodeAmountInvalid, "amount must be greater than zero")
		return
	}

	if req.FromAccountID == req.ToAccountID {
		respondError(c, http.StatusBadRequest, CodeSameAccountTransfer, "cannot send to your own account")
		return
	}

	fromAccount, err := h.store.GetAccount(c.Request.Context(), req.FromAccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	if fromAccount.Status == model.AccountStatusInactive {
		respondError(c, http.StatusConflict, CodeAccountDeleted, "account is deleted")
		return
	}

	toAccount, err := h.store.GetAccount(c.Request.Context(), req.ToAccountID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	if toAccount.Status == model.AccountStatusInactive {
		respondError(c, http.StatusConflict, CodeAccountDeleted, "account is deleted")
		return
	}

	tx, err := h.store.Transfer(c.Request.Context(), req.FromAccountID, req.ToAccountID, req.Amount, idempotencyKey)
	if err != nil {
		if errors.Is(err, store.ErrInsufficientBalance) {
			respondError(c, http.StatusUnprocessableEntity, CodeInsufficientBalance, "insufficient balance")
			return
		}
		respondError(c, http.StatusInternalServerError, CodeInternalError, "failed to create transfer")
		return
	}

	respondJSON(c, http.StatusOK, tx)
}
