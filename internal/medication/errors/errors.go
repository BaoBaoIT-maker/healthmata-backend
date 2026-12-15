package errors

import (
	"errors"
	"net/http"
)

var (
	// Sentinel errors for medication domain logic
	ErrAuthRequired       = errors.New("authentication required")
	ErrAccessDenied       = errors.New("access denied: account does not have permission for this profile")
	ErrProfileNotFound       = errors.New("profile not found")
	ErrScheduleNotFound      = errors.New("medication schedule not found")
	ErrOccurrenceNotFound    = errors.New("dose occurrence not found")
	ErrOperationNotFound     = errors.New("operation not found")
	ErrOperationKeyReused    = errors.New("idempotency key reused with different payload")
	ErrValidationFailed      = errors.New("validation failed")
	ErrVersionConflict       = errors.New("resource version conflict")
	ErrResourceStateConflict = errors.New("resource state conflict")
	ErrInternalError         = errors.New("internal server error")
)

const (
	// Human-readable standard messages
	MsgAuthRequired          = "Authentication required to access this resource."
	MsgAccessDenied          = "You do not have permission to access or modify this profile."
	MsgProfileNotFound       = "The requested profile was not found."
	MsgScheduleNotFound      = "The requested medication schedule was not found."
	MsgResourceNotFound      = "The requested resource was not found."
	MsgOperationKeyReused    = "Idempotency key has already been used with a different request payload."
	MsgValidationFailed      = "The request payload failed validation."
	MsgVersionConflict       = "The schedule version is stale. Please refresh and try again."
	MsgResourceStateConflict = "The medication schedule is stopped and cannot be modified."
	MsgInternalError         = "An unexpected server error occurred. Please try again."
)

// ErrorCode represents standardized domain error codes for the medication module.
type ErrorCode string

const (
	AUTH_REQUIRED           ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED           ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND      ErrorCode = "RESOURCE_NOT_FOUND"
	OPERATION_KEY_REUSED    ErrorCode = "OPERATION_KEY_REUSED"
	VERSION_CONFLICT        ErrorCode = "VERSION_CONFLICT"
	RESOURCE_STATE_CONFLICT ErrorCode = "RESOURCE_STATE_CONFLICT"
	VALIDATION_FAILED       ErrorCode = "VALIDATION_FAILED"
	INTERNAL_ERROR          ErrorCode = "INTERNAL_ERROR"
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:           http.StatusUnauthorized,
	ACCESS_DENIED:           http.StatusForbidden,
	RESOURCE_NOT_FOUND:      http.StatusNotFound,
	OPERATION_KEY_REUSED:    http.StatusConflict,
	VERSION_CONFLICT:        http.StatusConflict,
	RESOURCE_STATE_CONFLICT: http.StatusConflict,
	VALIDATION_FAILED:       http.StatusUnprocessableEntity,
	INTERNAL_ERROR:          http.StatusInternalServerError,
}

// HTTPStatus returns the HTTP status code corresponding to the ErrorCode.
func (c ErrorCode) HTTPStatus() int {
	if status, ok := errorHTTPStatusMap[c]; ok {
		return status
	}
	return http.StatusInternalServerError
}

var errCodeMap = []struct {
	err  error
	code ErrorCode
}{
	{ErrAuthRequired, AUTH_REQUIRED},
	{ErrAccessDenied, ACCESS_DENIED},
	{ErrProfileNotFound, RESOURCE_NOT_FOUND},
	{ErrScheduleNotFound, RESOURCE_NOT_FOUND},
	{ErrOccurrenceNotFound, RESOURCE_NOT_FOUND},
	{ErrOperationNotFound, RESOURCE_NOT_FOUND},
	{ErrOperationKeyReused, OPERATION_KEY_REUSED},
	{ErrVersionConflict, VERSION_CONFLICT},
	{ErrResourceStateConflict, RESOURCE_STATE_CONFLICT},
	{ErrValidationFailed, VALIDATION_FAILED},
}

// FromError maps a Go error to its canonical ErrorCode and HTTP status code.
func FromError(err error) (ErrorCode, int) {
	for _, mapping := range errCodeMap {
		if errors.Is(err, mapping.err) {
			return mapping.code, mapping.code.HTTPStatus()
		}
	}
	return INTERNAL_ERROR, http.StatusInternalServerError
}

// MsgFor returns the user-facing message corresponding to an ErrorCode.
func MsgFor(code ErrorCode) string {
	switch code {
	case AUTH_REQUIRED:
		return MsgAuthRequired
	case ACCESS_DENIED:
		return MsgAccessDenied
	case RESOURCE_NOT_FOUND:
		return MsgResourceNotFound
	case OPERATION_KEY_REUSED:
		return MsgOperationKeyReused
	case VERSION_CONFLICT:
		return MsgVersionConflict
	case RESOURCE_STATE_CONFLICT:
		return MsgResourceStateConflict
	case VALIDATION_FAILED:
		return MsgValidationFailed
	default:
		return MsgInternalError
	}
}
