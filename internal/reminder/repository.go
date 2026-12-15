package reminder

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"healthmata/pkg/id"
)

// Repository manages PostgreSQL persistence for Flow 08 reminder preferences and devices.
type Repository interface {
	GetPreference(ctx context.Context, accountID, profileID string) (*ReminderPreference, error)
	UpsertPreferenceTx(ctx context.Context, pref ReminderPreference, expectedVersion int, nowUTC time.Time) (*ReminderPreference, error)
	UpsertDevice(ctx context.Context, dev DeviceRegistration, pushToken *string, nowUTC time.Time) (*DeviceRegistration, error)
	RevokeDevice(ctx context.Context, accountID, deviceID string, nowUTC time.Time) error
}

type pgReminderRepository struct {
	db *sql.DB
}

// NewRepository constructs a PostgreSQL-backed reminder Repository.
func NewRepository(db *sql.DB) Repository {
	return &pgReminderRepository{db: db}
}

func (r *pgReminderRepository) GetPreference(ctx context.Context, accountID, profileID string) (*ReminderPreference, error) {
	const q = `
		SELECT account_id, profile_id, enabled, lead_time_minutes, snooze_minutes,
			quiet_hours_start, quiet_hours_end, channels::text, version, updated_at
		FROM reminder_preferences
		WHERE account_id = $1 AND profile_id = $2
	`
	var p ReminderPreference
	var channelsRaw string
	err := r.db.QueryRowContext(ctx, q, accountID, profileID).Scan(
		&p.AccountID, &p.ProfileID, &p.Enabled, &p.LeadTimeMinutes, &p.SnoozeMinutes,
		&p.QuietHoursStart, &p.QuietHoursEnd, &channelsRaw, &p.Version, &p.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get reminder preference: %w", err)
	}
	if err := json.Unmarshal([]byte(channelsRaw), &p.Channels); err != nil {
		p.Channels = []string{ChannelLocal}
	}
	return &p, nil
}

func (r *pgReminderRepository) UpsertPreferenceTx(ctx context.Context, pref ReminderPreference, expectedVersion int, nowUTC time.Time) (*ReminderPreference, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	channelsJSON, err := json.Marshal(pref.Channels)
	if err != nil {
		return nil, err
	}

	const lockQ = `
		SELECT version
		FROM reminder_preferences
		WHERE account_id = $1 AND profile_id = $2
		FOR UPDATE
	`
	var currentVersion int
	err = tx.QueryRowContext(ctx, lockQ, pref.AccountID, pref.ProfileID).Scan(&currentVersion)
	if errors.Is(err, sql.ErrNoRows) {
		if expectedVersion != 0 {
			return nil, fmt.Errorf("%w: expected version %d on uninitialized preference", ErrVersionConflict, expectedVersion)
		}
		const ins = `
			INSERT INTO reminder_preferences (
				id, account_id, profile_id, enabled, lead_time_minutes, snooze_minutes,
				quiet_hours_start, quiet_hours_end, channels, version, updated_at
			)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 1, $10)
		`
		if _, err := tx.ExecContext(ctx, ins,
			id.NewUUID(), pref.AccountID, pref.ProfileID, pref.Enabled,
			pref.LeadTimeMinutes, pref.SnoozeMinutes, pref.QuietHoursStart, pref.QuietHoursEnd,
			channelsJSON, nowUTC,
		); err != nil {
			return nil, fmt.Errorf("insert reminder preference: %w", err)
		}
		pref.Version = 1
		pref.IsDefault = false
		pref.UpdatedAt = &nowUTC
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &pref, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock reminder preference: %w", err)
	}

	if expectedVersion != currentVersion {
		return nil, fmt.Errorf("%w: expected version %d, got %d", ErrVersionConflict, currentVersion, expectedVersion)
	}

	nextVersion := currentVersion + 1
	const upd = `
		UPDATE reminder_preferences
		SET enabled = $1, lead_time_minutes = $2, snooze_minutes = $3,
			quiet_hours_start = $4, quiet_hours_end = $5, channels = $6,
			version = $7, updated_at = $8
		WHERE account_id = $9 AND profile_id = $10
	`
	if _, err := tx.ExecContext(ctx, upd,
		pref.Enabled, pref.LeadTimeMinutes, pref.SnoozeMinutes,
		pref.QuietHoursStart, pref.QuietHoursEnd, channelsJSON,
		nextVersion, nowUTC, pref.AccountID, pref.ProfileID,
	); err != nil {
		return nil, fmt.Errorf("update reminder preference: %w", err)
	}

	pref.Version = nextVersion
	pref.IsDefault = false
	pref.UpdatedAt = &nowUTC
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &pref, nil
}

func (r *pgReminderRepository) UpsertDevice(ctx context.Context, dev DeviceRegistration, pushToken *string, nowUTC time.Time) (*DeviceRegistration, error) {
	const upsert = `
		INSERT INTO device_registrations (
			id, account_id, device_id, platform, push_token, locale, timezone,
			notifications_enabled, last_seen_at, revoked_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULL)
		ON CONFLICT (account_id, device_id) DO UPDATE SET
			platform = EXCLUDED.platform,
			push_token = COALESCE(EXCLUDED.push_token, device_registrations.push_token),
			locale = EXCLUDED.locale,
			timezone = EXCLUDED.timezone,
			notifications_enabled = EXCLUDED.notifications_enabled,
			last_seen_at = EXCLUDED.last_seen_at,
			revoked_at = NULL
		RETURNING id, (push_token IS NOT NULL AND push_token <> '') AS has_push_token, last_seen_at
	`
	var devRowID string
	var hasToken bool
	var lastSeen time.Time
	err := r.db.QueryRowContext(ctx, upsert,
		id.NewUUID(), dev.AccountID, dev.DeviceID, dev.Platform,
		pushToken, dev.Locale, dev.Timezone, dev.NotificationsEnabled, nowUTC,
	).Scan(&devRowID, &hasToken, &lastSeen)
	if err != nil {
		return nil, fmt.Errorf("upsert device registration: %w", err)
	}
	dev.ID = devRowID
	dev.HasPushToken = hasToken
	dev.LastSeenAt = lastSeen
	dev.RevokedAt = nil
	return &dev, nil
}

func (r *pgReminderRepository) RevokeDevice(ctx context.Context, accountID, deviceID string, nowUTC time.Time) error {
	const upd = `
		UPDATE device_registrations
		SET revoked_at = $1, notifications_enabled = FALSE
		WHERE account_id = $2 AND device_id = $3 AND revoked_at IS NULL
	`
	if _, err := r.db.ExecContext(ctx, upd, nowUTC, accountID, deviceID); err != nil {
		return fmt.Errorf("revoke device registration: %w", err)
	}
	return nil
}
