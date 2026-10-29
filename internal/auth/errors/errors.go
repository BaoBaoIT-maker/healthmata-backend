package errors

import (
	"errors"
	"net/http"
)

var (
	// Sentinel errors for authentication domain logic
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrAccountDisabled    = errors.New("account disabled")
)

const (
	// Standard error messages complying with HM-SCR-02 anti-enumeration policy
	MsgInvalidCredentials = "Unable to log in. Check your details or try again."
	MsgAccountDisabled    = "This account has been disabled. Please contact support."
	MsgInternalError      = "An unexpected error occurred. Please try again."
)

// ErrorCode represents standardized domain error codes for the authentication module.
type ErrorCode string

const (
	// Base Error Codes
	AUTH_INTERNAL_ERROR   ErrorCode = "AUTH_INTERNAL_ERROR"
	AUTH_BAD_REQUEST      ErrorCode = "AUTH_BAD_REQUEST"
	AUTH_UNAUTHORIZED     ErrorCode = "AUTH_UNAUTHORIZED"
	AUTH_FORBIDDEN        ErrorCode = "AUTH_FORBIDDEN"
	AUTH_VALIDATION_ERROR ErrorCode = "AUTH_VALIDATION_ERROR"

	// HM-SCR-02 Normalized Error Codes
	INVALID_CREDENTIALS     ErrorCode = "INVALID_CREDENTIALS"
	ACCOUNT_DISABLED        ErrorCode = "ACCOUNT_DISABLED"
	RATE_LIMITED            ErrorCode = "RATE_LIMITED"
	INVALID_PROVIDER_TOKEN  ErrorCode = "INVALID_PROVIDER_TOKEN"
	EMAIL_MISSING           ErrorCode = "EMAIL_MISSING"
	ACCOUNT_LINK_REQUIRED   ErrorCode = "ACCOUNT_LINK_REQUIRED"
	PROVIDER_ALREADY_LINKED ErrorCode = "PROVIDER_ALREADY_LINKED"
	EMAIL_CONFLICT          ErrorCode = "EMAIL_CONFLICT"
	SESSION_EXPIRED         ErrorCode = "SESSION_EXPIRED"
	SESSION_REVOKED         ErrorCode = "SESSION_REVOKED"
	NETWORK_UNAVAILABLE     ErrorCode = "NETWORK_UNAVAILABLE"
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_INTERNAL_ERROR:   http.StatusInternalServerError,
	AUTH_BAD_REQUEST:      http.StatusBadRequest,
	AUTH_UNAUTHORIZED:     http.StatusUnauthorized,
	AUTH_FORBIDDEN:        http.StatusForbidden,
	AUTH_VALIDATION_ERROR: http.StatusBadRequest,

	INVALID_CREDENTIALS:     http.StatusUnauthorized,
	ACCOUNT_DISABLED:        http.StatusForbidden,
	RATE_LIMITED:            http.StatusTooManyRequests,
	INVALID_PROVIDER_TOKEN:  http.StatusUnauthorized,
	EMAIL_MISSING:           http.StatusUnprocessableEntity,
	ACCOUNT_LINK_REQUIRED:   http.StatusConflict,
	PROVIDER_ALREADY_LINKED: http.StatusConflict,
	EMAIL_CONFLICT:          http.StatusConflict,
	SESSION_EXPIRED:         http.StatusUnauthorized,
	SESSION_REVOKED:         http.StatusUnauthorized,
	NETWORK_UNAVAILABLE:     http.StatusServiceUnavailable,
}

// HTTPStatus maps an ErrorCode to its standard HTTP status code.
func (c ErrorCode) HTTPStatus() int {
	if status, ok := errorHTTPStatusMap[c]; ok {
		return status
	}
	return http.StatusInternalServerError
}
