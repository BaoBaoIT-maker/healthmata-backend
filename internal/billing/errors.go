package billing

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired         = errors.New("authentication required")
	ErrAccessDenied         = errors.New("access denied")
	ErrNotFound             = errors.New("billing resource not found")
	ErrValidationFailed     = errors.New("validation failed")
	ErrOfferChanged         = errors.New("offer price or version changed; reload catalog before checkout")
	ErrChannelNotConfigured = errors.New("billing channel is not configured on this server")
	ErrBindingConflict      = errors.New("subscription is already bound to a different account")
	ErrVersionConflict      = errors.New("resource version conflict")
	ErrOperationKeyReused   = errors.New("idempotency key reused with different payload")
	ErrInvalidReceipt       = errors.New("receipt or webhook signature verification failed")
	ErrResourceState        = errors.New("resource state does not allow this action")
	ErrInternalError        = errors.New("internal server error")
)

// ErrorCode is the canonical error code returned in JSON error envelopes for Flow 13.
type ErrorCode string

const (
	AUTH_REQUIRED           ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED           ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND      ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED       ErrorCode = "VALIDATION_FAILED"
	OFFER_CHANGED           ErrorCode = "OFFER_CHANGED"
	CHANNEL_NOT_CONFIGURED  ErrorCode = "CHANNEL_NOT_CONFIGURED"
	BINDING_CONFLICT        ErrorCode = "BINDING_CONFLICT"
	VERSION_CONFLICT        ErrorCode = "VERSION_CONFLICT"
	OPERATION_KEY_REUSED    ErrorCode = "OPERATION_KEY_REUSED"
	INVALID_RECEIPT         ErrorCode = "INVALID_RECEIPT"
	RESOURCE_STATE_CONFLICT ErrorCode = "RESOURCE_STATE_CONFLICT"
	INTERNAL_ERROR          ErrorCode = "INTERNAL_ERROR"

	MsgInternalError = "An unexpected server error occurred. Please try again."
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:           http.StatusUnauthorized,
	ACCESS_DENIED:           http.StatusForbidden,
	RESOURCE_NOT_FOUND:      http.StatusNotFound,
	VALIDATION_FAILED:       http.StatusUnprocessableEntity,
	OFFER_CHANGED:           http.StatusConflict,
	CHANNEL_NOT_CONFIGURED:  http.StatusServiceUnavailable,
	BINDING_CONFLICT:        http.StatusConflict,
	VERSION_CONFLICT:        http.StatusConflict,
	OPERATION_KEY_REUSED:    http.StatusConflict,
	INVALID_RECEIPT:         http.StatusUnauthorized,
	RESOURCE_STATE_CONFLICT: http.StatusConflict,
	INTERNAL_ERROR:          http.StatusInternalServerError,
}

// FromError maps a domain error into its canonical ErrorCode and HTTP status.
func FromError(err error) (ErrorCode, int) {
	switch {
	case errors.Is(err, ErrAuthRequired):
		return AUTH_REQUIRED, errorHTTPStatusMap[AUTH_REQUIRED]
	case errors.Is(err, ErrAccessDenied):
		return ACCESS_DENIED, errorHTTPStatusMap[ACCESS_DENIED]
	case errors.Is(err, ErrNotFound):
		return RESOURCE_NOT_FOUND, errorHTTPStatusMap[RESOURCE_NOT_FOUND]
	case errors.Is(err, ErrOfferChanged):
		return OFFER_CHANGED, errorHTTPStatusMap[OFFER_CHANGED]
	case errors.Is(err, ErrChannelNotConfigured):
		return CHANNEL_NOT_CONFIGURED, errorHTTPStatusMap[CHANNEL_NOT_CONFIGURED]
	case errors.Is(err, ErrBindingConflict):
		return BINDING_CONFLICT, errorHTTPStatusMap[BINDING_CONFLICT]
	case errors.Is(err, ErrVersionConflict):
		return VERSION_CONFLICT, errorHTTPStatusMap[VERSION_CONFLICT]
	case errors.Is(err, ErrOperationKeyReused):
		return OPERATION_KEY_REUSED, errorHTTPStatusMap[OPERATION_KEY_REUSED]
	case errors.Is(err, ErrInvalidReceipt):
		return INVALID_RECEIPT, errorHTTPStatusMap[INVALID_RECEIPT]
	case errors.Is(err, ErrResourceState):
		return RESOURCE_STATE_CONFLICT, errorHTTPStatusMap[RESOURCE_STATE_CONFLICT]
	case errors.Is(err, ErrValidationFailed):
		return VALIDATION_FAILED, errorHTTPStatusMap[VALIDATION_FAILED]
	default:
		return INTERNAL_ERROR, errorHTTPStatusMap[INTERNAL_ERROR]
	}
}
