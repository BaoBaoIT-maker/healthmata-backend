package report

import (
	"context"
	"time"

	"healthmata/internal/health"
)

const (
	StatusQueued     = "QUEUED"
	StatusGenerating = "GENERATING"
	StatusValidating = "VALIDATING"
	StatusReady      = "READY"
	StatusFailed     = "FAILED"

	GenerationSourceGemini   = "GEMINI"
	GenerationSourceTemplate = "TEMPLATE_FALLBACK"

	PromptVersionReportV1 = "report-v1"
	SchemaVersionReportV1 = "report-schema-v1"

	OperationScopeReport = "REPORT"
	CommandCreateReport  = "CREATE_REPORT"
	CommandRetryReport   = "RETRY_REPORT"

	TemplateStandard   = "STANDARD"
	TemplateFamilyPlus = "FAMILY_PLUS"
)

// EntitlementChecker abstracts optional Plus feature gating (SOLID DIP, implemented by internal/billing).
type EntitlementChecker interface {
	HasFeature(ctx context.Context, accountID, featureCode string) (bool, error)
}

// ReportScope configures which data domains are frozen into the report snapshot.
type ReportScope struct {
	Health     bool `json:"health"`
	Medication bool `json:"medication"`
}

// CooccurrenceSignal records a deterministic co-occurring pattern and its exact source record IDs.
type CooccurrenceSignal struct {
	Pattern   string   `json:"pattern"`
	MatchDays int      `json:"matched_days"`
	SourceIDs []string `json:"source_ids"`
}

// HealthSnapshotData holds deterministic health metrics and grounded co-occurrences for a period.
type HealthSnapshotData struct {
	Analysis              health.AnalysisResponse `json:"analysis"`
	ObservedCooccurrences []CooccurrenceSignal    `json:"observed_cooccurrences"`
	SourceIDs             []string                `json:"source_ids"`
}

// MedicationSnapshotData holds deterministic medication adherence counts for a period (no missed-dose inference).
type MedicationSnapshotData struct {
	SchedulesCount   int      `json:"schedules_count"`
	TotalOccurrences int      `json:"total_occurrences"`
	TakenCount       int      `json:"taken_count"`
	SkippedCount     int      `json:"skipped_count"`
	PendingCount     int      `json:"pending_count"`
	SourceIDs        []string `json:"source_ids"`
}

// ReportSnapshot is the immutable calculation bundle frozen at report creation time.
type ReportSnapshot struct {
	ProfileID  string                  `json:"profile_id"`
	PeriodDays int                     `json:"period_days"`
	FromDate   string                  `json:"from_date"`
	ToDate     string                  `json:"to_date"`
	Timezone   string                  `json:"timezone"`
	Template   string                  `json:"template,omitempty"`
	Scope      ReportScope             `json:"scope"`
	Health     *HealthSnapshotData     `json:"health,omitempty"`
	Medication *MedicationSnapshotData `json:"medication,omitempty"`
	SourceIDs  []string                `json:"source_ids"`
}

// HealthSnapshotReader abstracts deterministic health snapshot extraction (SOLID ISP/DIP).
type HealthSnapshotReader interface {
	ReadHealthSnapshot(ctx context.Context, actorID, profileID string, periodDays int, endDateStr, loc string) (*HealthSnapshotData, error)
}

// MedicationSnapshotReader abstracts deterministic medication adherence extraction (SOLID ISP/DIP).
type MedicationSnapshotReader interface {
	ReadMedicationSnapshot(ctx context.Context, profileID string, startUTC, endUTC time.Time) (*MedicationSnapshotData, error)
}

// CitedMetrics captures key numbers echoed by AI so the validator can verify arithmetic consistency.
type CitedMetrics struct {
	PeriodDays    int      `json:"period_days"`
	AnsweredDays  int      `json:"answered_days"`
	AvgSleepHours *float64 `json:"avg_sleep_hours,omitempty"`
}

// OverviewSection summarizes key findings and tracking focus.
type OverviewSection struct {
	Summary  string `json:"summary"`
	KeyFocus string `json:"key_focus"`
}

// SignalFactorItem describes an observed co-occurring pattern grounded with valid source IDs.
type SignalFactorItem struct {
	Title         string   `json:"title"`
	Detail        string   `json:"detail"`
	SourceIDs     []string `json:"source_ids"`
	NeedsMoreData bool     `json:"needs_more_data"`
}

// TrackingPlanSection suggests concrete logging improvements for the next 7 days and longer term.
type TrackingPlanSection struct {
	Next7Days  []string `json:"next_7_days"`
	LongerTerm []string `json:"longer_term"`
}

// SpecialistNextStepsSection provides neutral questions for a healthcare professional plus required disclaimer.
type SpecialistNextStepsSection struct {
	DiscussionQuestions []string `json:"discussion_questions"`
	Disclaimer          string   `json:"disclaimer"`
}

// ReportSections holds the 4 structured narrative sections plus cited metrics for validation.
type ReportSections struct {
	CitedMetrics     CitedMetrics               `json:"cited_metrics"`
	Overview         OverviewSection            `json:"overview"`
	Signals          []SignalFactorItem         `json:"signals_and_cooccurring_factors"`
	TrackingPlan     TrackingPlanSection        `json:"tracking_plan"`
	SpecialistAdvice SpecialistNextStepsSection `json:"specialist_next_steps"`
}

// ValidationResult stores the outcome of the 4-layer medical safety & grounding check.
type ValidationResult struct {
	Passed   bool     `json:"passed"`
	Failures []string `json:"failures,omitempty"`
}

// ReportJob represents a persisted Flow 12 report job and its immutable snapshot.
type ReportJob struct {
	ID                string         `json:"id"`
	ProfileID         string         `json:"profile_id"`
	ActorAccountID    string         `json:"actor_account_id"`
	PeriodDays        int            `json:"period_days"`
	FromDate          string         `json:"from_date"`
	ToDate            string         `json:"to_date"`
	Timezone          string         `json:"timezone"`
	DefaultLocale     string         `json:"default_locale"`
	IncludeHealth     bool           `json:"include_health"`
	IncludeMedication bool           `json:"include_medication"`
	Status            string         `json:"status"`
	Snapshot          ReportSnapshot `json:"snapshot"`
	SourceIDs         []string       `json:"source_ids"`
	ErrorCode         string         `json:"error_code,omitempty"`
	ErrorMessage      string         `json:"error_message,omitempty"`
	Version           int            `json:"version"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	CompletedAt       *time.Time     `json:"completed_at,omitempty"`
}

// AIReportGeneration stores one localized narrative output generated from a frozen ReportSnapshot.
type AIReportGeneration struct {
	ID               string           `json:"id"`
	ReportID         string           `json:"report_id"`
	Locale           string           `json:"locale"`
	GenerationSource string           `json:"generation_source"`
	ModelVersion     string           `json:"model_version,omitempty"`
	PromptVersion    string           `json:"prompt_version"`
	SchemaVersion    string           `json:"schema_version"`
	InputHash        string           `json:"input_hash"`
	Sections         ReportSections   `json:"sections"`
	Validation       ValidationResult `json:"validation_result"`
	CreatedAt        time.Time        `json:"created_at"`
}

// CreateReportRequest defines the input for POST /profiles/:profileId/reports.
type CreateReportRequest struct {
	PeriodDays int          `json:"period_days"`
	EndDate    string       `json:"end_date"`
	Locale     string       `json:"locale"`
	Template   string       `json:"template,omitempty"`
	Scope      *ReportScope `json:"scope"`
}

// CreateReportAcceptedResponse is returned immediately with 202 Accepted.
type CreateReportAcceptedResponse struct {
	OperationID string `json:"operation_id"`
	ReportID    string `json:"report_id"`
	ProfileID   string `json:"profile_id"`
	Status      string `json:"status"`
	PeriodDays  int    `json:"period_days"`
	FromDate    string `json:"from_date"`
	ToDate      string `json:"to_date"`
	Locale      string `json:"locale"`
}

// ReportDetailResponse returns job status, snapshot data, localized narrative sections, and provenance.
type ReportDetailResponse struct {
	ReportID    string          `json:"report_id"`
	ProfileID   string          `json:"profile_id"`
	Status      string          `json:"status"`
	Locale      string          `json:"locale"`
	PeriodDays  int             `json:"period_days"`
	FromDate    string          `json:"from_date"`
	ToDate      string          `json:"to_date"`
	Timezone    string          `json:"timezone"`
	Snapshot    *ReportSnapshot `json:"snapshot,omitempty"`
	Sections    *ReportSections `json:"sections,omitempty"`
	Provenance  *struct {
		GenerationSource string           `json:"generation_source"`
		ModelVersion     string           `json:"model_version,omitempty"`
		PromptVersion    string           `json:"prompt_version"`
		SchemaVersion    string           `json:"schema_version"`
		Validation       ValidationResult `json:"validation_result"`
		SourceIDs        []string         `json:"source_ids"`
	} `json:"provenance,omitempty"`
	ErrorCode    string     `json:"error_code,omitempty"`
	ErrorMessage string     `json:"error_message,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
}

// ReportSummaryItem represents one row in GET /profiles/:profileId/reports (s32).
type ReportSummaryItem struct {
	ReportID          string     `json:"report_id"`
	PeriodDays        int        `json:"period_days"`
	FromDate          string     `json:"from_date"`
	ToDate            string     `json:"to_date"`
	Status            string     `json:"status"`
	DefaultLocale     string     `json:"default_locale"`
	IncludeHealth     bool       `json:"include_health"`
	IncludeMedication bool       `json:"include_medication"`
	CreatedAt         time.Time  `json:"created_at"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
}

// ReportListResponse wraps cursor-paginated report jobs.
type ReportListResponse struct {
	Items      []ReportSummaryItem `json:"items"`
	NextCursor *string             `json:"next_cursor"`
	HasMore    bool                `json:"has_more"`
}
