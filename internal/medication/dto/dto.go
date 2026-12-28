package dto

import "encoding/json"

// RecurrenceRule encapsulates the schedule recurrence frequency and timing rules.
type RecurrenceRule struct {
	Type        string   `json:"type"`                   // "DAILY", "WEEKDAYS", "ONE_TIME"
	LocalTimes  []string `json:"local_times"`            // e.g. ["08:00"] (format "HH:mm")
	StartDate   string   `json:"start_date"`             // format "YYYY-MM-DD"
	EndDate     *string  `json:"end_date,omitempty"`     // format "YYYY-MM-DD", optional
	DaysOfWeek  []int    `json:"days_of_week,omitempty"` // 1=Mon, ..., 7=Sun (optional for DAILY/ONE_TIME)
}

// CreateScheduleRequest represents the request payload for POST /v1/profiles/{profileId}/medication-schedules.
type CreateScheduleRequest struct {
	MedicationName string         `json:"medication_name"`
	Instructions   string         `json:"instructions,omitempty"`
	Recurrence     RecurrenceRule `json:"recurrence"`
	Timezone       string         `json:"timezone,omitempty"` // Optional: falls back to profile timezone
}

// CreateScheduleResponse represents the successful response 201 body matching Flow 02 contract.
type CreateScheduleResponse struct {
	OperationID       string `json:"operation_id"`
	OperationStatus   string `json:"operation_status"`
	ProfileID         string `json:"profile_id"`
	ScheduleID        string `json:"schedule_id"`
	Version           int    `json:"version"`
	Status            string `json:"status"`
	EffectiveAt       string `json:"effective_at"` // RFC3339 formatted UTC timestamp
	OccurrencesCount  int    `json:"occurrences_count,omitempty"`
}

// EffectivePeriod represents the effective start and optional end dates of the medication schedule.
type EffectivePeriod struct {
	StartDate string  `json:"start_date"`
	EndDate   *string `json:"end_date,omitempty"`
}

// ReminderStatus represents the notification/reminder configuration status for the schedule when reminders apply.
type ReminderStatus struct {
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// ScheduleDetailResponse represents the response payload for GET /v1/profiles/{profileId}/medication-schedules/{scheduleId}.
type ScheduleDetailResponse struct {
	ScheduleID      string          `json:"schedule_id"`
	ProfileID       string          `json:"profile_id"`
	Status          string          `json:"status"` // "ACTIVE", "STOPPED"
	Version         int             `json:"version"`
	MedicationName  string          `json:"medication_name"`
	Instructions    string          `json:"instructions"`
	Recurrence      RecurrenceRule  `json:"recurrence"`
	EffectivePeriod EffectivePeriod `json:"effective_period"`
	Timezone        string          `json:"timezone"`
	EffectiveAt     string          `json:"effective_at"`
	ReminderStatus  *ReminderStatus `json:"reminder_status,omitempty"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
}

// UpdateScheduleRequest represents the payload for PATCH /v1/profiles/{profileId}/medication-schedules/{scheduleId}.
type UpdateScheduleRequest struct {
	ExpectedVersion int             `json:"expected_version"`
	MedicationName  *string         `json:"medication_name,omitempty"`
	Instructions    *string         `json:"instructions,omitempty"`
	Recurrence      *RecurrenceRule `json:"recurrence,omitempty"`
	Timezone        *string         `json:"timezone,omitempty"`
}

// UpdateScheduleResponse represents the successful response body matching Flow 02 PATCH contract.
type UpdateScheduleResponse struct {
	OperationID      string          `json:"operation_id"`
	OperationStatus  string          `json:"operation_status"`
	ProfileID        string          `json:"profile_id"`
	ScheduleID       string          `json:"schedule_id"`
	Version          int             `json:"version"`
	Status           string          `json:"status"`
	EffectiveAt      string          `json:"effective_at"`
	ReminderStatus   *ReminderStatus `json:"reminder_status,omitempty"`
	OccurrencesCount int             `json:"occurrences_count,omitempty"`
}

// PaginationMeta encapsulates metadata about paginated collection results.
type PaginationMeta struct {
	Page       int  `json:"page"`
	Limit      int  `json:"limit"`
	TotalItems int  `json:"total_items"`
	TotalPages int  `json:"total_pages"`
	HasMore    bool `json:"has_more"`
}

// ListSchedulesResponse represents the paginated response payload for GET /v1/profiles/{profileId}/medication-schedules.
type ListSchedulesResponse struct {
	Items      []ScheduleDetailResponse `json:"items"`
	Pagination PaginationMeta           `json:"pagination"`
}

// StopScheduleRequest represents the payload for POST /v1/profiles/{profileId}/medication-schedules/{scheduleId}/stop.
type StopScheduleRequest struct {
	ExpectedVersion int     `json:"expected_version"`
	StoppedAt       *string `json:"stopped_at,omitempty"`
}

// StopScheduleResponse represents the successful response body matching Flow 02 Stop contract.
type StopScheduleResponse struct {
	OperationID      string          `json:"operation_id"`
	OperationStatus  string          `json:"operation_status"`
	ProfileID        string          `json:"profile_id"`
	ScheduleID       string          `json:"schedule_id"`
	Version          int             `json:"version"`
	Status           string          `json:"status"`
	EffectiveAt      string          `json:"effective_at"`
	ReminderStatus   *ReminderStatus `json:"reminder_status,omitempty"`
	OccurrencesCount int             `json:"occurrences_count,omitempty"`
}

// DoseEventSummary represents a concise view of a recorded dose event.
type DoseEventSummary struct {
	EventID         string  `json:"event_id"`
	OccurrenceID    string  `json:"occurrence_id"`
	OperationID     string  `json:"operation_id"`
	ActorAccountID  string  `json:"actor_account_id"`
	Type            string  `json:"type"`
	ReportedTakenAt *string `json:"reported_taken_at,omitempty"`
	RecordedAt      string  `json:"recorded_at"`
	TargetEventID   *string `json:"target_event_id,omitempty"`
	Note            *string `json:"note,omitempty"`
}

// TodayOccurrenceItem represents a single scheduled dose on the Today screen (s04).
type TodayOccurrenceItem struct {
	OccurrenceID    string            `json:"occurrence_id"`
	ScheduleID      string            `json:"schedule_id"`
	ScheduleVersion int               `json:"schedule_version"`
	MedicationName  string            `json:"medication_name"`
	Instructions    string            `json:"instructions"`
	ScheduledAt     string            `json:"scheduled_at"`
	Timezone        string            `json:"timezone"`
	Status          string            `json:"status"`
	ReportStatus    string            `json:"report_status"`
	Version         int               `json:"version"`
	CurrentEvent    *DoseEventSummary `json:"current_event,omitempty"`
	AllowedActions  []string          `json:"allowed_actions"`
}

// TodaySummary represents daily counts on the Today screen (s04).
type TodaySummary struct {
	Total       int `json:"total"`
	Confirmed   int `json:"confirmed"`
	Unconfirmed int `json:"unconfirmed"`
	Skipped     int `json:"skipped"`
}

// TodayHealthSummary provides a compact health check-in/measurement overview for Today screens (s04/s16).
type TodayHealthSummary struct {
	TodayRecordsCount int     `json:"today_records_count"`
	CheckedInToday    bool    `json:"checked_in_today"`
	LatestMetricType  string  `json:"latest_metric_type,omitempty"`
	LatestRecordedAt  *string `json:"latest_recorded_at,omitempty"`
}

// TodayReminderSummary provides the actor's reminder preference state for the profile on Today screens (s04/s16).
type TodayReminderSummary struct {
	Enabled         bool `json:"enabled"`
	LeadTimeMinutes int  `json:"lead_time_minutes"`
}

// TodaySharedSections tells the frontend (s16) whether each domain is shared with the current viewer.
type TodaySharedSections struct {
	Medicine bool `json:"medicine"`
	Health   bool `json:"health"`
}

// TodayResponse represents the response payload for GET /profiles/{profileId}/today.
type TodayResponse struct {
	ProfileID       string                `json:"profile_id"`
	Date            string                `json:"date"`
	Timezone        string                `json:"timezone"`
	SharedSections  *TodaySharedSections  `json:"shared_sections,omitempty"`
	Summary         TodaySummary          `json:"summary"`
	Items           []TodayOccurrenceItem `json:"items"`
	HealthSummary   *TodayHealthSummary   `json:"health_summary,omitempty"`
	ReminderSummary *TodayReminderSummary `json:"reminder_summary,omitempty"`
}

// OccurrenceDetailResponse represents the response payload for GET /profiles/{profileId}/dose-occurrences/{occurrenceId}.
type OccurrenceDetailResponse struct {
	OccurrenceID    string             `json:"occurrence_id"`
	ProfileID       string             `json:"profile_id"`
	ScheduleID      string             `json:"schedule_id"`
	ScheduleVersion int                `json:"schedule_version"`
	MedicationName  string             `json:"medication_name"`
	Instructions    string             `json:"instructions"`
	ScheduledAt     string             `json:"scheduled_at"`
	Timezone        string             `json:"timezone"`
	Status          string             `json:"status"`
	ReportStatus    string             `json:"report_status"`
	Version         int                `json:"version"`
	CurrentEvent    *DoseEventSummary  `json:"current_event,omitempty"`
	Events          []DoseEventSummary `json:"events"`
	AllowedActions  []string           `json:"allowed_actions"`
}

// RecordDoseEventRequest represents the payload for POST /profiles/{profileId}/dose-occurrences/{occurrenceId}/events.
type RecordDoseEventRequest struct {
	Type            string  `json:"type"`
	ExpectedVersion int     `json:"expected_version"`
	ReportedTakenAt *string `json:"reported_taken_at,omitempty"`
	TargetEventID   *string `json:"target_event_id,omitempty"`
	Note            *string `json:"note,omitempty"`
}

// RecordDoseEventResponse represents the 201 Created response matching Flow 03 contract.
type RecordDoseEventResponse struct {
	OperationID       string  `json:"operation_id"`
	OperationStatus   string  `json:"operation_status"`
	ProfileID         string  `json:"profile_id"`
	OccurrenceID      string  `json:"occurrence_id"`
	EventID           string  `json:"event_id"`
	ActorAccountID    string  `json:"actor_account_id"`
	OccurrenceVersion int     `json:"occurrence_version"`
	ScheduledAt       string  `json:"scheduled_at"`
	ReportedTakenAt   *string `json:"reported_taken_at,omitempty"`
	RecordedAt        string  `json:"recorded_at"`
	ReportStatus      string  `json:"report_status"`
	TargetEventID     *string `json:"target_event_id,omitempty"`
}

// DoseHistoryItem represents a single event entry in GET /profiles/{profileId}/dose-history (s13).
type DoseHistoryItem struct {
	EventID         string  `json:"event_id"`
	OccurrenceID    string  `json:"occurrence_id"`
	ScheduleID      string  `json:"schedule_id"`
	ScheduleVersion int     `json:"schedule_version"`
	MedicationName  string  `json:"medication_name"`
	ScheduledAt     string  `json:"scheduled_at"`
	Timezone        string  `json:"timezone"`
	ActorAccountID  string  `json:"actor_account_id"`
	Type            string  `json:"type"`
	ReportedTakenAt *string `json:"reported_taken_at,omitempty"`
	RecordedAt      string  `json:"recorded_at"`
	TargetEventID   *string `json:"target_event_id,omitempty"`
	Note            *string `json:"note,omitempty"`
}

// CursorPaginationMeta holds cursor pagination metadata for history endpoints.
type CursorPaginationMeta struct {
	Limit      int     `json:"limit"`
	NextCursor *string `json:"next_cursor,omitempty"`
	HasMore    bool    `json:"has_more"`
}

// DoseHistoryResponse represents the response payload for GET /profiles/{profileId}/dose-history.
type DoseHistoryResponse struct {
	ProfileID  string               `json:"profile_id"`
	From       string               `json:"from"`
	To         string               `json:"to"`
	Timezone   string               `json:"timezone"`
	Items      []DoseHistoryItem    `json:"items"`
	Pagination CursorPaginationMeta `json:"pagination"`
}

// OperationStatusResponse represents the response payload for GET /operations/{operationId} (s38).
type OperationStatusResponse struct {
	OperationID     string          `json:"operation_id"`
	OperationStatus string          `json:"operation_status"`
	ResourceScope   string          `json:"resource_scope"`
	CommandType     string          `json:"command_type"`
	Result          json.RawMessage `json:"result,omitempty"`
	CreatedAt       string          `json:"created_at"`
}
