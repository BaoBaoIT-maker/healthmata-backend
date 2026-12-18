package health

import (
	"time"

	"healthmata/internal/health/catalog"
)

// CreateCheckinSessionRequest starts or resumes a check-in session.
type CreateCheckinSessionRequest struct {
	Locale string `json:"locale"`
}

// SubmitAnswerRequest records or updates one question answer inside a draft session.
type SubmitAnswerRequest struct {
	QuestionID      string   `json:"question_id" binding:"required"`
	AnswerCode      *string  `json:"answer_code"`
	NumericValue    *float64 `json:"numeric_value"`
	Skipped         bool     `json:"skipped"`
	ExpectedVersion int      `json:"expected_version" binding:"required,min=1"`
	Locale          string   `json:"locale"`
}

// BatchAnswerItem represents a single question answer inside SubmitBatchAnswersRequest.
type BatchAnswerItem struct {
	QuestionID   string   `json:"question_id" binding:"required"`
	AnswerCode   *string  `json:"answer_code"`
	NumericValue *float64 `json:"numeric_value"`
	Skipped      bool     `json:"skipped"`
}

// SubmitBatchAnswersRequest records multiple answers atomically (e.g., all 6-7 Core anchors or all follow-ups).
type SubmitBatchAnswersRequest struct {
	Answers         []BatchAnswerItem `json:"answers" binding:"required,min=1"`
	ExpectedVersion int               `json:"expected_version" binding:"required,min=1"`
	Locale          string            `json:"locale"`
}

// SubmitCheckinRequest finalizes a draft session.
type SubmitCheckinRequest struct {
	ExpectedVersion int     `json:"expected_version" binding:"required,min=1"`
	ReportedAt      *string `json:"reported_at"`
	Locale          string  `json:"locale"`
}

// CreateMeasurementRequest creates a new manual measurement record.
type CreateMeasurementRequest struct {
	MetricType     string   `json:"metric_type" binding:"required"`
	ValuePrimary   *float64 `json:"value_primary" binding:"required"`
	ValueSecondary *float64 `json:"value_secondary"`
	Unit           string   `json:"unit" binding:"required"`
	RecordedForAt  *string  `json:"recorded_for_at"`
	Note           string   `json:"note"`
	Source         string   `json:"source"`
}

// AmendMeasurementRequest edits an existing manual measurement and appends an immutable revision.
type AmendMeasurementRequest struct {
	ExpectedVersion int      `json:"expected_version" binding:"required,min=1"`
	ValuePrimary    *float64 `json:"value_primary"`
	ValueSecondary  *float64 `json:"value_secondary"`
	Unit            *string  `json:"unit"`
	RecordedForAt   *string  `json:"recorded_for_at"`
	Note            *string  `json:"note"`
	Reason          string   `json:"reason"`
}

// LocalizedAnswerSummary represents an answer inside a session or health record detail.
type LocalizedAnswerSummary struct {
	QuestionID   string   `json:"question_id"`
	Prompt       string   `json:"prompt"`
	AnswerCode   *string  `json:"answer_code,omitempty"`
	NumericValue *float64 `json:"numeric_value,omitempty"`
	Unit         string   `json:"unit,omitempty"`
	AnswerLabel  string   `json:"answer_label"`
	Skipped      bool     `json:"skipped"`
}

// CheckinSessionResponse represents the state of a check-in session with localized questions, AI metadata, and progress.
type CheckinSessionResponse struct {
	OperationID          string                      `json:"operation_id,omitempty"`
	SessionID            string                      `json:"session_id"`
	ProfileID            string                      `json:"profile_id"`
	QuestionnaireVersion string                      `json:"questionnaire_version"`
	Status               string                      `json:"status"`
	Version              int                         `json:"version"`
	Locale               string                      `json:"locale"`
	AnsweredCount        int                         `json:"answered_count"`
	TotalActiveQuestions int                         `json:"total_active_questions"`
	ReadyForReview       bool                        `json:"ready_for_review"`
	SelectorSource       string                      `json:"selector_source"`
	AIModelVersion       string                      `json:"ai_model_version,omitempty"`
	PromptVersion        string                      `json:"prompt_version,omitempty"`
	NextQuestion         *catalog.LocalizedQuestion  `json:"next_question,omitempty"`
	AnchorQuestions      []catalog.LocalizedQuestion `json:"anchor_questions,omitempty"`
	FollowupQuestions    []catalog.LocalizedQuestion `json:"followup_questions,omitempty"`
	Answers              []LocalizedAnswerSummary    `json:"answers"`
	ReportedAt           *time.Time                  `json:"reported_at,omitempty"`
}

// SubmitCheckinResponse returns the finalized check-in outcome.
type SubmitCheckinResponse struct {
	OperationID     string     `json:"operation_id,omitempty"`
	SessionID       string     `json:"session_id"`
	ProfileID       string     `json:"profile_id"`
	Status          string     `json:"status"`
	SessionVersion  int        `json:"session_version"`
	HealthRecordID  *string    `json:"health_record_id"`
	RecordVersion   *int       `json:"record_version,omitempty"`
	ReportedAt      time.Time  `json:"reported_at"`
	AnsweredCount   int        `json:"answered_count"`
}

// HealthRecordItem is a normalized item returned in health history listings and details.
type HealthRecordItem struct {
	ID               string                   `json:"id"`
	OperationID      string                   `json:"operation_id,omitempty"`
	ProfileID        string                   `json:"profile_id"`
	ActorAccountID   string                   `json:"actor_account_id"`
	RecordType       string                   `json:"record_type"`
	CheckinSessionID *string                  `json:"checkin_session_id,omitempty"`
	MetricType       string                   `json:"metric_type"`
	ValuePrimary     *float64                 `json:"value_primary,omitempty"`
	ValueSecondary   *float64                 `json:"value_secondary,omitempty"`
	Unit             string                   `json:"unit,omitempty"`
	Note             string                   `json:"note,omitempty"`
	Source           string                   `json:"source"`
	RecordedForAt    time.Time                `json:"recorded_for_at"`
	Version          int                      `json:"version"`
	CreatedAt        time.Time                `json:"created_at"`
	UpdatedAt        time.Time                `json:"updated_at"`
	Answers          []LocalizedAnswerSummary `json:"answers,omitempty"`
	Revisions        []HealthRecordRevision   `json:"revisions,omitempty"`
}

// HealthRecordListResponse wraps cursor-paginated health records.
type HealthRecordListResponse struct {
	Items      []HealthRecordItem `json:"items"`
	NextCursor *string            `json:"next_cursor"`
	HasMore    bool               `json:"has_more"`
}

// AnalysisDailyPoint preserves per-day check-in values; missing dates carry nil pointers.
type AnalysisDailyPoint struct {
	Date            string   `json:"date"`
	Feeling         *float64 `json:"feeling"`
	SleepHours      *float64 `json:"sleep_hours"`
	SleepQuality    *float64 `json:"sleep_quality"`
	ActivityMinutes *float64 `json:"activity_minutes"`
	Stress          *float64 `json:"stress"`
	Symptom         *string  `json:"symptom"`
	Severity        *float64 `json:"severity"`
}

// TrackingScoreSummary carries the prototype 0-100 monitoring score explicitly flagged as a demo metric.
type TrackingScoreSummary struct {
	Score               *int     `json:"score"`
	SleepQualityScore   *float64 `json:"sleep_quality_score"`
	ActivityScore       *float64 `json:"activity_score"`
	FeelingScore        *float64 `json:"feeling_score"`
	RelaxationScore     *float64 `json:"relaxation_score"`
	AvailableComponents int      `json:"available_components"`
	TotalComponents     int      `json:"total_components"`
	IsDemoMetric        bool     `json:"is_demo_metric"`
}

// PeriodComparisonSummary compares current vs previous period metrics when both meet MinComparisonDays.
type PeriodComparisonSummary struct {
	Eligible             bool     `json:"eligible"`
	MinRequiredDays      int      `json:"min_required_days"`
	CurrentAnsweredDays  int      `json:"current_answered_days"`
	PreviousAnsweredDays int      `json:"previous_answered_days"`
	PreviousSleepAvg     *float64 `json:"previous_sleep_avg"`
	SleepDeltaHours      *float64 `json:"sleep_delta_hours"`
	PreviousFeelingAvg   *float64 `json:"previous_feeling_avg"`
	FeelingDelta         *float64 `json:"feeling_delta"`
}

// MeasurementPoint represents a single chronological measurement point for Flow 04 basic charts (s30).
type MeasurementPoint struct {
	ID             string    `json:"id"`
	RecordedForAt  time.Time `json:"recorded_for_at"`
	ValuePrimary   float64   `json:"value_primary"`
	ValueSecondary *float64  `json:"value_secondary,omitempty"`
	Unit           string    `json:"unit"`
	Version        int       `json:"version"`
}

// MeasurementSeries groups measurement points and min/max/avg summary for one metric_type.
type MeasurementSeries struct {
	MetricType string             `json:"metric_type"`
	Unit       string             `json:"unit"`
	Count      int                `json:"count"`
	AvgPrimary *float64           `json:"avg_primary,omitempty"`
	MinPrimary *float64           `json:"min_primary,omitempty"`
	MaxPrimary *float64           `json:"max_primary,omitempty"`
	Points     []MeasurementPoint `json:"points"`
}

// SymptomDayCount reports distinct days a symptom appeared and its localized label.
type SymptomDayCount struct {
	Symptom string `json:"symptom"`
	Label   string `json:"label"`
	Days    int    `json:"days"`
}

// AnalysisResponse serves both Flow 04 (s30, s31) and forms the deterministic calculation base for Flow 12.
type AnalysisResponse struct {
	ProfileID  string `json:"profile_id"`
	Locale     string `json:"locale"`
	Timezone   string `json:"timezone"`
	PeriodDays int    `json:"period_days"`
	FromDate   string `json:"from_date"`
	ToDate     string `json:"to_date"`
	Coverage   struct {
		TotalDays     int `json:"total_days"`
		AnsweredDays  int `json:"answered_days"`
		MissingDays   int `json:"missing_days"`
		CheckinCount  int `json:"checkin_count"`
		SkippedCount  int `json:"skipped_count"`
	} `json:"coverage"`
	SummaryStats struct {
		AvgFeeling         *float64 `json:"avg_feeling"`
		AvgSleepHours      *float64 `json:"avg_sleep_hours"`
		AvgSleepQuality    *float64 `json:"avg_sleep_quality"`
		AvgActivityMinutes *float64 `json:"avg_activity_minutes"`
		AvgStress          *float64 `json:"avg_stress"`
		HighStressDays     int      `json:"high_stress_days"`
		SymptomCooccurDays int      `json:"symptom_with_high_stress_days"`
	} `json:"summary_stats"`
	SymptomDays       []SymptomDayCount       `json:"symptom_days"`
	TrackingScore     TrackingScoreSummary    `json:"tracking_score"`
	PeriodComparison  PeriodComparisonSummary `json:"period_comparison"`
	DailySeries       []AnalysisDailyPoint    `json:"daily_series"`
	MeasurementSeries []MeasurementSeries     `json:"measurement_series"`
}
