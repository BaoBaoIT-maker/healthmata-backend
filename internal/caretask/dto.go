package caretask

import "time"

// CreateTaskRequest represents POST /profiles/:profileId/care-tasks (s41).
type CreateTaskRequest struct {
	Title                    string `json:"title"`
	Note                     string `json:"note"`
	DueAt                    string `json:"due_at"`
	InvitedAssigneeAccountID string `json:"invited_assignee_account_id"`
}

// UpdateTaskRequest represents PATCH /care-tasks/:taskId (s41 edit).
type UpdateTaskRequest struct {
	ExpectedVersion int     `json:"expected_version"`
	Title           *string `json:"title"`
	Note            *string `json:"note"`
	DueAt           *string `json:"due_at"`
}

// VersionedActionRequest carries expected_version for OCC on task/handoff mutations.
type VersionedActionRequest struct {
	ExpectedVersion int `json:"expected_version"`
}

// ReassignTaskRequest represents POST /care-tasks/:taskId/reassign (s42-assign).
type ReassignTaskRequest struct {
	ExpectedVersion          int    `json:"expected_version"`
	InvitedAssigneeAccountID string `json:"invited_assignee_account_id"`
}

// CreateHandoffRequest represents POST /care-tasks/:taskId/handoffs (s45 + POP17).
type CreateHandoffRequest struct {
	ExpectedVersion int    `json:"expected_version"`
	ToAccountID     string `json:"to_account_id"`
	Note            string `json:"note"`
}

// UpdateReminderPreferencesRequest represents PUT /care-tasks/reminder-preferences (s48).
type UpdateReminderPreferencesRequest struct {
	InviteEnabled   bool    `json:"invite_enabled"`
	DueEnabled      bool    `json:"due_enabled"`
	HandoffEnabled  bool    `json:"handoff_enabled"`
	QuietHoursStart *string `json:"quiet_hours_start"`
	QuietHoursEnd   *string `json:"quiet_hours_end"`
}

// TaskItem is the API view of a care task; IsOverdue is computed dynamically (never persisted as status).
type TaskItem struct {
	TaskID                   string     `json:"task_id"`
	ProfileID                string     `json:"profile_id"`
	ProfileName              string     `json:"profile_name,omitempty"`
	CreatorAccountID         *string    `json:"creator_account_id,omitempty"`
	CreatorName              string     `json:"creator_name,omitempty"`
	InvitedAssigneeAccountID *string    `json:"invited_assignee_account_id,omitempty"`
	InvitedAssigneeName      string     `json:"invited_assignee_name,omitempty"`
	CurrentAssigneeAccountID *string    `json:"current_assignee_account_id,omitempty"`
	CurrentAssigneeName      string     `json:"current_assignee_name,omitempty"`
	Title                    string     `json:"title"`
	Note                     string     `json:"note"`
	DueAt                    time.Time  `json:"due_at"`
	Timezone                 string     `json:"timezone"`
	Status                   string     `json:"status"`
	IsOverdue                bool       `json:"is_overdue"`
	Version                  int        `json:"version"`
	ResolvedAt               *time.Time `json:"resolved_at,omitempty"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

// TaskListResponse wraps GET /care-tasks (s40).
type TaskListResponse struct {
	Items []TaskItem `json:"items"`
}

// BoardCounts holds status counts for s44 family coordination board (no caregiver ranking).
type BoardCounts struct {
	PendingAcceptance int `json:"pending_acceptance"`
	Assigned          int `json:"assigned"`
	NeedsReassignment int `json:"needs_reassignment"`
	Completed         int `json:"completed"`
	Canceled          int `json:"canceled"`
	Overdue           int `json:"overdue"`
}

// BoardResponse wraps GET /profiles/:profileId/care-tasks/board (s44).
type BoardResponse struct {
	ProfileID string      `json:"profile_id"`
	Counts    BoardCounts `json:"counts"`
	Items     []TaskItem  `json:"items"`
}

// TaskDetailResponse wraps GET /care-tasks/:taskId (s42 + s47).
type TaskDetailResponse struct {
	Task           TaskItem    `json:"task"`
	PendingHandoff *Handoff    `json:"pending_handoff,omitempty"`
	Events         []TaskEvent `json:"events"`
}

// TaskActionResponse returns the updated task alongside optional operation_id and handoff.
type TaskActionResponse struct {
	OperationID string   `json:"operation_id,omitempty"`
	Task        TaskItem `json:"task"`
	Handoff     *Handoff `json:"handoff,omitempty"`
}

func isOverdue(status string, dueAt, nowUTC time.Time) bool {
	if status == StatusCompleted || status == StatusCanceled {
		return false
	}
	return dueAt.Before(nowUTC)
}

func toTaskItem(t CareTask, nowUTC time.Time) TaskItem {
	var creatorPtr *string
	if t.ProfileOwnerID != "" {
		v := t.ProfileOwnerID
		creatorPtr = &v
	}
	return TaskItem{
		TaskID:                   t.ID,
		ProfileID:                t.ProfileID,
		ProfileName:              t.ProfileName,
		CreatorAccountID:         creatorPtr,
		CreatorName:              t.CreatorName,
		InvitedAssigneeAccountID: t.InvitedAssigneeAccountID,
		InvitedAssigneeName:      t.InvitedAssigneeName,
		CurrentAssigneeAccountID: t.CurrentAssigneeAccountID,
		CurrentAssigneeName:      t.CurrentAssigneeName,
		Title:                    t.Title,
		Note:                     t.Note,
		DueAt:                    t.DueAt.UTC(),
		Timezone:                 t.Timezone,
		Status:                   t.Status,
		IsOverdue:                isOverdue(t.Status, t.DueAt, nowUTC),
		Version:                  t.Version,
		ResolvedAt:               t.ResolvedAt,
		CreatedAt:                t.CreatedAt.UTC(),
		UpdatedAt:                t.UpdatedAt.UTC(),
	}
}
