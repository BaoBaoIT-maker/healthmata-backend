package reminder

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/locale"
)

var hhmmRegex = regexp.MustCompile(`^([01]\d|2[0-3]):([0-5]\d)$`)

// Service defines Flow 08 reminder preferences and device sync operations.
type Service interface {
	GetPreference(ctx context.Context, actorID, profileID string) (*ReminderPreference, error)
	UpdatePreference(ctx context.Context, actorID, profileID string, req UpdatePreferenceRequest) (*ReminderPreference, error)
	UpsertDevice(ctx context.Context, actorID, deviceID string, req UpsertDeviceRequest) (*DeviceRegistration, error)
	RevokeDevice(ctx context.Context, actorID, deviceID string) error
}

type serviceImpl struct {
	repo   Repository
	author authz.ProfileAuthorizer
	nowFn  func() time.Time
}

// NewService constructs a Flow 08 reminder Service.
func NewService(repo Repository, author authz.ProfileAuthorizer) Service {
	return &serviceImpl{
		repo:   repo,
		author: author,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}
}

func mapAuthzErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, authz.ErrAuthRequired):
		return ErrAuthRequired
	case errors.Is(err, authz.ErrInvalidProfileID):
		return fmt.Errorf("%w: %v", ErrValidationFailed, err)
	case errors.Is(err, authz.ErrProfileNotFound):
		return ErrNotFound
	case errors.Is(err, authz.ErrProfileForbidden):
		return ErrAccessDenied
	default:
		return err
	}
}

func defaultPreference(actorID, profileID string) *ReminderPreference {
	return &ReminderPreference{
		ProfileID:       profileID,
		AccountID:       actorID,
		Enabled:         true,
		LeadTimeMinutes: config.DefaultReminderLeadTimeMinutes,
		SnoozeMinutes:   config.DefaultReminderSnoozeMinutes,
		Channels:        []string{ChannelLocal},
		Version:         0,
		IsDefault:       true,
	}
}

func (s *serviceImpl) GetPreference(ctx context.Context, actorID, profileID string) (*ReminderPreference, error) {
	access, err := s.author.AuthorizeProfile(ctx, actorID, profileID)
	if err != nil {
		return nil, mapAuthzErr(err)
	}
	pref, err := s.repo.GetPreference(ctx, actorID, access.ProfileID)
	if err != nil {
		return nil, err
	}
	if pref == nil {
		return defaultPreference(actorID, access.ProfileID), nil
	}
	return pref, nil
}

func validateChannels(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{ChannelLocal}, nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, ch := range raw {
		norm := strings.ToUpper(strings.TrimSpace(ch))
		if norm != ChannelLocal && norm != ChannelPush {
			return nil, fmt.Errorf("%w: unsupported reminder channel %q (allowed: LOCAL, PUSH)", ErrValidationFailed, ch)
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out, nil
}

func validateQuietHours(start, end *string) (*string, *string, error) {
	sTrim := ""
	if start != nil {
		sTrim = strings.TrimSpace(*start)
	}
	eTrim := ""
	if end != nil {
		eTrim = strings.TrimSpace(*end)
	}
	if sTrim == "" && eTrim == "" {
		return nil, nil, nil
	}
	if sTrim == "" || eTrim == "" {
		return nil, nil, fmt.Errorf("%w: both quiet_hours_start and quiet_hours_end are required together", ErrValidationFailed)
	}
	if !hhmmRegex.MatchString(sTrim) || !hhmmRegex.MatchString(eTrim) {
		return nil, nil, fmt.Errorf("%w: quiet hours must use 24h HH:MM format", ErrValidationFailed)
	}
	return &sTrim, &eTrim, nil
}

func (s *serviceImpl) UpdatePreference(ctx context.Context, actorID, profileID string, req UpdatePreferenceRequest) (*ReminderPreference, error) {
	access, err := s.author.AuthorizeProfile(ctx, actorID, profileID)
	if err != nil {
		return nil, mapAuthzErr(err)
	}
	if req.ExpectedVersion < 0 {
		return nil, fmt.Errorf("%w: expected_version must be >= 0", ErrValidationFailed)
	}

	lead := *req.LeadTimeMinutes
	if lead < config.MinReminderLeadTimeMinutes || lead > config.MaxReminderLeadTimeMinutes {
		return nil, fmt.Errorf("%w: lead_time_minutes must be between %d and %d", ErrValidationFailed, config.MinReminderLeadTimeMinutes, config.MaxReminderLeadTimeMinutes)
	}
	snooze := *req.SnoozeMinutes
	if snooze < config.MinReminderSnoozeMinutes || snooze > config.MaxReminderSnoozeMinutes {
		return nil, fmt.Errorf("%w: snooze_minutes must be between %d and %d", ErrValidationFailed, config.MinReminderSnoozeMinutes, config.MaxReminderSnoozeMinutes)
	}

	qhStart, qhEnd, err := validateQuietHours(req.QuietHoursStart, req.QuietHoursEnd)
	if err != nil {
		return nil, err
	}
	channels, err := validateChannels(req.Channels)
	if err != nil {
		return nil, err
	}

	return s.repo.UpsertPreferenceTx(ctx, ReminderPreference{
		ProfileID:       access.ProfileID,
		AccountID:       actorID,
		Enabled:         *req.Enabled,
		LeadTimeMinutes: lead,
		SnoozeMinutes:   snooze,
		QuietHoursStart: qhStart,
		QuietHoursEnd:   qhEnd,
		Channels:        channels,
	}, req.ExpectedVersion, s.nowFn())
}

func validateDeviceID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > config.MaxDeviceIDLength {
		return "", fmt.Errorf("%w: deviceId must be 1..%d characters", ErrValidationFailed, config.MaxDeviceIDLength)
	}
	if strings.ContainsAny(trimmed, " \t\n\r") {
		return "", fmt.Errorf("%w: deviceId must not contain whitespace", ErrValidationFailed)
	}
	return trimmed, nil
}

func (s *serviceImpl) UpsertDevice(ctx context.Context, actorID, deviceID string, req UpsertDeviceRequest) (*DeviceRegistration, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	validDeviceID, err := validateDeviceID(deviceID)
	if err != nil {
		return nil, err
	}

	platform := strings.ToUpper(strings.TrimSpace(req.Platform))
	if platform != PlatformIOS && platform != PlatformAndroid && platform != PlatformWeb {
		return nil, fmt.Errorf("%w: platform must be IOS, ANDROID, or WEB", ErrValidationFailed)
	}

	var pushToken *string
	if req.PushToken != nil {
		trimmedToken := strings.TrimSpace(*req.PushToken)
		if len(trimmedToken) > config.MaxPushTokenLength {
			return nil, fmt.Errorf("%w: push_token exceeds %d characters", ErrValidationFailed, config.MaxPushTokenLength)
		}
		if trimmedToken != "" {
			pushToken = &trimmedToken
		}
	}

	tz := strings.TrimSpace(req.Timezone)
	if tz == "" {
		tz = authz.DefaultProfileTimezone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return nil, fmt.Errorf("%w: invalid IANA timezone %q", ErrValidationFailed, tz)
	}

	notifEnabled := true
	if req.NotificationsEnabled != nil {
		notifEnabled = *req.NotificationsEnabled
	}

	return s.repo.UpsertDevice(ctx, DeviceRegistration{
		AccountID:            actorID,
		DeviceID:             validDeviceID,
		Platform:             platform,
		Locale:               locale.Normalize(req.Locale),
		Timezone:             tz,
		NotificationsEnabled: notifEnabled,
	}, pushToken, s.nowFn())
}

func (s *serviceImpl) RevokeDevice(ctx context.Context, actorID, deviceID string) error {
	if strings.TrimSpace(actorID) == "" {
		return ErrAuthRequired
	}
	validDeviceID, err := validateDeviceID(deviceID)
	if err != nil {
		return err
	}
	return s.repo.RevokeDevice(ctx, actorID, validDeviceID, s.nowFn())
}
