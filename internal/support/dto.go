package support

// SubmitCaseRequest submits a new private support case (s64 / DOC09).
type SubmitCaseRequest struct {
	Category       string `json:"category"`        // TECHNICAL, PAYMENT, CLINICAL, PRIVACY
	ReferenceCode  string `json:"reference_code"`  // booking code, booking UUID, payable ref, or empty
	BookingID      string `json:"booking_id"`      // optional UUID
	Description    string `json:"description"`     // required
	AttachmentName string `json:"attachment_name"` // optional filename metadata (never raw secrets)
	ConfirmSubmit  bool   `json:"confirm_submit"`  // must be true
}

// AddSupplementRequest appends new context to an existing case (s65).
type AddSupplementRequest struct {
	Content string `json:"content"`
}

// AppealCaseRequest requests an independent review of a decided case (s65-appeal).
type AppealCaseRequest struct {
	Reason                  string `json:"reason"`
	ExpectedDecisionVersion int    `json:"expected_decision_version"`
}

// RouteCaseRequest assigns a case to a domain team (OPS10).
type RouteCaseRequest struct {
	Team            string `json:"team"` // TECHNICAL, PAYMENT, CLINICAL, PRIVACY
	Note            string `json:"note"`
	ExpectedVersion int    `json:"expected_version"`
}

// DecideCaseRequest publishes a domain reviewer decision (OPS10-review).
type DecideCaseRequest struct {
	DecisionText    string `json:"decision_text"`
	Action          string `json:"action"` // EXPLAIN, REFUND, AMEND, HOLD
	ExpectedVersion int    `json:"expected_version"`
}

// CaseDetailResponse wraps a support case and its visibility-filtered timeline.
type CaseDetailResponse struct {
	OperationID string             `json:"operation_id,omitempty"`
	Case        SupportCase        `json:"case"`
	Events      []SupportCaseEvent `json:"events"`
}

// CaseListResponse wraps s65 and OPS10 case queues.
type CaseListResponse struct {
	Items []SupportCase `json:"items"`
}
