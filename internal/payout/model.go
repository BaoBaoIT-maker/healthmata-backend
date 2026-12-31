package payout

import (
	"encoding/json"
	"time"
)

const (
	ProposalNone     = "NONE"
	ProposalPending  = "PENDING"
	ProposalApproved = "APPROVED"
	ProposalReturned = "RETURNED"
	ProposalRejected = "REJECTED"

	PayoutNone       = "NONE"
	PayoutProcessing = "PROCESSING"
	PayoutPaid       = "PAID"
	PayoutFailed     = "FAILED"

	DecisionApproved = "APPROVED"
	DecisionReturned = "RETURNED"
	DecisionRejected = "REJECTED"

	ContextKeyUserID = "userID"
	ContextKeyUser   = "user"
)

// DoctorPayoutAccount represents a row in doctor_payout_accounts (strict 3NF, 1-1 per doctor).
type DoctorPayoutAccount struct {
	DoctorID            string     `json:"doctor_id"`
	AccountHolderName   string     `json:"account_holder_name"`
	BankName            string     `json:"bank_name"`
	AccountLast4        string     `json:"account_last4"`
	EvidenceRef         string     `json:"evidence_ref,omitempty"`
	VerifiedByAccountID *string    `json:"verified_by_account_id,omitempty"`
	VerifiedAt          *time.Time `json:"verified_at,omitempty"`
	Version             int        `json:"version"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// PayoutSnapshot is stored as immutable JSONB in consultation_payables.payout_snapshot at proposal/payout.
type PayoutSnapshot struct {
	DoctorID          string `json:"doctor_id"`
	AccountHolderName string `json:"account_holder_name"`
	BankName          string `json:"bank_name"`
	AccountLast4      string `json:"account_last4"`
	PayeeVersion      int    `json:"payee_version"`
	GrossMinor        int64  `json:"gross_minor"`
	PlatformFeeMinor  int64  `json:"platform_fee_minor"`
	AdjustmentMinor   int64  `json:"adjustment_minor"`
	NetPayableMinor   int64  `json:"net_payable_minor"`
	Currency          string `json:"currency"`
	ProposalVersion   int    `json:"proposal_version"`
}

// Payable represents a row in consultation_payables joined with derived booking amounts (no duplicate amount columns).
type Payable struct {
	ID                  string          `json:"payable_id"`
	PayableCode         string          `json:"payable_code"`
	BookingID           string          `json:"booking_id"`
	BookingCode         string          `json:"booking_code"`
	DoctorID            string          `json:"doctor_id"`
	DoctorName          string          `json:"doctor_name"`
	BookingStatus       string          `json:"booking_status"`
	GrossMinor          int64           `json:"gross_minor"`
	PlatformFeeMinor    int64           `json:"platform_fee_minor"`
	AdjustmentMinor     int64           `json:"adjustment_minor"`
	NetPayableMinor     int64           `json:"net_payable_minor"`
	Currency            string          `json:"currency"`
	ChargeVerified      bool            `json:"charge_verified"`
	ServiceConfirmedAt  *time.Time      `json:"service_confirmed_at,omitempty"`
	LedgerMatchedAt     *time.Time      `json:"ledger_matched_at,omitempty"`
	MatchedByAccountID  *string         `json:"matched_by_account_id,omitempty"`
	IsOnHold            bool            `json:"is_on_hold"`
	HoldReason          string          `json:"hold_reason,omitempty"`
	ProposalStatus      string          `json:"proposal_status"`
	ProposalVersion     int             `json:"proposal_version"`
	PreparedByAccountID *string         `json:"prepared_by_account_id,omitempty"`
	ReviewedByAccountID *string         `json:"reviewed_by_account_id,omitempty"`
	ReviewedAt          *time.Time      `json:"reviewed_at,omitempty"`
	ReviewReason        string          `json:"review_reason,omitempty"`
	PayoutStatus        string          `json:"payout_status"`
	PayoutReference     *string         `json:"payout_reference,omitempty"`
	PayoutSnapshot      *PayoutSnapshot `json:"payout_snapshot,omitempty"`
	ExecutedByAccountID *string         `json:"executed_by_account_id,omitempty"`
	PaidAt              *time.Time      `json:"paid_at,omitempty"`
	Version             int             `json:"version"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

// LedgerAdjustment represents an append-only row in ledger_adjustments.
type LedgerAdjustment struct {
	ID                 string    `json:"adjustment_id"`
	AdjustmentCode     string    `json:"adjustment_code"`
	PayableID          string    `json:"payable_id"`
	EvidenceRef        string    `json:"evidence_ref,omitempty"`
	AmountMinor        int64     `json:"amount_minor"`
	Reason             string    `json:"reason"`
	CreatedByAccountID *string   `json:"created_by_account_id,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// OperationReceipt represents a Flow 09 row from the existing operations table.
type OperationReceipt struct {
	ID              string          `json:"operation_id"`
	ResourceScope   string          `json:"resource_scope"`
	CommandType     string          `json:"command_type"`
	Status          string          `json:"status"`
	ResponsePayload json.RawMessage `json:"response_payload"`
	CreatedAt       time.Time       `json:"created_at"`
}
