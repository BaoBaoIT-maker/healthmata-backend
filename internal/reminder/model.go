package reminder

import (
	"errors"
	"net/http"
	"time"
)

const (
	ChannelLocal = "LOCAL"
	ChannelPush  = "PUSH"

	PlatformIOS     = "IOS"
	PlatformAndroid = "ANDROID"
	PlatformWeb     = "WEB"
)

var (
	ErrAuthRequired     = errors.New("authentication required")
	ErrAccessDenied     = errors.New("access denied")
	ErrNotFound         = errors.New("resource not found")
	ErrValidationFailed = errors.New("validation failed")
	ErrVersionConflict  = errors.New("resource version conflict")
	ErrInternalError    = errors.New("internal server error")
)

type ErrorCode string

const (
	AUTH_REQUIRED      ErrorCode = "AUTH_REQUIRED"
	ACCESS_DENIED      ErrorCode = "ACCESS_DENIED"
	RESOURCE_NOT_FOUND ErrorCode = "RESOURCE_NOT_FOUND"
	VALIDATION_FAILED  ErrorCode = "VALIDATION_FAILED"
	VERSION_CONFLICT   ErrorCode = "VERSION_CONFLICT"
	INTERNAL_ERROR     ErrorCode = "INTERNAL_ERROR"

	MsgInternalError = "An unexpected server error occurred. Please try again."
)

var errorHTTPStatusMap = map[ErrorCode]int{
	AUTH_REQUIRED:      http.StatusUnauthorized,
	ACCESS_DENIED:      http.StatusForbidden,
	RESOURCE_NOT_FOUND: http.StatusNotFound,
	VALIDATION_FAILED:  http.StatusUnprocessableEntity,
	VERSION_CONFLICT:   http.StatusConflict,
	INTERNAL_ERROR:     http.StatusInternalServerError,
}

func FromError(err error) (ErrorCode, int) {
	switch {
	case errors.Is(err, ErrAuthRequired):
		return AUTH_REQUIRED, errorHTTPStatusMap[AUTH_REQUIRED]
	case errors.Is(err, ErrAccessDenied):
		return ACCESS_DENIED, errorHTTPStatusMap[ACCESS_DENIED]
	case errors.Is(err, ErrNotFound):
		return RESOURCE_NOT_FOUND, errorHTTPStatusMap[RESOURCE_NOT_FOUND]
	case errors.Is(err, ErrVersionConflict):
		return VERSION_CONFLICT, errorHTTPStatusMap[VERSION_CONFLICT]
	case errors.Is(err, ErrValidationFailed):
		return VALIDATION_FAILED, errorHTTPStatusMap[VALIDATION_FAILED]
	default:
		return INTERNAL_ERROR, http.StatusInternalServerError
	}
}

// ReminderPreference represents account-scoped per-profile notification preferences.
type ReminderPreference struct {
	ProfileID       string     `json:"profile_id"`
	AccountID       string     `json:"account_id"`
	Enabled         bool       `json:"enabled"`
	LeadTimeMinutes int        `json:"lead_time_minutes"`
	SnoozeMinutes   int        `json:"snooze_minutes"`
	QuietHoursStart *string    `json:"quiet_hours_start,omitempty"`
	QuietHoursEnd   *string    `json:"quiet_hours_end,omitempty"`
	Channels        []string   `json:"channels"`
	Version         int        `json:"version"`
	IsDefault       bool       `json:"is_default"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
}

// UpdatePreferenceRequest defines input for PUT /profiles/:profileId/reminder-preferences.
type UpdatePreferenceRequest struct {
	Enabled         *bool    `json:"enabled" binding:"required"`
	LeadTimeMinutes *int     `json:"lead_time_minutes" binding:"required"`
	SnoozeMinutes   *int     `json:"snooze_minutes" binding:"required"`
	QuietHoursStart *string  `json:"quiet_hours_start"`
	QuietHoursEnd   *string  `json:"quiet_hours_end"`
	Channels        []string `json:"channels"`
	ExpectedVersion int      `json:"expected_version"`
}

// DeviceRegistration represents a client device synced for local/push reminders.
type DeviceRegistration struct {
	ID                   string     `json:"id"`
	AccountID            string     `json:"account_id"`
	DeviceID             string     `json:"device_id"`
	Platform             string     `json:"platform"`
	HasPushToken         bool       `json:"has_push_token"`
	Locale               string     `json:"locale"`
	Timezone             string     `json:"timezone"`
	NotificationsEnabled bool       `json:"notifications_enabled"`
	LastSeenAt           time.Time  `json:"last_seen_at"`
	RevokedAt            *time.Time `json:"revoked_at,omitempty"`
}

// UpsertDeviceRequest defines input for PUT /devices/:deviceId.
type UpsertDeviceRequest struct {
	Platform             string  `json:"platform" binding:"required"`
	PushToken            *string `json:"push_token"`
	Locale               string  `json:"locale"`
	Timezone             string  `json:"timezone"`
	NotificationsEnabled *bool   `json:"notifications_enabled"`
}
