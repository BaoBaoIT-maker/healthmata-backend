package payout

import (
	"errors"
	"net/http"
)

type ErrorCode string

const (
	VALIDATION_FAILED              ErrorCode = "VALIDATION_FAILED"
	FORBIDDEN                      ErrorCode = "FORBIDDEN"
	SEPARATION_OF_DUTIES_VIOLATION ErrorCode = "SEPARATION_OF_DUTIES_VIOLATION"
	NOT_FOUND                      ErrorCode = "NOT_FOUND"
	CONFLICT                       ErrorCode = "CONFLICT"
	PAYABLE_ON_HOLD                ErrorCode = "PAYABLE_ON_HOLD"
	PAYEE_NOT_VERIFIED             ErrorCode = "PAYEE_NOT_VERIFIED"
	INVALID_STATE                  ErrorCode = "INVALID_STATE"
	INTERNAL_ERROR                 ErrorCode = "INTERNAL_ERROR"

	MsgInternalError = "internal server error"
)

type AppError struct {
	Code    ErrorCode
	Message string
	Status  int
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func NewError(code ErrorCode, message string, status int) *AppError {
	return &AppError{Code: code, Message: message, Status: status}
}

func FromError(err error) (ErrorCode, int) {
	if err == nil {
		return "", http.StatusOK
	}
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Code, appErr.Status
	}
	return INTERNAL_ERROR, http.StatusInternalServerError
}
