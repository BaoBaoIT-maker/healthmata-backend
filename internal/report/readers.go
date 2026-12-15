package report

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"
	_ "time/tzdata"

	"healthmata/internal/config"
	"healthmata/internal/health"
	"healthmata/internal/health/catalog"
	"healthmata/pkg/locale"
)

const (
	shortSleepCooccurThresholdHours = 5.0
	dateLayoutYMD                   = "2006-01-02"
)

type sqlHealthSnapshotReader struct {
	healthSvc  health.Service
	healthRepo health.Repository
}

// NewSQLHealthSnapshotReader reuses Flow 04's deterministic analysis service and loads grounded source IDs.
func NewSQLHealthSnapshotReader(healthSvc health.Service, healthRepo health.Repository) HealthSnapshotReader {
	return &sqlHealthSnapshotReader{
		healthSvc:  healthSvc,
		healthRepo: healthRepo,
	}
}

func (r *sqlHealthSnapshotReader) ReadHealthSnapshot(ctx context.Context, actorID, profileID string, periodDays int, endDateStr, locName string) (*HealthSnapshotData, error) {
	analysis, err := r.healthSvc.GetAnalysis(ctx, actorID, profileID, periodDays, endDateStr, locale.Normalize(locName))
	if err != nil {
		return nil, err
	}

	loc, err := time.LoadLocation(analysis.Timezone)
	if err != nil {
		loc = time.UTC
	}
	fromDay, _ := time.ParseInLocation(dateLayoutYMD, analysis.FromDate, loc)
	toDay, _ := time.ParseInLocation(dateLayoutYMD, analysis.ToDate, loc)
	endExclusive := toDay.AddDate(0, 0, 1)

	sourceData, err := r.healthRepo.LoadPeriodSourceData(ctx, profileID, fromDay.UTC(), endExclusive.UTC())
	if err != nil {
		return nil, err
	}

	sourceSet := map[string]bool{}
	shortSleepDays := map[string]bool{}
	shortSleepSources := map[string]bool{}
	highStressSymptomDays := map[string]bool{}
	highStressSymptomSources := map[string]bool{}

	for _, ch := range sourceData.Checkins {
		sourceSet[ch.Record.ID] = true
		dayKey := ch.Record.RecordedForAt.In(loc).Format(dateLayoutYMD)

		var sleepHours *float64
		var stress *float64
		var symptom *string
		for _, a := range ch.Answers {
			if a.Skipped {
				continue
			}
			switch a.QuestionID {
			case catalog.QuestionSleepHours:
				sleepHours = a.NumericValue
			case catalog.QuestionStress:
				stress = a.NumericValue
			case catalog.QuestionSymptom:
				symptom = a.AnswerCode
			}
		}

		hasSym := symptom != nil && *symptom != catalog.SymptomNone
		if hasSym && sleepHours != nil && *sleepHours <= shortSleepCooccurThresholdHours {
			shortSleepDays[dayKey] = true
			shortSleepSources[ch.Record.ID] = true
		}
		if hasSym && stress != nil && *stress >= config.HighStressThreshold {
			highStressSymptomDays[dayKey] = true
			highStressSymptomSources[ch.Record.ID] = true
		}
	}

	for _, m := range sourceData.Measurements {
		sourceSet[m.ID] = true
	}

	var cooccurrences []CooccurrenceSignal
	if len(shortSleepDays) > 0 {
		cooccurrences = append(cooccurrences, CooccurrenceSignal{
			Pattern:   "symptom_with_short_sleep",
			MatchDays: len(shortSleepDays),
			SourceIDs: sortedKeys(shortSleepSources),
		})
	}
	if len(highStressSymptomDays) > 0 {
		cooccurrences = append(cooccurrences, CooccurrenceSignal{
			Pattern:   "symptom_with_high_stress",
			MatchDays: len(highStressSymptomDays),
			SourceIDs: sortedKeys(highStressSymptomSources),
		})
	}

	return &HealthSnapshotData{
		Analysis:              *analysis,
		ObservedCooccurrences: cooccurrences,
		SourceIDs:             sortedKeys(sourceSet),
	}, nil
}

type sqlMedicationSnapshotReader struct {
	db *sql.DB
}

// NewSQLMedicationSnapshotReader reads medication schedule and dose occurrence counts for a report period.
func NewSQLMedicationSnapshotReader(db *sql.DB) MedicationSnapshotReader {
	return &sqlMedicationSnapshotReader{db: db}
}

func (r *sqlMedicationSnapshotReader) ReadMedicationSnapshot(ctx context.Context, profileID string, startUTC, endUTC time.Time) (*MedicationSnapshotData, error) {
	const schedQ = `
		SELECT id::text
		FROM medication_schedules
		WHERE profile_id = $1 AND status = 'ACTIVE'
	`
	schedRows, err := r.db.QueryContext(ctx, schedQ, profileID)
	if err != nil {
		return nil, fmt.Errorf("query medication schedules for report: %w", err)
	}
	defer schedRows.Close()

	sourceSet := map[string]bool{}
	schedulesCount := 0
	for schedRows.Next() {
		var id string
		if err := schedRows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan schedule id: %w", err)
		}
		schedulesCount++
		sourceSet[id] = true
	}
	if err := schedRows.Err(); err != nil {
		return nil, err
	}

	const occQ = `
		SELECT id, status
		FROM dose_occurrences
		WHERE profile_id = $1 AND scheduled_at >= $2 AND scheduled_at < $3
	`
	occRows, err := r.db.QueryContext(ctx, occQ, profileID, startUTC, endUTC)
	if err != nil {
		return nil, fmt.Errorf("query dose occurrences for report: %w", err)
	}
	defer occRows.Close()

	out := &MedicationSnapshotData{
		SchedulesCount: schedulesCount,
	}
	for occRows.Next() {
		var occID, status string
		if err := occRows.Scan(&occID, &status); err != nil {
			return nil, fmt.Errorf("scan dose occurrence: %w", err)
		}
		out.TotalOccurrences++
		sourceSet[occID] = true
		switch status {
		case "TAKEN":
			out.TakenCount++
		case "SKIPPED":
			out.SkippedCount++
		default:
			out.PendingCount++
		}
	}
	if err := occRows.Err(); err != nil {
		return nil, err
	}
	out.SourceIDs = sortedKeys(sourceSet)
	return out, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
