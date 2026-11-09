package dto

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
