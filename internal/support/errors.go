package support

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired       = errors.New("authentication required")
	ErrAccessDenied       = errors.New("access denied")
	ErrConflictOfInterest = errors.New("conflict of interest prevents reviewing this case")
	ErrNotFound           = errors.New("support case not found")
	ErrVersionConflict    = errors.New("case version conflict")
	ErrResourceState      = errors.New("case state does not allow this action")
	ErrOperationKeyReused = errors.New("idempotency key reused with different payload")
	ErrValidationFailed   = errors.New("validation failed")
	ErrInternalError      = errors.New("internal server error")
)

// ErrorCode is the canonical error code for Flow 17.
type ErrorCode string

const (
	AUTH_REQUIRED           ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED           ErrorCode = "ACCESS_DENIED"
	CONFLICT_OF_INTEREST    ErrorCode = "CONFLICT_OF_INTEREST"
	RESOURCE_NOT_FOUND      ErrorCode = "RESOURCE_NOT_FOUND"
	VERSION_CONFLICT        ErrorCode = "VERSION_CONFLICT"
	RESOURCE_STATE_CONFLICT ErrorCode = "RESOURCE_STATE_CONFLICT"
	OPERATION_KEY_REUSED    ErrorCode = "OPERATION_KEY_REUSED"
	VALIDATION_FAILED       ErrorCode = "VALIDATION_FAILED"
	INTERNAL_ERROR          ErrorCode = "INTERNAL_ERROR"

	MsgInternalError = "An unexpected server error occurred. Please try again."
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:           http.StatusUnauthorized,
	ACCESS_DENIED:           http.StatusForbidden,
	CONFLICT_OF_INTEREST:    http.StatusForbidden,
	RESOURCE_NOT_FOUND:      http.StatusNotFound,
	VERSION_CONFLICT:        http.StatusConflict,
	RESOURCE_STATE_CONFLICT: http.StatusConflict,
	OPERATION_KEY_REUSED:    http.StatusConflict,
	VALIDATION_FAILED:       http.StatusUnprocessableEntity,
	INTERNAL_ERROR:          http.StatusInternalServerError,
}

// FromError maps a domain error into its canonical ErrorCode and HTTP status.
func FromError(err error) (ErrorCode, int) {
	switch {
	case errors.Is(err, ErrAuthRequired):
		return AUTH_REQUIRED, errorHTTPStatusMap[AUTH_REQUIRED]
	case errors.Is(err, ErrConflictOfInterest):
		return CONFLICT_OF_INTEREST, errorHTTPStatusMap[CONFLICT_OF_INTEREST]
	case errors.Is(err, ErrAccessDenied):
		return ACCESS_DENIED, errorHTTPStatusMap[ACCESS_DENIED]
	case errors.Is(err, ErrNotFound):
		return RESOURCE_NOT_FOUND, errorHTTPStatusMap[RESOURCE_NOT_FOUND]
	case errors.Is(err, ErrVersionConflict):
		return VERSION_CONFLICT, errorHTTPStatusMap[VERSION_CONFLICT]
	case errors.Is(err, ErrResourceState):
		return RESOURCE_STATE_CONFLICT, errorHTTPStatusMap[RESOURCE_STATE_CONFLICT]
	case errors.Is(err, ErrOperationKeyReused):
		return OPERATION_KEY_REUSED, errorHTTPStatusMap[OPERATION_KEY_REUSED]
	case errors.Is(err, ErrValidationFailed):
		return VALIDATION_FAILED, errorHTTPStatusMap[VALIDATION_FAILED]
	default:
		return INTERNAL_ERROR, errorHTTPStatusMap[INTERNAL_ERROR]
	}
}
