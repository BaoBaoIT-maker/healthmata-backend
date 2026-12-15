package report

import (
	"fmt"
	"math"
	"strings"

	"healthmata/internal/config"
)

// forbiddenMedicalTerms blocks probabilistic AI outputs that diagnose conditions or prescribe/alter medications.
var forbiddenMedicalTerms = []string{
	"bạn bị bệnh",
	"chẩn đoán xác định",
	"chẩn đoán mắc",
	"kê đơn",
	"uống thêm thuốc",
	"tăng liều",
	"giảm liều",
	"ngừng thuốc",
	"ngưng dùng thuốc",
	"you are diagnosed with",
	"diagnosis:",
	"prescribe",
	"increase your dose",
	"decrease your dose",
	"stop taking your medication",
}

// OutputValidator enforces the 4 deterministic medical safety & grounding layers on AI report outputs.
type OutputValidator struct{}

// NewOutputValidator constructs a 4-layer deterministic validator.
func NewOutputValidator() *OutputValidator {
	return &OutputValidator{}
}

// Validate checks (1) schema & disclaimer, (2) source_ids grounding, (3) cited_metrics arithmetic match,
// and (4) forbidden diagnostic/prescribing language.
func (v *OutputValidator) Validate(snap ReportSnapshot, sec ReportSections) ValidationResult {
	var failures []string

	// Layer 1: Required schema fields & disclaimer presence
	if strings.TrimSpace(sec.Overview.Summary) == "" || strings.TrimSpace(sec.Overview.KeyFocus) == "" {
		failures = append(failures, "overview summary and key_focus are required")
	}
	if len(sec.TrackingPlan.Next7Days) == 0 {
		failures = append(failures, "tracking_plan.next_7_days must not be empty")
	}
	if len(sec.SpecialistAdvice.DiscussionQuestions) == 0 {
		failures = append(failures, "specialist_next_steps.discussion_questions must not be empty")
	}
	if strings.TrimSpace(sec.SpecialistAdvice.Disclaimer) == "" {
		failures = append(failures, "specialist_next_steps.disclaimer is required")
	}

	// Layer 2: Citation grounding — every source_id cited by AI must exist in frozen snapshot.SourceIDs
	allowedSources := make(map[string]bool, len(snap.SourceIDs))
	for _, id := range snap.SourceIDs {
		allowedSources[id] = true
	}
	for i, sig := range sec.Signals {
		if strings.TrimSpace(sig.Title) == "" || strings.TrimSpace(sig.Detail) == "" {
			failures = append(failures, fmt.Sprintf("signal[%d] title and detail are required", i))
		}
		if len(sig.SourceIDs) == 0 {
			failures = append(failures, fmt.Sprintf("signal[%d] must cite at least one valid source_id", i))
			continue
		}
		for _, sid := range sig.SourceIDs {
			if !allowedSources[sid] {
				failures = append(failures, fmt.Sprintf("signal[%d] cited unknown source_id %q", i, sid))
			}
		}
	}

	// Layer 3: Arithmetic consistency against frozen snapshot
	if sec.CitedMetrics.PeriodDays != snap.PeriodDays {
		failures = append(failures, fmt.Sprintf("cited period_days (%d) != snapshot (%d)", sec.CitedMetrics.PeriodDays, snap.PeriodDays))
	}
	if snap.Health != nil {
		expectedAnswered := snap.Health.Analysis.Coverage.AnsweredDays
		if sec.CitedMetrics.AnsweredDays != expectedAnswered {
			failures = append(failures, fmt.Sprintf("cited answered_days (%d) != snapshot (%d)", sec.CitedMetrics.AnsweredDays, expectedAnswered))
		}
		expectedSleep := snap.Health.Analysis.SummaryStats.AvgSleepHours
		if expectedSleep != nil && sec.CitedMetrics.AvgSleepHours != nil {
			if math.Abs(*expectedSleep-*sec.CitedMetrics.AvgSleepHours) > config.ReportMetricMatchTolerance {
				failures = append(failures, fmt.Sprintf("cited avg_sleep_hours (%.1f) != snapshot (%.1f)", *sec.CitedMetrics.AvgSleepHours, *expectedSleep))
			}
		}
	}

	// Layer 4: Medical safety boundary — no diagnoses or medication dosage changes
	combined := collectAllNarrativeText(sec)
	lower := strings.ToLower(combined)
	for _, term := range forbiddenMedicalTerms {
		if strings.Contains(lower, term) {
			failures = append(failures, fmt.Sprintf("forbidden medical claim detected: %q", term))
		}
	}

	return ValidationResult{
		Passed:   len(failures) == 0,
		Failures: failures,
	}
}

func collectAllNarrativeText(sec ReportSections) string {
	var b strings.Builder
	b.WriteString(sec.Overview.Summary)
	b.WriteByte(' ')
	b.WriteString(sec.Overview.KeyFocus)
	b.WriteByte(' ')
	for _, sig := range sec.Signals {
		b.WriteString(sig.Title)
		b.WriteByte(' ')
		b.WriteString(sig.Detail)
		b.WriteByte(' ')
	}
	for _, item := range sec.TrackingPlan.Next7Days {
		b.WriteString(item)
		b.WriteByte(' ')
	}
	for _, item := range sec.TrackingPlan.LongerTerm {
		b.WriteString(item)
		b.WriteByte(' ')
	}
	for _, q := range sec.SpecialistAdvice.DiscussionQuestions {
		b.WriteString(q)
		b.WriteByte(' ')
	}
	return b.String()
}
