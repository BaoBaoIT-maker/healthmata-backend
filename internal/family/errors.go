package family

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired          = errors.New("authentication required")
	ErrAccessDenied          = errors.New("access denied")
	ErrNotFound              = errors.New("resource not found")
	ErrValidationFailed      = errors.New("validation failed")
	ErrVersionConflict       = errors.New("resource version conflict")
	ErrResourceStateConflict = errors.New("resource state conflict")
	ErrOperationKeyReused    = errors.New("idempotency key reused with different payload")
	ErrInvitationExpired     = errors.New("invitation has expired")
	ErrInternalError         = errors.New("internal server error")

	errInviteCodeCollision = errors.New("invite code collision")
)

type ErrorCode string

const (
	AUTH_REQUIRED           ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED           ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND      ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED       ErrorCode = "VALIDATION_FAILED"
	VERSION_CONFLICT        ErrorCode = "VERSION_CONFLICT"
	RESOURCE_STATE_CONFLICT ErrorCode = "RESOURCE_STATE_CONFLICT"
	OPERATION_KEY_REUSED    ErrorCode = "OPERATION_KEY_REUSED"
	INVITATION_EXPIRED      ErrorCode = "INVITATION_EXPIRED"
	INTERNAL_ERROR          ErrorCode = "INTERNAL_ERROR"
)

const MsgInternalError = "An unexpected server error occurred. Please try again."

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:           http.StatusUnauthorized,
	ACCESS_DENIED:           http.StatusForbidden,
	RESOURCE_NOT_FOUND:      http.StatusNotFound,
	VALIDATION_FAILED:       http.StatusUnprocessableEntity,
	VERSION_CONFLICT:        http.StatusConflict,
	RESOURCE_STATE_CONFLICT: http.StatusConflict,
	OPERATION_KEY_REUSED:    http.StatusConflict,
	INVITATION_EXPIRED:      http.StatusGone,
	INTERNAL_ERROR:          http.StatusInternalServerError,
}

var errCodeMap = []struct {
	err  error
	code ErrorCode
}{
	{ErrAuthRequired, AUTH_REQUIRED},
	{ErrAccessDenied, ACCESS_DENIED},
	{ErrNotFound, RESOURCE_NOT_FOUND},
	{ErrVersionConflict, VERSION_CONFLICT},
	{ErrResourceStateConflict, RESOURCE_STATE_CONFLICT},
	{ErrOperationKeyReused, OPERATION_KEY_REUSED},
	{ErrInvitationExpired, INVITATION_EXPIRED},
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
