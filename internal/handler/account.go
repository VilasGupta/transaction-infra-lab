package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/VilasGupta/transaction-infra-lab/internal/middleware"
	"github.com/VilasGupta/transaction-infra-lab/internal/model"
	"github.com/VilasGupta/transaction-infra-lab/internal/store"
)

// Handler holds dependencies for HTTP handlers.
type Handler struct {
	store store.Store
}

// New creates a Handler with the given store.
func New(s store.Store) *Handler {
	return &Handler{store: s}
}

// CreateAccount creates a new account.
// @Summary Create account
// @Description Create a new cardholder account with a document number. Returns the existing account with 200 if the document number already exists (idempotent).
// @Tags accounts
// @Accept json
// @Produce json
// @Param request body model.CreateAccountRequest true "Account creation payload"
// @Success 200 {object} model.Account "Account already exists"
// @Success 201 {object} model.Account "Account created"
// @Failure 400 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/accounts [post]
func (h *Handler) CreateAccount(c *gin.Context) {
	log := middleware.LoggerFrom(c.Request.Context())

	var req model.CreateAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Warn("invalid request body", "error", err)
		respondError(c, http.StatusBadRequest, CodeInvalidBody, "invalid request body")
		return
	}

	if req.DocumentNumber == "" {
		log.Warn("missing document_number")
		respondError(c, http.StatusBadRequest, CodeDocumentNumberRequired, "document_number is required")
		return
	}

	account, err := h.store.CreateAccount(c.Request.Context(), req.DocumentNumber)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			respondJSON(c, http.StatusOK, account)
			return
		}
		log.Error("failed to create account", "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "failed to create account")
		return
	}

	respondJSON(c, http.StatusCreated, account)
}

// GetAccount retrieves an account by ID.
// @Summary Get account
// @Description Retrieve account details by account ID
// @Tags accounts
// @Produce json
// @Param accountId path int true "Account ID"
// @Success 200 {object} model.Account
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/accounts/{accountId} [get]
func (h *Handler) GetAccount(c *gin.Context) {
	log := middleware.LoggerFrom(c.Request.Context())

	id, err := strconv.ParseInt(c.Param("accountId"), 10, 64)
	if err != nil {
		log.Warn("invalid account_id param", "param", c.Param("accountId"))
		respondError(c, http.StatusBadRequest, CodeInvalidAccountID, "invalid account id")
		return
	}

	account, err := h.store.GetAccount(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			log.Warn("account not found", "account_id", id)
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		log.Error("failed to get account", "account_id", id, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	respondJSON(c, http.StatusOK, account)
}

// DeleteAccount soft-deletes an account by ID.
// @Summary Delete account
// @Description Soft-delete an account by ID (marks it inactive; does not remove transaction history)
// @Tags accounts
// @Param accountId path int true "Account ID"
// @Success 204 "Account deleted"
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/accounts/{accountId} [delete]
func (h *Handler) DeleteAccount(c *gin.Context) {
	log := middleware.LoggerFrom(c.Request.Context())

	id, err := strconv.ParseInt(c.Param("accountId"), 10, 64)
	if err != nil {
		log.Warn("invalid account_id param", "param", c.Param("accountId"))
		respondError(c, http.StatusBadRequest, CodeInvalidAccountID, "invalid account id")
		return
	}

	if err := h.store.DeleteAccount(c.Request.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			log.Warn("account not found for delete", "account_id", id)
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		log.Error("failed to delete account", "account_id", id, "error", err)
		respondError(c, http.StatusInternalServerError, CodeFailedToDeleteAccount, "failed to delete account")
		return
	}

	c.Status(http.StatusNoContent)
}

// PatchAccount updates an account's document number.
// @Summary Update account
// @Description Update an account's document number
// @Tags accounts
// @Accept json
// @Produce json
// @Param accountId path int true "Account ID"
// @Param request body model.PatchAccountRequest true "Account update payload"
// @Success 200 {object} model.Account
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/accounts/{accountId} [patch]
func (h *Handler) PatchAccount(c *gin.Context) {
	log := middleware.LoggerFrom(c.Request.Context())

	id, err := strconv.ParseInt(c.Param("accountId"), 10, 64)
	if err != nil {
		log.Warn("invalid account_id param", "param", c.Param("accountId"))
		respondError(c, http.StatusBadRequest, CodeInvalidAccountID, "invalid account id")
		return
	}

	var req model.PatchAccountRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		log.Warn("invalid request body", "error", err)
		respondError(c, http.StatusBadRequest, CodeInvalidBody, "invalid request body")
		return
	}

	if req.DocumentNumber == nil || *req.DocumentNumber == "" {
		log.Warn("missing document_number", "account_id", id)
		respondError(c, http.StatusBadRequest, CodeDocumentNumberRequired, "document_number is required")
		return
	}

	account, err := h.store.PatchAccount(c.Request.Context(), id, *req.DocumentNumber)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			log.Warn("account not found for patch", "account_id", id)
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		if errors.Is(err, store.ErrDuplicate) {
			log.Warn("document_number already in use", "account_id", id)
			respondError(c, http.StatusConflict, CodeDocumentNumberInUse, "document_number already in use")
			return
		}
		log.Error("failed to patch account", "account_id", id, "error", err)
		respondError(c, http.StatusInternalServerError, CodeFailedToUpdateAccount, "failed to update account")
		return
	}

	respondJSON(c, http.StatusOK, account)
}

// AccountStatement retrieves an account statement by ID.
// @Summary Get account statement
// @Description Retrieve account statement by account ID
// @Tags accounts
// @Produce json
// @Param accountId path int true "Account ID"
// @Param limit query int false "Number of transactions per page" default(10)
// @Param offset query int false "Number of transactions to skip" default(0)
// @Success 200 {object} model.StatementResponse
// @Failure 400 {object} errorResponse
// @Failure 404 {object} errorResponse
// @Failure 500 {object} errorResponse
// @Router /api/v1/accounts/{accountId}/statement [get]
func (h *Handler) AccountStatement(c *gin.Context) {
	log := middleware.LoggerFrom(c.Request.Context())

	id, err := strconv.ParseInt(c.Param("accountId"), 10, 64)
	if err != nil {
		log.Warn("invalid account_id param", "param", c.Param("accountId"))
		respondError(c, http.StatusBadRequest, CodeInvalidAccountID, "invalid account id")
		return
	}

	limit, err := strconv.Atoi(c.Query("limit"))
	if err != nil || limit <= 0 {
		limit = 10
	}

	if limit > 100 {
		log.Warn("limit exceeds maximum", "account_id", id, "limit", limit)
		respondError(c, http.StatusBadRequest, CodeLimitExceeded, "limit upto 100 only")
		return
	}

	offset, err := strconv.Atoi(c.Query("offset"))
	if err != nil || offset < 0 {
		offset = 0
	}

	account, err := h.store.GetAccount(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			log.Warn("account not found for statement", "account_id", id)
			respondError(c, http.StatusNotFound, CodeAccountNotFound, "account not found")
			return
		}
		log.Error("failed to get account for statement", "account_id", id, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "internal server error")
		return
	}

	transactions, total, err := h.store.AccountStatement(c.Request.Context(), id, limit, offset)
	if err != nil {
		log.Error("failed to fetch statement", "account_id", id, "error", err)
		respondError(c, http.StatusInternalServerError, CodeInternalError, "failed to fetch statement")
		return
	}

	respondJSON(c, http.StatusOK, model.StatementResponse{
		AccountID:    account.AccountID,
		Balance:      account.Balance,
		Transactions: transactions,
		Pagination: model.Pagination{
			Limit:  limit,
			Offset: offset,
			Total:  total,
		},
	})
}
