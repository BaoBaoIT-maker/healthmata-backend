package errors

import (
	"errors"
	"net/http"
)

var (
	// Sentinel errors for authentication domain logic
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrAccountDisabled      = errors.New("account disabled")
	ErrInvalidProviderToken = errors.New("invalid provider token")
	ErrEmailMissing         = errors.New("email missing from provider")
	ErrAccountLinkRequired  = errors.New("account link required")
	ErrUnsupportedProvider  = errors.New("unsupported provider")
	ErrSessionExpired       = errors.New("session expired")
	ErrSessionRevoked       = errors.New("session revoked")
	ErrRateLimited          = errors.New("rate limited")
	ErrUnauthorized         = errors.New("unauthorized")
	ErrProviderAlreadyLinked = errors.New("provider already linked")
	ErrEmailConflict         = errors.New("email conflict")
	ErrEmailAlreadyExists    = errors.New("email already exists")
	ErrEmailNotVerified      = errors.New("email not verified")
	ErrWeakPassword          = errors.New("weak password")
	ErrValidationFailed      = errors.New("validation failed")
	ErrInvalidOrExpiredOTP   = errors.New("invalid or expired otp")
)

const (
	// Standard error messages complying with HM-SCR-02 anti-enumeration and social policy
	MsgInvalidCredentials   = "Unable to log in. Check your details or try again."
	MsgAccountDisabled      = "This account has been disabled. Please contact support."
	MsgInternalError        = "An unexpected error occurred. Please try again."
	MsgValidationError      = "Invalid request. Check the parameters and try again."
	MsgInvalidProviderToken = "Invalid provider token."
	MsgEmailMissing         = "Provider account did not return a verified email address."
	MsgAccountLinkRequired  = "This email is already used for a HealMata account. Log in to that account to continue linking."
	MsgUnsupportedProvider  = "Provider must be google."
	MsgProviderAlreadyLinked = "This social account is already linked to another HealMata user."
	MsgEmailConflict         = "The social provider email does not match the authenticated account email."
	MsgEmailAlreadyExists    = "Unable to create account with this email. Please sign in or use account recovery."
	MsgEmailNotVerified      = "Please verify your email address before logging in."
	MsgWeakPassword          = "Password must be 8-72 characters and include uppercase, lowercase, number, and special character."
	MsgInvalidOrExpiredOTP   = "Verification code is invalid, expired, or has exceeded maximum attempts."
)

// ErrorCode represents standardized domain error codes for the authentication module.
type ErrorCode string

const (
	// Base Error Codes
	AUTH_INTERNAL_ERROR   ErrorCode = "AUTH_INTERNAL_ERROR"
	AUTH_BAD_REQUEST      ErrorCode = "AUTH_BAD_REQUEST"
	AUTH_UNAUTHORIZED     ErrorCode = "AUTH_UNAUTHORIZED"
	AUTH_FORBIDDEN        ErrorCode = "AUTH_FORBIDDEN"
	AUTH_VALIDATION_ERROR ErrorCode = "AUTH_VALIDATION_ERROR"

	// HM-SCR-02 Normalized Error Codes
	INVALID_CREDENTIALS     ErrorCode = "INVALID_CREDENTIALS"
	ACCOUNT_DISABLED        ErrorCode = "ACCOUNT_DISABLED"
	RATE_LIMITED            ErrorCode = "RATE_LIMITED"
	INVALID_PROVIDER_TOKEN  ErrorCode = "INVALID_PROVIDER_TOKEN"
	EMAIL_MISSING           ErrorCode = "EMAIL_MISSING"
	ACCOUNT_LINK_REQUIRED   ErrorCode = "ACCOUNT_LINK_REQUIRED"
	PROVIDER_ALREADY_LINKED ErrorCode = "PROVIDER_ALREADY_LINKED"
	EMAIL_CONFLICT              ErrorCode = "EMAIL_CONFLICT"
	SESSION_EXPIRED             ErrorCode = "SESSION_EXPIRED"
	SESSION_REVOKED             ErrorCode = "SESSION_REVOKED"
	NETWORK_UNAVAILABLE         ErrorCode = "NETWORK_UNAVAILABLE"
	REGISTRATION_CONFLICT       ErrorCode = "REGISTRATION_CONFLICT"
	EMAIL_VERIFICATION_REQUIRED ErrorCode = "EMAIL_VERIFICATION_REQUIRED"
	WEAK_PASSWORD               ErrorCode = "WEAK_PASSWORD"
	OTP_INVALID_OR_EXPIRED      ErrorCode = "OTP_INVALID_OR_EXPIRED"
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_INTERNAL_ERROR:   http.StatusInternalServerError,
	AUTH_BAD_REQUEST:      http.StatusBadRequest,
	AUTH_UNAUTHORIZED:     http.StatusUnauthorized,
	AUTH_FORBIDDEN:        http.StatusForbidden,
	AUTH_VALIDATION_ERROR: http.StatusBadRequest,

	INVALID_CREDENTIALS:         http.StatusUnauthorized,
	ACCOUNT_DISABLED:            http.StatusForbidden,
	RATE_LIMITED:                http.StatusTooManyRequests,
	INVALID_PROVIDER_TOKEN:      http.StatusUnauthorized,
	EMAIL_MISSING:               http.StatusUnprocessableEntity,
	ACCOUNT_LINK_REQUIRED:       http.StatusConflict,
	PROVIDER_ALREADY_LINKED:     http.StatusConflict,
	EMAIL_CONFLICT:              http.StatusConflict,
	SESSION_EXPIRED:             http.StatusUnauthorized,
	SESSION_REVOKED:             http.StatusUnauthorized,
	NETWORK_UNAVAILABLE:         http.StatusServiceUnavailable,
	REGISTRATION_CONFLICT:       http.StatusConflict,
	EMAIL_VERIFICATION_REQUIRED: http.StatusForbidden,
	WEAK_PASSWORD:               http.StatusBadRequest,
	OTP_INVALID_OR_EXPIRED:      http.StatusBadRequest,
}

// HTTPStatus maps an ErrorCode to its standard HTTP status code.
func (c ErrorCode) HTTPStatus() int {
	if status, ok := errorHTTPStatusMap[c]; ok {
		return status
	}
	return http.StatusInternalServerError
}

// errCodeMap maps domain sentinel errors to their canonical ErrorCode for HTTP dispatch.
var errCodeMap = []struct {
	err  error
	code ErrorCode
}{
	{ErrInvalidCredentials, INVALID_CREDENTIALS},
	{ErrAccountDisabled, ACCOUNT_DISABLED},
	{ErrInvalidProviderToken, INVALID_PROVIDER_TOKEN},
	{ErrEmailMissing, EMAIL_MISSING},
	{ErrAccountLinkRequired, ACCOUNT_LINK_REQUIRED},
	{ErrUnsupportedProvider, AUTH_VALIDATION_ERROR},
	{ErrSessionExpired, SESSION_EXPIRED},
	{ErrSessionRevoked, SESSION_REVOKED},
	{ErrRateLimited, RATE_LIMITED},
	{ErrUnauthorized, AUTH_UNAUTHORIZED},
	{ErrProviderAlreadyLinked, PROVIDER_ALREADY_LINKED},
	{ErrEmailConflict, EMAIL_CONFLICT},
	{ErrEmailAlreadyExists, REGISTRATION_CONFLICT},
	{ErrEmailNotVerified, EMAIL_VERIFICATION_REQUIRED},
	{ErrWeakPassword, WEAK_PASSWORD},
	{ErrValidationFailed, AUTH_VALIDATION_ERROR},
	{ErrInvalidOrExpiredOTP, OTP_INVALID_OR_EXPIRED},
}

// errMsgMap maps an ErrorCode to its user-facing message.
var errMsgMap = map[ErrorCode]string{
	INVALID_CREDENTIALS:         MsgInvalidCredentials,
	ACCOUNT_DISABLED:            MsgAccountDisabled,
	INVALID_PROVIDER_TOKEN:      MsgInvalidProviderToken,
	EMAIL_MISSING:               MsgEmailMissing,
	ACCOUNT_LINK_REQUIRED:       MsgAccountLinkRequired,
	AUTH_VALIDATION_ERROR:       MsgValidationError,
	AUTH_INTERNAL_ERROR:         MsgInternalError,
	SESSION_EXPIRED:             "Session has expired. Please sign in again.",
	SESSION_REVOKED:             "Session has been revoked. Please sign in again.",
	RATE_LIMITED:                "Too many requests. Please wait before trying again.",
	AUTH_UNAUTHORIZED:           "Authentication required. Please sign in.",
	PROVIDER_ALREADY_LINKED:     MsgProviderAlreadyLinked,
	EMAIL_CONFLICT:              MsgEmailConflict,
	REGISTRATION_CONFLICT:       MsgEmailAlreadyExists,
	EMAIL_VERIFICATION_REQUIRED: MsgEmailNotVerified,
	WEAK_PASSWORD:               MsgWeakPassword,
	OTP_INVALID_OR_EXPIRED:      MsgInvalidOrExpiredOTP,
}

// CodeFor resolves a domain error to its canonical ErrorCode.
// Returns AUTH_INTERNAL_ERROR for any unknown error.
func CodeFor(err error) ErrorCode {
	for _, mapping := range errCodeMap {
		if errors.Is(err, mapping.err) {
			return mapping.code
		}
	}
	return AUTH_INTERNAL_ERROR
}

// MsgFor returns the user-facing message for an ErrorCode.
func MsgFor(code ErrorCode) string {
	if msg, ok := errMsgMap[code]; ok {
		return msg
	}
	return MsgInternalError
}
