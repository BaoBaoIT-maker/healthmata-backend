package privacy

import (
	"time"

	"healthmata/pkg/locale"
)

const (
	ExportScopeAll        = "ALL"
	ExportScopeMedication = "MEDICATION"
	ExportScopeHealth     = "HEALTH"

	ExportFormatJSON = "JSON"

	ExportStatusQueued     = "QUEUED"
	ExportStatusProcessing = "PROCESSING"
	ExportStatusReady      = "READY"
	ExportStatusFailed     = "FAILED"
	ExportStatusExpired    = "EXPIRED"
	ExportStatusRevoked    = "REVOKED"

	DeletionStatusReceived   = "RECEIVED"
	DeletionStatusProcessing = "PROCESSING"
	DeletionStatusCompleted  = "COMPLETED"
	DeletionStatusFailed     = "FAILED"

	StoreStatusPending   = "PENDING"
	StoreStatusProcessed = "PROCESSED"
	StoreStatusFailed    = "FAILED"

	UserStatusActive   = "active"
	UserStatusDisabled = "disabled"
	UserStatusDeleted  = "deleted"

	RoleOwner     = "OWNER"
	RoleCaregiver = "CAREGIVER"

	OperationScopePrivacy = "PRIVACY"
	OpStatusSucceeded     = "SUCCEEDED"

	CommandCreateExport          = "CREATE_PRIVACY_EXPORT"
	CommandCreateDeletionRequest = "CREATE_DELETION_REQUEST"

	ExportSchemaVersion = "1.0"
	ExportDisclaimerVI  = "Tệp xuất dữ liệu gốc (không phải báo cáo y khoa). Dữ liệu chỉ lưu trên thiết bị và chưa đồng bộ sẽ không có trong tệp. Ngày thiếu được giữ nguyên, không đổi thành 0 hoặc bỏ lỡ."
	ExportDisclaimerEN  = "Raw user data export (not a medical report). Data stored only on device and not yet synced is excluded. Missing days are preserved as absent, never converted to 0 or missed."
)

// LocalizeExportDisclaimer returns the export manifest disclaimer matching the requested locale.
func LocalizeExportDisclaimer(loc string) string {
	if locale.Normalize(loc) == locale.LocaleEN {
		return ExportDisclaimerEN
	}
	return ExportDisclaimerVI
}

// ExportJob represents a row in privacy_export_jobs (3NF: owner AccountID derived via profiles.owner_account_id).
type ExportJob struct {
	ID                string
	AccountID         string // populated from profiles.owner_account_id JOIN
	ProfileID         string
	Scope             string
	Format            string
	Locale            string
	FromDate          string
	ToDate            string
	Timezone          string
	CutoffAt          time.Time
	Status            string
	MedicationCount   int
	DoseEventCount    int
	HealthRecordCount int
	ArtifactSHA256    string
	ErrorCode         string
	ErrorMessage      string
	ExpiresAt         *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
	CompletedAt       *time.Time
}

// DeletionRequest represents a row in privacy_deletion_requests (atomic 3-store tracking).
type DeletionRequest struct {
	ID                 string
	AccountID          *string
	TrackingCode       string
	TrackingTokenHash  string
	Status             string
	StoreAccountStatus string
	StoreHealthStatus  string
	StoreFilesStatus   string
	ErrorCode          string
	ErrorMessage       string
	RequestedAt        time.Time
	UpdatedAt          time.Time
	CompletedAt        *time.Time
}

// ExportManifest describes the exact snapshot scope and counts embedded in the downloadable JSON file.
type ExportManifest struct {
	SchemaVersion         string    `json:"schema_version"`
	ExportID              string    `json:"export_id"`
	OwnerProfileID        string    `json:"owner_profile_id"`
	Scope                 string    `json:"scope"`
	Format                string    `json:"format"`
	Locale                string    `json:"locale"`
	FromDate              string    `json:"from_date"`
	ToDate                string    `json:"to_date"`
	Timezone              string    `json:"timezone"`
	CutoffAt              time.Time `json:"cutoff_at"`
	MedicationCount       int       `json:"medication_count"`
	DoseEventCount        int       `json:"dose_event_count"`
	HealthRecordCount     int       `json:"health_record_count"`
	CheckinAnswerCount    int       `json:"checkin_answer_count"`
	HealthRevisionCount   int       `json:"health_revision_count"`
	Notes                 string    `json:"notes"`
}

// ExportedMedication captures raw medication schedule & revision data without third-party emails/tokens.
type ExportedMedication struct {
	ScheduleID     string    `json:"schedule_id"`
	Status         string    `json:"status"`
	Version        int       `json:"version"`
	MedicationName string    `json:"medication_name"`
	Instructions   string    `json:"instructions,omitempty"`
	RecurrenceType string    `json:"recurrence_type"`
	RecurrenceRule any       `json:"recurrence_rule"`
	Timezone       string    `json:"timezone"`
	EffectiveAt    time.Time `json:"effective_at"`
	AuthoredByRole string    `json:"authored_by_role"`
}

// ExportedDoseEvent captures raw dose confirmation/amendment logs without third-party PII.
type ExportedDoseEvent struct {
	EventID         string     `json:"event_id"`
	OccurrenceID    string     `json:"occurrence_id"`
	ScheduleID      string     `json:"schedule_id"`
	EventType       string     `json:"event_type"`
	ScheduledAt     time.Time  `json:"scheduled_at"`
	ReportedTakenAt *time.Time `json:"reported_taken_at,omitempty"`
	RecordedAt      time.Time  `json:"recorded_at"`
	Note            string     `json:"note,omitempty"`
	AuthoredByRole  string     `json:"authored_by_role"`
}

// ExportedHealthRecord captures raw check-in or manual measurement records without third-party PII.
type ExportedHealthRecord struct {
	RecordID       string    `json:"record_id"`
	RecordType     string    `json:"record_type"`
	MetricType     string    `json:"metric_type"`
	ValuePrimary   *float64  `json:"value_primary,omitempty"`
	ValueSecondary *float64  `json:"value_secondary,omitempty"`
	Unit           string    `json:"unit,omitempty"`
	Note           string    `json:"note,omitempty"`
	Source         string    `json:"source"`
	Version        int       `json:"version"`
	RecordedForAt  time.Time `json:"recorded_for_at"`
	CreatedAt      time.Time `json:"created_at"`
	AuthoredByRole string    `json:"authored_by_role"`
}

// ExportedCheckinAnswer captures raw Flow 04 check-in answers without third-party PII.
type ExportedCheckinAnswer struct {
	SessionID      string    `json:"session_id"`
	QuestionID     string    `json:"question_id"`
	AnswerCode     *string   `json:"answer_code,omitempty"`
	NumericValue   *float64  `json:"numeric_value,omitempty"`
	Unit           string    `json:"unit,omitempty"`
	Skipped        bool      `json:"skipped"`
	Provenance     string    `json:"provenance"`
	AnsweredAt     time.Time `json:"answered_at"`
	AuthoredByRole string    `json:"authored_by_role"`
}

// ExportedHealthRevision captures immutable measurement revision history without third-party PII.
type ExportedHealthRevision struct {
	RevisionID     string    `json:"revision_id"`
	HealthRecordID string    `json:"health_record_id"`
	Version        int       `json:"version"`
	Reason         string    `json:"reason,omitempty"`
	PreviousValue  any       `json:"previous_value,omitempty"`
	NewValue       any       `json:"new_value,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	AuthoredByRole string    `json:"authored_by_role"`
}

// ExportBundle is the full downloadable JSON artifact returned by GET /privacy/exports/:exportId/download.
type ExportBundle struct {
	Manifest        ExportManifest           `json:"manifest"`
	Medications     []ExportedMedication     `json:"medications"`
	DoseEvents      []ExportedDoseEvent      `json:"dose_events"`
	HealthRecords   []ExportedHealthRecord   `json:"health_records"`
	CheckinAnswers  []ExportedCheckinAnswer  `json:"checkin_answers"`
	HealthRevisions []ExportedHealthRevision `json:"health_revisions"`
}

// UserAuthInfo carries minimal account auth fields for re-auth verification before deletion.
type UserAuthInfo struct {
	ID           string
	Status       string
	PasswordHash string
}

// DeletionImpact summarizes what will be affected when an account requests deletion (s21).
type DeletionImpact struct {
	OwnedProfilesCount  int  `json:"owned_profiles_count"`
	ActiveGrantsCount   int  `json:"active_grants_count"`
	OpenInvitesCount    int  `json:"open_invites_count"`
	ActiveExportsCount  int  `json:"active_exports_count"`
	AssignedTasksCount  int  `json:"assigned_tasks_count"`
	RequiresPassword    bool `json:"requires_password"`
	ConfirmPhraseNeeded bool `json:"confirm_phrase_needed"`
	UnsyncedWarning     bool `json:"unsynced_warning"`
}
