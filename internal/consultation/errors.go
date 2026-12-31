package consultation

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired        = errors.New("authentication required")
	ErrAccessDenied        = errors.New("access denied")
	ErrNotFound            = errors.New("consultation resource not found")
	ErrValidationFailed    = errors.New("validation failed")
	ErrSlotUnavailable     = errors.New("selected time slot is no longer available")
	ErrHoldExpired         = errors.New("booking hold has expired; please select a new slot")
	ErrVersionConflict     = errors.New("resource version conflict")
	ErrResourceState       = errors.New("booking state does not allow this action")
	ErrOperationKeyReused  = errors.New("idempotency key reused with different payload")
	ErrGatewayUnconfigured = errors.New("payment gateway is not configured on this server")
	ErrInvalidSignature    = errors.New("payment webhook signature verification failed")
	ErrSessionEnded        = errors.New("consultation session has already ended")
	ErrRoomUnconfigured    = errors.New("video room provider is not configured on this server")
	ErrInternalError       = errors.New("internal server error")
)

// ErrorCode is the canonical error code for Flows 14, 15 & 16.
type ErrorCode string

const (
	AUTH_REQUIRED                  ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED                  ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND             ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED              ErrorCode = "VALIDATION_FAILED"
	SLOT_UNAVAILABLE               ErrorCode = "SLOT_UNAVAILABLE"
	HOLD_EXPIRED                   ErrorCode = "HOLD_EXPIRED"
	VERSION_CONFLICT               ErrorCode = "VERSION_CONFLICT"
	RESOURCE_STATE_CONFLICT        ErrorCode = "RESOURCE_STATE_CONFLICT"
	OPERATION_KEY_REUSED           ErrorCode = "OPERATION_KEY_REUSED"
	SESSION_ENDED                  ErrorCode = "SESSION_ENDED"
	PAYMENT_GATEWAY_NOT_CONFIGURED ErrorCode = "PAYMENT_GATEWAY_NOT_CONFIGURED"
	ROOM_PROVIDER_NOT_CONFIGURED   ErrorCode = "ROOM_PROVIDER_NOT_CONFIGURED"
	INVALID_PAYMENT_SIGNATURE      ErrorCode = "INVALID_PAYMENT_SIGNATURE"
	INTERNAL_ERROR                 ErrorCode = "INTERNAL_ERROR"

	MsgInternalError = "An unexpected server error occurred. Please try again."
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:                  http.StatusUnauthorized,
	ACCESS_DENIED:                  http.StatusForbidden,
	RESOURCE_NOT_FOUND:             http.StatusNotFound,
	VALIDATION_FAILED:              http.StatusUnprocessableEntity,
	SLOT_UNAVAILABLE:               http.StatusConflict,
	HOLD_EXPIRED:                   http.StatusConflict,
	VERSION_CONFLICT:               http.StatusConflict,
	RESOURCE_STATE_CONFLICT:        http.StatusConflict,
	OPERATION_KEY_REUSED:           http.StatusConflict,
	SESSION_ENDED:                  http.StatusConflict,
	PAYMENT_GATEWAY_NOT_CONFIGURED: http.StatusServiceUnavailable,
	ROOM_PROVIDER_NOT_CONFIGURED:   http.StatusServiceUnavailable,
	INVALID_PAYMENT_SIGNATURE:      http.StatusUnauthorized,
	INTERNAL_ERROR:                 http.StatusInternalServerError,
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
	case errors.Is(err, ErrSlotUnavailable):
		return SLOT_UNAVAILABLE, errorHTTPStatusMap[SLOT_UNAVAILABLE]
	case errors.Is(err, ErrHoldExpired):
		return HOLD_EXPIRED, errorHTTPStatusMap[HOLD_EXPIRED]
	case errors.Is(err, ErrVersionConflict):
		return VERSION_CONFLICT, errorHTTPStatusMap[VERSION_CONFLICT]
	case errors.Is(err, ErrResourceState):
		return RESOURCE_STATE_CONFLICT, errorHTTPStatusMap[RESOURCE_STATE_CONFLICT]
	case errors.Is(err, ErrOperationKeyReused):
		return OPERATION_KEY_REUSED, errorHTTPStatusMap[OPERATION_KEY_REUSED]
	case errors.Is(err, ErrSessionEnded):
		return SESSION_ENDED, errorHTTPStatusMap[SESSION_ENDED]
	case errors.Is(err, ErrGatewayUnconfigured):
		return PAYMENT_GATEWAY_NOT_CONFIGURED, errorHTTPStatusMap[PAYMENT_GATEWAY_NOT_CONFIGURED]
	case errors.Is(err, ErrRoomUnconfigured):
		return ROOM_PROVIDER_NOT_CONFIGURED, errorHTTPStatusMap[ROOM_PROVIDER_NOT_CONFIGURED]
	case errors.Is(err, ErrInvalidSignature):
		return INVALID_PAYMENT_SIGNATURE, errorHTTPStatusMap[INVALID_PAYMENT_SIGNATURE]
	case errors.Is(err, ErrValidationFailed):
		return VALIDATION_FAILED, errorHTTPStatusMap[VALIDATION_FAILED]
	default:
		return INTERNAL_ERROR, errorHTTPStatusMap[INTERNAL_ERROR]
	}
}
