package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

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
// @Router /accounts [post]
func (h *Handler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	// Decode and validate request body
	var req model.CreateAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.DocumentNumber == "" {
		respondError(w, http.StatusBadRequest, "document_number is required")
		return
	}

	// Create account; if document_number already exists, return the existing one (idempotent)
	account, err := h.store.CreateAccount(r.Context(), req.DocumentNumber)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			respondJSON(w, http.StatusOK, account)
			return
		}
		respondError(w, http.StatusInternalServerError, "failed to create account")
		return
	}

	respondJSON(w, http.StatusCreated, account)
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
// @Router /accounts/{accountId} [get]
func (h *Handler) GetAccount(w http.ResponseWriter, r *http.Request) {
	// Parse account ID from URL path
	idStr := r.PathValue("accountId")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid account id")
		return
	}

	// Fetch account from store
	account, err := h.store.GetAccount(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			respondError(w, http.StatusNotFound, "account not found")
			return
		}
		respondError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	respondJSON(w, http.StatusOK, account)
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
// @Router /accounts/{accountId} [delete]
func (h *Handler) DeleteAccount(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("accountId")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid account id")
		return
	}

	if err := h.store.DeleteAccount(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			respondError(w, http.StatusNotFound, "account not found")
			return
		}
		respondError(w, http.StatusInternalServerError, "failed to delete account")
		return
	}

	w.WriteHeader(http.StatusNoContent)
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
// @Router /accounts/{accountId} [patch]
func (h *Handler) PatchAccount(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("accountId")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid account id")
		return
	}

	var req model.PatchAccountRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		respondError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.DocumentNumber == nil || *req.DocumentNumber == "" {
		respondError(w, http.StatusBadRequest, "document_number is required")
		return
	}

	account, err := h.store.PatchAccount(r.Context(), id, *req.DocumentNumber)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			respondError(w, http.StatusNotFound, "account not found")
			return
		}
		if errors.Is(err, store.ErrDuplicate) {
			respondError(w, http.StatusConflict, "document_number already in use")
			return
		}
		respondError(w, http.StatusInternalServerError, "failed to update account")
		return
	}

	respondJSON(w, http.StatusOK, account)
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
// @Router /accounts/{accountId}/statement [get]
func (h *Handler) AccountStatement(w http.ResponseWriter, r *http.Request) {
	// Parse account ID from URL path
	idStr := r.PathValue("accountId")

	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		respondError(w, http.StatusBadRequest, "invalid account id")
		return
	}

	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit <= 0 {
		limit = 10
	}

	if limit > 100 {
		respondError(w, http.StatusBadRequest, "limit upto 100 only")
		return
	}

	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil || offset < 0 {
		offset = 0
	}

	// Fetch account from store
	account, err := h.store.GetAccount(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			respondError(w, http.StatusNotFound, "account not found")
			return
		}
		respondError(w, http.StatusInternalServerError, "internal server error")
		return
	}

	transaction, total, err := h.store.AccountStatement(r.Context(), id, limit, offset)
	if err != nil {
		respondError(w, http.StatusInternalServerError, "failed to fetch statement")
		return
	}

	response := model.StatementResponse{
		AccountID:    account.AccountID,
		Balance:      account.Balance,
		Transactions: transaction,
		Pagination: model.Pagination{
			Limit:  limit,
			Offset: offset,
			Total:  total,
		},
	}

	respondJSON(w, http.StatusOK, response)
}
