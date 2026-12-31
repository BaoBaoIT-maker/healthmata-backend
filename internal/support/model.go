package support

import (
	"context"
	"time"
)

const (
	ReporterOwner     = "OWNER"
	ReporterCaregiver = "CAREGIVER"
	ReporterDoctor    = "DOCTOR"

	CategoryTechnical = "TECHNICAL"
	CategoryPayment   = "PAYMENT"
	CategoryClinical  = "CLINICAL"
	CategoryPrivacy   = "PRIVACY"

	StatusReceived = "RECEIVED"
	StatusInReview = "IN_REVIEW"
	StatusDecided  = "DECIDED"
	StatusAppealed = "APPEALED"
	StatusClosed   = "CLOSED"

	ActionNone    = "NONE"
	ActionExplain = "EXPLAIN"
	ActionRefund  = "REFUND"
	ActionAmend   = "AMEND"
	ActionHold    = "HOLD"

	EventSubmitted  = "SUBMITTED"
	EventSupplement = "SUPPLEMENT"
	EventRouted     = "ROUTED"
	EventDecided    = "DECIDED"
	EventAppealed   = "APPEALED"
	EventClosed     = "CLOSED"

	VisibilityPublic   = "PUBLIC"
	VisibilityInternal = "INTERNAL"

	OperationScopeSupport = "SUPPORT"
	OpStatusSucceeded     = "SUCCEEDED"
	CommandSubmitCase     = "SUBMIT_SUPPORT_CASE"
	CommandAppealCase     = "APPEAL_SUPPORT_CASE"

	ContextKeyUserID     = "userID"
	ContextKeyUser       = "user"
	HeaderIdempotencyKey = "Idempotency-Key"
)

// PayableHolder is the SOLID DIP hook wired to internal/payout in Phase 8 (Flow 18).
// Passing nil in Phase 7 records the HOLD decision without circular dependencies.
type PayableHolder interface {
	PlaceHoldForBooking(ctx context.Context, bookingID, reason, actorID string) error
}

// SupportCase represents a row in support_cases (strict 3NF).
type SupportCase struct {
	ID                 string     `json:"case_id"`
	CaseCode           string     `json:"case_code"`
	ReporterAccountID  *string    `json:"reporter_account_id,omitempty"`
	ReporterRole       string     `json:"reporter_role"`
	Category           string     `json:"category"`
	ReferenceCode      string     `json:"reference_code"`
	BookingID          *string    `json:"booking_id,omitempty"`
	Description        string     `json:"description"`
	AttachmentName     string     `json:"attachment_name,omitempty"`
	AssignedTeam       string     `json:"assigned_team,omitempty"`
	AssignedStaffID    *string    `json:"assigned_staff_id,omitempty"`
	Status             string     `json:"status"`
	DecisionText       string     `json:"decision_text,omitempty"`
	DecisionAction     string     `json:"decision_action"`
	DecidedByAccountID *string    `json:"decided_by_account_id,omitempty"`
	DecidedAt          *time.Time `json:"decided_at,omitempty"`
	Version            int        `json:"version"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// SupportCaseEvent represents an append-only timeline entry in support_case_events.
type SupportCaseEvent struct {
	ID              string    `json:"event_id"`
	CaseID          string    `json:"case_id"`
	ActorAccountID  *string   `json:"actor_account_id,omitempty"`
	EventType       string    `json:"event_type"`
	Visibility      string    `json:"visibility"`
	DecisionVersion *int      `json:"decision_version,omitempty"`
	Content         string    `json:"content"`
	CreatedAt       time.Time `json:"created_at"`
}

func isValidCategory(v string) bool {
	return v == CategoryTechnical || v == CategoryPayment || v == CategoryClinical || v == CategoryPrivacy
}

func isValidAction(v string) bool {
	return v == ActionExplain || v == ActionRefund || v == ActionAmend || v == ActionHold
}

// requiredRoleForTeam maps each support domain to its authoritative users.system_role (matches OPS10).
func requiredRoleForTeam(team string) string {
	switch team {
	case CategoryPayment:
		return "FINANCE"
	case CategoryPrivacy:
		return "PRIVACY"
	case CategoryClinical:
		return "CLINICAL"
	default:
		return "SUPPORT"
	}
}
