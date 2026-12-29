package privacy

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired            = errors.New("authentication required")
	ErrReauthFailed            = errors.New("re-authentication failed")
	ErrAccessDenied            = errors.New("access denied")
	ErrNotFound                = errors.New("resource not found")
	ErrValidationFailed        = errors.New("validation failed")
	ErrConcurrentExportLimit   = errors.New("maximum concurrent export jobs reached")
	ErrExportNotReady          = errors.New("export file is not ready yet")
	ErrExportExpired           = errors.New("export file has expired or been revoked")
	ErrDeletionAlreadyExists   = errors.New("an account deletion request is already active")
	ErrOperationKeyReused      = errors.New("idempotency key reused with different payload")
	ErrInternalError           = errors.New("internal server error")
)

type ErrorCode string

const (
	AUTH_REQUIRED              ErrorCode = "AUTH_REQUIRED"
	REAUTH_FAILED              ErrorCode = "REAUTH_FAILED"
	ACCESS_DENIED              ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND         ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED          ErrorCode = "VALIDATION_FAILED"
	CONCURRENT_EXPORT_LIMIT    ErrorCode = "CONCURRENT_EXPORT_LIMIT"
	EXPORT_NOT_READY           ErrorCode = "EXPORT_NOT_READY"
	EXPORT_EXPIRED             ErrorCode = "EXPORT_EXPIRED"
	DELETION_ALREADY_REQUESTED ErrorCode = "DELETION_ALREADY_REQUESTED"
	OPERATION_KEY_REUSED       ErrorCode = "OPERATION_KEY_REUSED"
	INTERNAL_ERROR             ErrorCode = "INTERNAL_ERROR"
)

const MsgInternalError = "An unexpected server error occurred. Please try again."

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:              http.StatusUnauthorized,
	REAUTH_FAILED:              http.StatusUnauthorized,
	ACCESS_DENIED:              http.StatusForbidden,
	RESOURCE_NOT_FOUND:         http.StatusNotFound,
	VALIDATION_FAILED:          http.StatusUnprocessableEntity,
	CONCURRENT_EXPORT_LIMIT:    http.StatusConflict,
	EXPORT_NOT_READY:           http.StatusConflict,
	EXPORT_EXPIRED:             http.StatusGone,
	DELETION_ALREADY_REQUESTED: http.StatusConflict,
	OPERATION_KEY_REUSED:       http.StatusConflict,
	INTERNAL_ERROR:             http.StatusInternalServerError,
}

var errCodeMap = []struct {
	err  error
	code ErrorCode
}{
	{ErrAuthRequired, AUTH_REQUIRED},
	{ErrReauthFailed, REAUTH_FAILED},
	{ErrAccessDenied, ACCESS_DENIED},
	{ErrNotFound, RESOURCE_NOT_FOUND},
	{ErrConcurrentExportLimit, CONCURRENT_EXPORT_LIMIT},
	{ErrExportNotReady, EXPORT_NOT_READY},
	{ErrExportExpired, EXPORT_EXPIRED},
	{ErrDeletionAlreadyExists, DELETION_ALREADY_REQUESTED},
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
