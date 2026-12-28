package health

import "time"

const (
	SessionStatusDraft     = "DRAFT"
	SessionStatusSubmitted = "SUBMITTED"
	SessionStatusSkipped   = "SKIPPED"

	RecordTypeCheckin     = "CHECKIN"
	RecordTypeMeasurement = "MEASUREMENT"

	MetricCheckin       = "CHECKIN"
	MetricBloodPressure = "BLOOD_PRESSURE"
	MetricHeartRate     = "HEART_RATE"
	MetricWeight        = "WEIGHT"
	MetricTemperature   = "TEMPERATURE"

	UnitBloodPressure = "mmHg"
	UnitHeartRate     = "bpm"
	UnitWeight        = "kg"
	UnitTemperature   = "°C"

	SourceSelfReported = "SELF_REPORTED"

	OperationScopeHealth             = "HEALTH"
	CommandCreateCheckinSession      = "CREATE_CHECKIN_SESSION"
	CommandSubmitCheckinAnswer       = "SUBMIT_CHECKIN_ANSWER"
	CommandSubmitCheckinAnswersBatch = "SUBMIT_CHECKIN_ANSWERS_BATCH"
	CommandSubmitCheckinSession      = "SUBMIT_CHECKIN_SESSION"
	CommandCreateHealthMeasurement   = "CREATE_HEALTH_MEASUREMENT"
	CommandAmendHealthMeasurement    = "AMEND_HEALTH_MEASUREMENT"
)

// MetricSpec defines canonical unit and physiological value bounds for a manual metric.
type MetricSpec struct {
	Unit         string
	RequiresPair bool
	MinPrimary   float64
	MaxPrimary   float64
	MinSecondary float64
	MaxSecondary float64
}

// CheckinSession represents a persisted Flow 04 check-in draft or finalized session with AI audit metadata.
type CheckinSession struct {
	ID                   string     `json:"id"`
	ProfileID            string     `json:"profile_id"`
	ActorAccountID       string     `json:"actor_account_id"`
	QuestionnaireVersion string     `json:"questionnaire_version"`
	Status               string     `json:"status"`
	Version              int        `json:"version"`
	QuestionOrder        []string   `json:"question_order"`
	AISelectedIDs        []string   `json:"ai_selected_ids"`
	AICompleted          bool       `json:"ai_completed"`
	SelectorSource       string     `json:"selector_source"`
	AIModelVersion       string     `json:"ai_model_version,omitempty"`
	PromptVersion        string     `json:"prompt_version,omitempty"`
	ReportedAt           *time.Time `json:"reported_at,omitempty"`
	CreatedAt            time.Time  `json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// CheckinAnswer represents one question answer row inside a check-in session.
type CheckinAnswer struct {
	ID           string    `json:"id"`
	SessionID    string    `json:"session_id"`
	QuestionID   string    `json:"question_id"`
	AnswerCode   *string   `json:"answer_code,omitempty"`
	NumericValue *float64  `json:"numeric_value,omitempty"`
	Unit         string    `json:"unit,omitempty"`
	Skipped      bool      `json:"skipped"`
	Provenance   string    `json:"provenance"`
	AnsweredAt   time.Time `json:"answered_at"`
}

// HealthRecord represents either a finalized check-in summary record or a manual measurement.
type HealthRecord struct {
	ID               string    `json:"id"`
	ProfileID        string    `json:"profile_id"`
	ActorAccountID   string    `json:"actor_account_id"`
	RecordType       string    `json:"record_type"`
	CheckinSessionID *string   `json:"checkin_session_id,omitempty"`
	MetricType       string    `json:"metric_type"`
	ValuePrimary     *float64  `json:"value_primary,omitempty"`
	ValueSecondary   *float64  `json:"value_secondary,omitempty"`
	Unit             string    `json:"unit,omitempty"`
	Note             string    `json:"note,omitempty"`
	Source           string    `json:"source"`
	RecordedForAt    time.Time `json:"recorded_for_at"`
	Version          int       `json:"version"`
	IsDeleted        bool      `json:"-"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// HealthRecordRevision stores an immutable audit diff of a manual measurement edit.
type HealthRecordRevision struct {
	ID              string    `json:"id"`
	HealthRecordID  string    `json:"health_record_id"`
	Version         int       `json:"version"`
	ActorAccountID  string    `json:"actor_account_id"`
	PreviousPayload string    `json:"previous_payload"`
	NewPayload      string    `json:"new_payload"`
	Reason          string    `json:"reason,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

// MeasurementSnapshotPayload is stored inside health_record_revisions JSONB columns.
type MeasurementSnapshotPayload struct {
	MetricType     string    `json:"metric_type"`
	ValuePrimary   *float64  `json:"value_primary,omitempty"`
	ValueSecondary *float64  `json:"value_secondary,omitempty"`
	Unit           string    `json:"unit"`
	Note           string    `json:"note,omitempty"`
	RecordedForAt  time.Time `json:"recorded_for_at"`
}
