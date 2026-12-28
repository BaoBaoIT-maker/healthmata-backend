package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"healthmata/internal/medication/dto"
	"healthmata/internal/medication/model"
)

// SQLTodayEnricher loads compact health and reminder summaries for GET /profiles/{profileId}/today (s04/s16).
type SQLTodayEnricher struct {
	db *sql.DB
}

// NewSQLTodayEnricher constructs a PostgreSQL-backed TodayEnricher.
func NewSQLTodayEnricher(db *sql.DB) *SQLTodayEnricher {
	return &SQLTodayEnricher{db: db}
}

// LoadTodayExtras returns lightweight daily health and reminder summaries in a single SQL CTE round-trip.
func (e *SQLTodayEnricher) LoadTodayExtras(ctx context.Context, actorAccountID, profileID string, startUTC, endUTC time.Time) (*dto.TodayHealthSummary, *dto.TodayReminderSummary, error) {
	if e == nil || e.db == nil {
		return nil, nil, nil
	}

	const query = `
		WITH today_hr AS (
			SELECT id, record_type, metric_type, recorded_for_at
			FROM health_records
			WHERE profile_id = $1::uuid AND is_deleted = FALSE
				AND recorded_for_at >= $2 AND recorded_for_at < $3
		),
		latest_hr AS (
			SELECT metric_type, recorded_for_at
			FROM today_hr
			ORDER BY recorded_for_at DESC, id DESC
			LIMIT 1
		)
		SELECT
			(SELECT COUNT(*) FROM today_hr),
			(SELECT COALESCE(BOOL_OR(record_type = $4), FALSE) FROM today_hr),
			lh.metric_type,
			lh.recorded_for_at,
			rp.enabled,
			rp.lead_time_minutes
		FROM (SELECT 1) AS anchor
		LEFT JOIN latest_hr lh ON TRUE
		LEFT JOIN reminder_preferences rp
			ON rp.account_id = $5::uuid AND rp.profile_id = $1::uuid
	`

	var (
		hs           dto.TodayHealthSummary
		latestMetric sql.NullString
		latestAt     sql.NullTime
		remEnabled   sql.NullBool
		remLeadTime  sql.NullInt64
	)
	if err := e.db.QueryRowContext(ctx, query, profileID, startUTC, endUTC, model.HealthRecordTypeCheckin, actorAccountID).Scan(
		&hs.TodayRecordsCount,
		&hs.CheckedInToday,
		&latestMetric,
		&latestAt,
		&remEnabled,
		&remLeadTime,
	); err != nil {
		return nil, nil, fmt.Errorf("load today extras failed: %w", err)
	}

	if latestMetric.Valid {
		hs.LatestMetricType = latestMetric.String
	}
	if latestAt.Valid {
		formatted := latestAt.Time.UTC().Format(time.RFC3339)
		hs.LatestRecordedAt = &formatted
	}

	var rs *dto.TodayReminderSummary
	if remEnabled.Valid {
		rs = &dto.TodayReminderSummary{
			Enabled:         remEnabled.Bool,
			LeadTimeMinutes: int(remLeadTime.Int64),
		}
	}

	return &hs, rs, nil
}
