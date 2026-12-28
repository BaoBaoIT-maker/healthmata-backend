package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"healthmata/internal/config"
	"healthmata/internal/medication/model"
)

// BuildBatchInsertOccurrencesQuery builds a single multi-row PostgreSQL INSERT statement
// for a slice of dose occurrences to avoid N+1 sequential round-trips over cloud DB links.
func BuildBatchInsertOccurrencesQuery(occurrences []model.DoseOccurrence) (string, []any) {
	if len(occurrences) == 0 {
		return "", nil
	}
	const colsPerRow = 9
	var sb strings.Builder
	sb.WriteString(`INSERT INTO dose_occurrences (id, schedule_id, schedule_version, profile_id, scheduled_at, timezone, status, version, created_at) VALUES `)
	args := make([]any, 0, len(occurrences)*colsPerRow)
	for i, occ := range occurrences {
		if i > 0 {
			sb.WriteByte(',')
		}
		base := i*colsPerRow + 1
		fmt.Fprintf(&sb, "($%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d,$%d)",
			base, base+1, base+2, base+3, base+4, base+5, base+6, base+7, base+8,
		)
		args = append(args,
			occ.ID,
			occ.ScheduleID,
			occ.ScheduleVersion,
			occ.ProfileID,
			occ.ScheduledAt,
			occ.Timezone,
			occ.Status,
			occ.Version,
			occ.CreatedAt,
		)
	}
	return sb.String(), args
}

func batchInsertDoseOccurrencesTx(ctx context.Context, tx *sql.Tx, occurrences []model.DoseOccurrence) error {
	const chunkSize = config.MedicationBatchInsertChunkSize
	for start := 0; start < len(occurrences); start += chunkSize {
		end := start + chunkSize
		if end > len(occurrences) {
			end = len(occurrences)
		}
		query, args := BuildBatchInsertOccurrencesQuery(occurrences[start:end])
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("batch insert occurrences failed: %w", err)
		}
	}
	return nil
}
