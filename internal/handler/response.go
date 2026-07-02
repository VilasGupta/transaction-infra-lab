package handler

import (
	"github.com/gin-gonic/gin"
)

// errorResponse is the standard JSON error body returned by all endpoints.
// Code is a machine-readable constant; Message is human-readable.
type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

const (
	CodeInvalidBody            = "INVALID_BODY"
	CodeInvalidAccountID       = "INVALID_ACCOUNT_ID"
	CodeDocumentNumberRequired = "DOCUMENT_NUMBER_REQUIRED"
	CodeAccountNotFound        = "ACCOUNT_NOT_FOUND"
	CodeDocumentNumberInUse    = "DOCUMENT_NUMBER_IN_USE"
	CodeAccountDeleted         = "ACCOUNT_DELETED"
	CodeInvalidOperationType   = "INVALID_OPERATION_TYPE"
	CodeAccountIDRequired      = "ACCOUNT_ID_REQUIRED"
	CodeAmountInvalid          = "AMOUNT_INVALID"
	CodeInsufficientBalance    = "INSUFFICIENT_BALANCE"
	CodeIdempotencyKeyRequired = "IDEMPOTENCY_KEY_REQUIRED"
	CodeAccountIDsRequired     = "ACCOUNT_IDS_REQUIRED"
	CodeSameAccountTransfer    = "SAME_ACCOUNT_TRANSFER"
	CodeInternalError          = "INTERNAL_ERROR"
	CodeLimitExceeded          = "LIMIT_EXCEEDED"
	CodeFailedToDeleteAccount  = "FAILED_TO_DELETE_ACCOUNT"
	CodeFailedToUpdateAccount  = "FAILED_TO_UPDATE_ACCOUNT"
)

func respondJSON(c *gin.Context, status int, data any) {
	c.JSON(status, data)
}

func respondError(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, errorResponse{Code: code, Message: message})
}
