package errors

import "net/http"

// ErrorCode represents standardized domain error codes for the authentication module.
type ErrorCode string

const (
	AUTH_INTERNAL_ERROR   ErrorCode = "AUTH_INTERNAL_ERROR"
	AUTH_BAD_REQUEST      ErrorCode = "AUTH_BAD_REQUEST"
	AUTH_UNAUTHORIZED     ErrorCode = "AUTH_UNAUTHORIZED"
	AUTH_FORBIDDEN        ErrorCode = "AUTH_FORBIDDEN"
	AUTH_VALIDATION_ERROR ErrorCode = "AUTH_VALIDATION_ERROR"
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_INTERNAL_ERROR:   http.StatusInternalServerError,
	AUTH_BAD_REQUEST:      http.StatusBadRequest,
	AUTH_UNAUTHORIZED:     http.StatusUnauthorized,
	AUTH_FORBIDDEN:        http.StatusForbidden,
	AUTH_VALIDATION_ERROR: http.StatusBadRequest,
}

// HTTPStatus maps an ErrorCode to its standard HTTP status code.
func (c ErrorCode) HTTPStatus() int {
	if status, ok := errorHTTPStatusMap[c]; ok {
		return status
	}
	return http.StatusInternalServerError
}
