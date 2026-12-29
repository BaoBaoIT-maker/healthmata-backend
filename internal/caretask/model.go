package caretask

import (
	"time"

	"healthmata/pkg/locale"
)

const (
	StatusPendingAcceptance = "PENDING_ACCEPTANCE"
	StatusAssigned          = "ASSIGNED"
	StatusNeedsReassignment = "NEEDS_REASSIGNMENT"
	StatusCompleted         = "COMPLETED"
	StatusCanceled          = "CANCELED"

	HandoffPending     = "PENDING"
	HandoffAccepted    = "ACCEPTED"
	HandoffDeclined    = "DECLINED"
	HandoffCanceled    = "CANCELED"
	HandoffInvalidated = "INVALIDATED"

	EventTaskCreated        = "TASK_CREATED"
	EventTaskUpdated        = "TASK_UPDATED"
	EventTaskAccepted       = "TASK_ACCEPTED"
	EventTaskDeclined       = "TASK_DECLINED"
	EventTaskReassigned     = "TASK_REASSIGNED"
	EventTaskCompleted      = "TASK_COMPLETED"
	EventTaskCanceled       = "TASK_CANCELED"
	EventAssigneeAccessLost = "ASSIGNEE_ACCESS_LOST"
	EventHandoffRequested   = "HANDOFF_REQUESTED"
	EventHandoffAccepted    = "HANDOFF_ACCEPTED"
	EventHandoffDeclined    = "HANDOFF_DECLINED"
	EventHandoffCanceled    = "HANDOFF_CANCELED"
	EventHandoffInvalidated = "HANDOFF_INVALIDATED"

	OperationScopeCareTask = "CARE_TASK"
	OpStatusSucceeded      = "SUCCEEDED"

	CommandCreateTask     = "CREATE_CARE_TASK"
	CommandUpdateTask     = "UPDATE_CARE_TASK"
	CommandAcceptTask     = "ACCEPT_CARE_TASK"
	CommandDeclineTask    = "DECLINE_CARE_TASK"
	CommandReassignTask   = "REASSIGN_CARE_TASK"
	CommandCompleteTask   = "COMPLETE_CARE_TASK"
	CommandCancelTask     = "CANCEL_CARE_TASK"
	CommandRequestHandoff = "REQUEST_CARE_TASK_HANDOFF"
	CommandAcceptHandoff  = "ACCEPT_CARE_TASK_HANDOFF"
	CommandDeclineHandoff = "DECLINE_CARE_TASK_HANDOFF"
	CommandCancelHandoff  = "CANCEL_CARE_TASK_HANDOFF"
)

var eventSummaryI18n = map[string][2]string{
	EventTaskCreated:        {"Đã tạo việc và gửi lời mời.", "Task created and invitation sent."},
	EventTaskUpdated:        {"Nội dung việc đã được cập nhật.", "Task details were updated."},
	EventTaskAccepted:       {"Người chăm sóc đã nhận việc.", "Caregiver accepted the task."},
	EventTaskDeclined:       {"Người được mời đã từ chối việc.", "Invited caregiver declined the task."},
	EventTaskReassigned:     {"Chủ hồ sơ đã phân công lại việc.", "Owner reassigned the task; awaiting acceptance."},
	EventTaskCompleted:      {"Đã hoàn tất việc (không tự ghi nhận thuốc/sức khỏe).", "Task completed (does not record medication or health data)."},
	EventTaskCanceled:       {"Chủ hồ sơ đã hủy việc.", "Owner canceled the task."},
	EventAssigneeAccessLost: {"Quyền truy cập đã kết thúc; việc cần phân công lại.", "Caregiver access ended; task needs reassignment."},
	EventHandoffRequested:   {"Đã gửi yêu cầu bàn giao; người hiện hành chưa đổi.", "Handoff requested; current assignee remains unchanged until accepted."},
	EventHandoffAccepted:    {"Đã chấp nhận bàn giao; người phụ trách đã chuyển giao.", "Handoff accepted; current assignee transferred."},
	EventHandoffDeclined:    {"Đã từ chối bàn giao; người hiện hành vẫn phụ trách.", "Handoff declined; current assignee remains unchanged."},
	EventHandoffCanceled:    {"Người gửi đã hủy yêu cầu bàn giao.", "Handoff request canceled by sender."},
	EventHandoffInvalidated: {"Yêu cầu bàn giao chờ đã hết hiệu lực.", "Pending handoff was invalidated."},
}

// LocalizeEventSummary renders a localized human-readable summary for an immutable event_type.
func LocalizeEventSummary(eventType, loc string) string {
	pair, ok := eventSummaryI18n[eventType]
	if !ok {
		return eventType
	}
	if locale.Normalize(loc) == locale.LocaleEN {
		return pair[1]
	}
	return pair[0]
}

// CareTask represents a single-assignee coordination task in Flow 11 (s40-s48).
// ProfileOwnerID, CreatorName, and Timezone are derived via JOIN profiles (3NF).
type CareTask struct {
	ID                       string
	ProfileID                string
	ProfileName              string
	ProfileOwnerID           string
	CreatorName              string
	InvitedAssigneeAccountID *string
	InvitedAssigneeName      string
	CurrentAssigneeAccountID *string
	CurrentAssigneeName      string
	Title                    string
	Note                     string
	DueAt                    time.Time
	Timezone                 string
	Status                   string
	Version                  int
	ResolvedAt               *time.Time
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

// Handoff represents a 2-step handoff request between active caregivers (s45, s46, POP17).
type Handoff struct {
	ID                   string     `json:"handoff_id"`
	TaskID               string     `json:"task_id"`
	TaskVersionAtRequest int        `json:"task_version_at_request"`
	FromAccountID        *string    `json:"from_account_id,omitempty"`
	FromName             string     `json:"from_name,omitempty"`
	ToAccountID          *string    `json:"to_account_id,omitempty"`
	ToName               string     `json:"to_name,omitempty"`
	Note                 string     `json:"note"`
	Status               string     `json:"status"`
	CreatedAt            time.Time  `json:"created_at"`
	ResolvedAt           *time.Time `json:"resolved_at,omitempty"`
}

// TaskEvent represents an immutable audit/timeline row for screen s47.
// Summary is localized dynamically at read time based on request locale (never hard-coded in DB).
type TaskEvent struct {
	ID              string    `json:"event_id"`
	TaskID          string    `json:"task_id"`
	EventType       string    `json:"event_type"`
	ActorAccountID  *string   `json:"actor_account_id,omitempty"`
	TargetAccountID *string   `json:"target_account_id,omitempty"`
	TaskVersion     int       `json:"task_version"`
	Summary         string    `json:"summary"`
	CreatedAt       time.Time `json:"created_at"`
}

// ReminderPreferences holds coordination notification preferences for s48 (separate from Flow 08).
type ReminderPreferences struct {
	AccountID       string    `json:"account_id"`
	InviteEnabled   bool      `json:"invite_enabled"`
	DueEnabled      bool      `json:"due_enabled"`
	HandoffEnabled  bool      `json:"handoff_enabled"`
	QuietHoursStart *string   `json:"quiet_hours_start,omitempty"`
	QuietHoursEnd   *string   `json:"quiet_hours_end,omitempty"`
	Version         int       `json:"version"`
	UpdatedAt       time.Time `json:"updated_at"`
}
