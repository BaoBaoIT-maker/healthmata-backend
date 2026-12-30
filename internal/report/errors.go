package report

import (
	"errors"
	"net/http"
)

var (
	ErrAuthRequired       = errors.New("authentication required")
	ErrAccessDenied       = errors.New("access denied")
	ErrNotFound           = errors.New("report not found")
	ErrValidationFailed   = errors.New("validation failed")
	ErrReportNotReady      = errors.New("report is not ready yet")
	ErrRetryNotAllowed     = errors.New("report retry is only allowed for failed or stale jobs")
	ErrOperationKeyReused  = errors.New("idempotency key reused with different payload")
	ErrEntitlementRequired = errors.New("Family Plus entitlement is required for this report template")
	ErrInternalError       = errors.New("internal server error")
)

type ErrorCode string

const (
	AUTH_REQUIRED        ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED        ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND   ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED    ErrorCode = "VALIDATION_FAILED"
	REPORT_NOT_READY     ErrorCode = "REPORT_NOT_READY"
	RETRY_NOT_ALLOWED    ErrorCode = "RETRY_NOT_ALLOWED"
	OPERATION_KEY_REUSED ErrorCode = "OPERATION_KEY_REUSED"
	ENTITLEMENT_REQUIRED ErrorCode = "ENTITLEMENT_REQUIRED"
	INTERNAL_ERROR       ErrorCode = "INTERNAL_ERROR"

	MsgInternalError = "An unexpected server error occurred. Please try again."
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:        http.StatusUnauthorized,
	ACCESS_DENIED:        http.StatusForbidden,
	RESOURCE_NOT_FOUND:   http.StatusNotFound,
	VALIDATION_FAILED:    http.StatusUnprocessableEntity,
	REPORT_NOT_READY:     http.StatusConflict,
	RETRY_NOT_ALLOWED:    http.StatusConflict,
	OPERATION_KEY_REUSED: http.StatusConflict,
	ENTITLEMENT_REQUIRED: http.StatusForbidden,
	INTERNAL_ERROR:       http.StatusInternalServerError,
}

func FromError(err error) (ErrorCode, int) {
	switch {
	case errors.Is(err, ErrAuthRequired):
		return AUTH_REQUIRED, errorHTTPStatusMap[AUTH_REQUIRED]
	case errors.Is(err, ErrAccessDenied):
		return ACCESS_DENIED, errorHTTPStatusMap[ACCESS_DENIED]
	case errors.Is(err, ErrEntitlementRequired):
		return ENTITLEMENT_REQUIRED, errorHTTPStatusMap[ENTITLEMENT_REQUIRED]
	case errors.Is(err, ErrNotFound):
		return RESOURCE_NOT_FOUND, errorHTTPStatusMap[RESOURCE_NOT_FOUND]
	case errors.Is(err, ErrReportNotReady):
		return REPORT_NOT_READY, errorHTTPStatusMap[REPORT_NOT_READY]
	case errors.Is(err, ErrRetryNotAllowed):
		return RETRY_NOT_ALLOWED, errorHTTPStatusMap[RETRY_NOT_ALLOWED]
	case errors.Is(err, ErrOperationKeyReused):
		return OPERATION_KEY_REUSED, errorHTTPStatusMap[OPERATION_KEY_REUSED]
	case errors.Is(err, ErrValidationFailed):
		return VALIDATION_FAILED, errorHTTPStatusMap[VALIDATION_FAILED]
	default:
		return INTERNAL_ERROR, http.StatusInternalServerError
	}
}
