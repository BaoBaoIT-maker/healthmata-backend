package model

import (
	"encoding/json"
	"time"
)

// Domain Constants
const (
	// Recurrence types
	RecurrenceDaily    = "DAILY"
	RecurrenceWeekdays = "WEEKDAYS"
	RecurrenceOneTime  = "ONE_TIME"

	// Schedule status
	ScheduleStatusActive  = "ACTIVE"
	ScheduleStatusStopped = "STOPPED"

	// Dose occurrence status
	OccurrenceStatusPending = "PENDING"
	OccurrenceStatusTaken   = "TAKEN"
	OccurrenceStatusSkipped = "SKIPPED"

	// Normalized report statuses matching HM-FLOW-03
	ReportStatusUnconfirmed = "UNCONFIRMED"
	ReportStatusConfirmed   = "CONFIRMED"
	ReportStatusSkipped     = "SKIPPED"

	// Dose event types
	DoseEventConfirmTaken = "CONFIRM_TAKEN"
	DoseEventSkip         = "SKIP"
	DoseEventAmend        = "AMEND"
	DoseEventUnconfirm    = "UNCONFIRM"

	// Operation status
	OperationStatusProcessing = "PROCESSING"
	OperationStatusSucceeded  = "SUCCEEDED"
	OperationStatusRejected   = "REJECTED"

	// Operation command types and scopes
	CommandCreateSchedule           = "CREATE_SCHEDULE"
	CommandUpdateSchedule           = "UPDATE_SCHEDULE"
	CommandStopSchedule             = "STOP_SCHEDULE"
	CommandRecordDoseEvent          = "RECORD_DOSE_EVENT"
	ResourceScopeMedicationSchedule = "medication_schedule"
	ResourceScopeDoseOccurrence     = "dose_occurrence"

	// Cross-module health record type used by Today summary query (s04/s16)
	HealthRecordTypeCheckin = "CHECKIN"

	// Default timezone if profile or payload is empty
	DefaultTimezone = "Asia/Ho_Chi_Minh"

	// Initial version for new entities
	InitialVersion = 1

	// Canonical length of RFC 4122 UUID string
	UUIDLength = 36
)

// Profile represents a patient or subject profile in HealMata.
type Profile struct {
	ID             string    `json:"id"`
	OwnerAccountID string    `json:"owner_account_id"`
	DisplayName    string    `json:"display_name"`
	Timezone       string    `json:"timezone"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// MedicationSchedule represents the active or stopped schedule entity.
type MedicationSchedule struct {
	ID             string    `json:"id"`
	ProfileID      string    `json:"profile_id"`
	CurrentVersion int       `json:"current_version"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// ScheduleRevision represents an immutable version snapshot of a schedule.
type ScheduleRevision struct {
	ID             string          `json:"id"`
	ScheduleID     string          `json:"schedule_id"`
	Version        int             `json:"version"`
	EffectiveAt    time.Time       `json:"effective_at"`
	MedicationName string          `json:"medication_name"`
	Instructions   string          `json:"instructions"`
	RecurrenceType string          `json:"recurrence_type"`
	RecurrenceRule json.RawMessage `json:"recurrence_rule"`
	Timezone       string          `json:"timezone"`
	ActorAccountID string          `json:"actor_account_id"`
	CreatedAt      time.Time       `json:"created_at"`
}

// DoseOccurrence represents a planned dose event derived from a schedule revision.
type DoseOccurrence struct {
	ID              string    `json:"id"`
	ScheduleID      string    `json:"schedule_id"`
	ScheduleVersion int       `json:"schedule_version"`
	ProfileID       string    `json:"profile_id"`
	ScheduledAt     time.Time `json:"scheduled_at"`
	Timezone        string    `json:"timezone"`
	Status          string    `json:"status"`
	Version         int       `json:"version"`
	CreatedAt       time.Time `json:"created_at"`
}

// Operation represents an idempotent mutation tracking record.
type Operation struct {
	ID              string          `json:"id"`
	ActorAccountID  string          `json:"actor_account_id"`
	ProfileID       *string         `json:"profile_id,omitempty"`
	ResourceScope   string          `json:"resource_scope"`
	CommandType     string          `json:"command_type"`
	PayloadHash     string          `json:"payload_hash"`
	Status          string          `json:"status"`
	ResponsePayload json.RawMessage `json:"response_payload"`
	CreatedAt       time.Time       `json:"created_at"`
}

// DoseEvent represents an immutable medication intake confirmation, skip, amendment, or unconfirmation event.
type DoseEvent struct {
	ID              string     `json:"id"`
	OccurrenceID    string     `json:"occurrence_id"`
	ProfileID       string     `json:"profile_id"`
	OperationID     string     `json:"operation_id"`
	ActorAccountID  string     `json:"actor_account_id"`
	EventType       string     `json:"event_type"`
	ReportedTakenAt *time.Time `json:"reported_taken_at,omitempty"`
	RecordedAt      time.Time  `json:"recorded_at"`
	TargetEventID   *string    `json:"target_event_id,omitempty"`
	Note            *string    `json:"note,omitempty"`
}

// IsValidUUID validates whether a string matches the canonical 8-4-4-4-12 UUID format.
func IsValidUUID(u string) bool {
	if len(u) != UUIDLength {
		return false
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
