package health

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired            = errors.New("authentication required")
	ErrAccessDenied            = errors.New("access denied")
	ErrNotFound                = errors.New("resource not found")
	ErrValidationFailed        = errors.New("validation failed")
	ErrInvalidMetricUnit       = errors.New("invalid unit for metric")
	ErrFutureTimestamp         = errors.New("timestamp exceeds allowed future skew")
	ErrVersionConflict         = errors.New("resource version conflict")
	ErrSessionAlreadyFinalized = errors.New("check-in session is already finalized")
	ErrOperationKeyReused      = errors.New("idempotency key reused with different payload")
	ErrInternalError           = errors.New("internal server error")
)

type ErrorCode string

const (
	AUTH_REQUIRED             ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED             ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND        ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED         ErrorCode = "VALIDATION_FAILED"
	INVALID_METRIC_UNIT       ErrorCode = "INVALID_METRIC_UNIT"
	FUTURE_TIMESTAMP_INVALID  ErrorCode = "FUTURE_TIMESTAMP_NOT_ALLOWED"
	VERSION_CONFLICT          ErrorCode = "VERSION_CONFLICT"
	SESSION_ALREADY_FINALIZED ErrorCode = "SESSION_ALREADY_FINALIZED"
	OPERATION_KEY_REUSED      ErrorCode = "OPERATION_KEY_REUSED"
	INTERNAL_ERROR            ErrorCode = "INTERNAL_ERROR"
)

const (
	MsgInternalError = "An unexpected server error occurred. Please try again."
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:             http.StatusUnauthorized,
	ACCESS_DENIED:             http.StatusForbidden,
	RESOURCE_NOT_FOUND:        http.StatusNotFound,
	VALIDATION_FAILED:         http.StatusUnprocessableEntity,
	INVALID_METRIC_UNIT:       http.StatusUnprocessableEntity,
	FUTURE_TIMESTAMP_INVALID:  http.StatusUnprocessableEntity,
	VERSION_CONFLICT:          http.StatusConflict,
	SESSION_ALREADY_FINALIZED: http.StatusConflict,
	OPERATION_KEY_REUSED:      http.StatusConflict,
	INTERNAL_ERROR:            http.StatusInternalServerError,
}

var errCodeMap = []struct {
	err  error
	code ErrorCode
}{
	{ErrAuthRequired, AUTH_REQUIRED},
	{ErrAccessDenied, ACCESS_DENIED},
	{ErrNotFound, RESOURCE_NOT_FOUND},
	{ErrInvalidMetricUnit, INVALID_METRIC_UNIT},
	{ErrFutureTimestamp, FUTURE_TIMESTAMP_INVALID},
	{ErrVersionConflict, VERSION_CONFLICT},
	{ErrSessionAlreadyFinalized, SESSION_ALREADY_FINALIZED},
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
