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
