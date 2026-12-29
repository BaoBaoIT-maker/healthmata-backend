package caretask

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired          = errors.New("authentication required")
	ErrAccessDenied          = errors.New("access denied")
	ErrNotFound              = errors.New("resource not found")
	ErrValidationFailed      = errors.New("validation failed")
	ErrAssigneeNotEligible   = errors.New("assignee must hold an active grant on this profile")
	ErrVersionConflict       = errors.New("resource version conflict")
	ErrResourceStateConflict = errors.New("resource state conflict")
	ErrHandoffAlreadyPending = errors.New("a pending handoff already exists for this task")
	ErrOperationKeyReused    = errors.New("idempotency key reused with different payload")
	ErrInternalError         = errors.New("internal server error")
)

type ErrorCode string

const (
	AUTH_REQUIRED           ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED           ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND      ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED       ErrorCode = "VALIDATION_FAILED"
	ASSIGNEE_NOT_ELIGIBLE   ErrorCode = "ASSIGNEE_NOT_ELIGIBLE"
	VERSION_CONFLICT        ErrorCode = "VERSION_CONFLICT"
	RESOURCE_STATE_CONFLICT ErrorCode = "RESOURCE_STATE_CONFLICT"
	HANDOFF_ALREADY_PENDING ErrorCode = "HANDOFF_ALREADY_PENDING"
	OPERATION_KEY_REUSED    ErrorCode = "OPERATION_KEY_REUSED"
	INTERNAL_ERROR          ErrorCode = "INTERNAL_ERROR"
)

const MsgInternalError = "An unexpected server error occurred. Please try again."

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:           http.StatusUnauthorized,
	ACCESS_DENIED:           http.StatusForbidden,
	RESOURCE_NOT_FOUND:      http.StatusNotFound,
	VALIDATION_FAILED:       http.StatusUnprocessableEntity,
	ASSIGNEE_NOT_ELIGIBLE:   http.StatusUnprocessableEntity,
	VERSION_CONFLICT:        http.StatusConflict,
	RESOURCE_STATE_CONFLICT: http.StatusConflict,
	HANDOFF_ALREADY_PENDING: http.StatusConflict,
	OPERATION_KEY_REUSED:    http.StatusConflict,
	INTERNAL_ERROR:          http.StatusInternalServerError,
}

var errCodeMap = []struct {
	err  error
	code ErrorCode
}{
	{ErrAuthRequired, AUTH_REQUIRED},
	{ErrAccessDenied, ACCESS_DENIED},
	{ErrNotFound, RESOURCE_NOT_FOUND},
	{ErrAssigneeNotEligible, ASSIGNEE_NOT_ELIGIBLE},
	{ErrVersionConflict, VERSION_CONFLICT},
	{ErrResourceStateConflict, RESOURCE_STATE_CONFLICT},
	{ErrHandoffAlreadyPending, HANDOFF_ALREADY_PENDING},
	{ErrOperationKeyReused, OPERATION_KEY_REUSED},
	{ErrValidationFailed, VALIDATION_FAILED},
}

// FromError maps domain errors to normalized API error codes and HTTP status codes.
func FromError(err error) (ErrorCode, int) {
	for _, m := range errCodeMap {
		if errors.Is(err, m.err) {
			if status, ok := errorHTTPStatusMap[m.code]; ok {
				return m.code, status
			}
		}
	}
	return INTERNAL_ERROR, http.StatusInternalServerError
}
