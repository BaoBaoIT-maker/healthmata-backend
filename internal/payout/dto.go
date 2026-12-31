package payout

// EnsurePayableRequest creates or retrieves the payable record for a booking (OPS11).
type EnsurePayableRequest struct {
	BookingID string `json:"booking_id"`
}

// VerifyPayeeRequest verifies or updates a doctor's bank payout account (OPS12-payee).
type VerifyPayeeRequest struct {
	AccountHolderName string `json:"account_holder_name"`
	BankName          string `json:"bank_name"`
	AccountLast4      string `json:"account_last4"`
	EvidenceRef       string `json:"evidence_ref"`
}

// AddAdjustmentRequest appends an immutable ledger adjustment (OPS11).
type AddAdjustmentRequest struct {
	AmountMinor int64  `json:"amount_minor"`
	Reason      string `json:"reason"`
	EvidenceRef string `json:"evidence_ref"`
}

// SetHoldRequest toggles payout hold status on a payable (OPS12-proposal / Flow 17 hook).
type SetHoldRequest struct {
	IsOnHold bool   `json:"is_on_hold"`
	Reason   string `json:"reason"`
}

// ReviewProposalRequest approves, returns, or rejects a payout proposal (OPS12-approval).
type ReviewProposalRequest struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// PayableDetailResponse bundles a payable with its adjustments and payee account.
type PayableDetailResponse struct {
	Payable      *Payable             `json:"payable"`
	PayeeAccount *DoctorPayoutAccount `json:"payee_account,omitempty"`
	Adjustments  []LedgerAdjustment   `json:"adjustments"`
}

// PayableListResponse wraps a list of payables.
type PayableListResponse struct {
	Items []Payable `json:"items"`
}

// DoctorStatementResponse wraps DOC08 statements for the authenticated doctor.
type DoctorStatementResponse struct {
	DoctorID string    `json:"doctor_id"`
	Items    []Payable `json:"items"`
}
