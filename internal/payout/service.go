package payout

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	authmodel "healthmata/internal/auth/model"
	"healthmata/internal/config"
	"healthmata/pkg/id"
)

var last4Pattern = regexp.MustCompile(`^[0-9]{4}$`)

// Service orchestrates Flow 18 payout workflow (3-role SoD), DOC08 statements,
// Flow 17 support.PayableHolder DIP hook, and Flow 09 operation receipt lookup.
type Service interface {
	EnsurePayable(ctx context.Context, role string, req EnsurePayableRequest) (*Payable, error)
	ListPayables(ctx context.Context, role, payoutStatus, proposalStatus string, limit int) (*PayableListResponse, error)
	GetPayableDetail(ctx context.Context, role, payableID string) (*PayableDetailResponse, error)
	MatchLedger(ctx context.Context, actorID, role, payableID string) (*Payable, error)
	AddAdjustment(ctx context.Context, actorID, role, payableID string, req AddAdjustmentRequest) (*PayableDetailResponse, error)
	SetHold(ctx context.Context, actorID, role, payableID string, req SetHoldRequest) (*Payable, error)
	PlaceHoldForBooking(ctx context.Context, bookingID, reason, actorID string) error
	VerifyPayeeAccount(ctx context.Context, actorID, role, doctorID string, req VerifyPayeeRequest) (*DoctorPayoutAccount, error)
	ProposePayout(ctx context.Context, actorID, role, payableID string) (*Payable, error)
	ReviewProposal(ctx context.Context, reviewerID, role, payableID string, req ReviewProposalRequest) (*Payable, error)
	ExecutePayout(ctx context.Context, executorID, role, payableID string) (*Payable, error)
	CheckPayoutStatus(ctx context.Context, role, payableID string) (*Payable, error)
	ListDoctorStatements(ctx context.Context, doctorAccountID, role string, limit int) (*DoctorStatementResponse, error)
	GetOperationReceipt(ctx context.Context, actorID, operationID string) (*OperationReceipt, error)
}

type service struct {
	repo Repository
}

// NewService constructs a payout Service.
func NewService(repo Repository) Service {
	return &service{repo: repo}
}

func requireRole(actual string, allowed ...string) error {
	for _, role := range allowed {
		if actual == role {
			return nil
		}
	}
	return NewError(FORBIDDEN, "insufficient role for this payout action", http.StatusForbidden)
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return config.PayoutListDefaultLimit
	}
	if limit > config.PayoutListMaxLimit {
		return config.PayoutListMaxLimit
	}
	return limit
}

func validateUUID(raw, field string) (string, error) {
	v := strings.TrimSpace(raw)
	if !id.IsValidUUID(v) {
		return "", NewError(VALIDATION_FAILED, field+" must be a valid UUID", http.StatusUnprocessableEntity)
	}
	return v, nil
}

func (s *service) EnsurePayable(ctx context.Context, role string, req EnsurePayableRequest) (*Payable, error) {
	if err := requireRole(role, authmodel.RoleFinance); err != nil {
		return nil, err
	}
	bookingID, err := validateUUID(req.BookingID, "booking_id")
	if err != nil {
		return nil, err
	}
	return s.repo.EnsurePayable(ctx, bookingID)
}

func (s *service) ListPayables(ctx context.Context, role, payoutStatus, proposalStatus string, limit int) (*PayableListResponse, error) {
	if err := requireRole(role, authmodel.RoleFinance, authmodel.RoleFinanceReviewer, authmodel.RoleFinanceExecutor); err != nil {
		return nil, err
	}
	items, err := s.repo.ListPayables(ctx, strings.ToUpper(strings.TrimSpace(payoutStatus)), strings.ToUpper(strings.TrimSpace(proposalStatus)), clampLimit(limit))
	if err != nil {
		return nil, err
	}
	return &PayableListResponse{Items: items}, nil
}

func (s *service) GetPayableDetail(ctx context.Context, role, payableID string) (*PayableDetailResponse, error) {
	if err := requireRole(role, authmodel.RoleFinance, authmodel.RoleFinanceReviewer, authmodel.RoleFinanceExecutor); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	return s.repo.GetPayableDetail(ctx, pid)
}

func (s *service) MatchLedger(ctx context.Context, actorID, role, payableID string) (*Payable, error) {
	if err := requireRole(role, authmodel.RoleFinance); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	return s.repo.MatchLedger(ctx, pid, actorID)
}

func (s *service) AddAdjustment(ctx context.Context, actorID, role, payableID string, req AddAdjustmentRequest) (*PayableDetailResponse, error) {
	if err := requireRole(role, authmodel.RoleFinance); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Reason)
	evidenceRef := strings.TrimSpace(req.EvidenceRef)
	if req.AmountMinor == 0 {
		return nil, NewError(VALIDATION_FAILED, "amount_minor must not be zero", http.StatusUnprocessableEntity)
	}
	if reason == "" || utf8.RuneCountInString(reason) > config.PayoutMaxReasonRunes {
		return nil, NewError(VALIDATION_FAILED, "reason is required and must be within limit", http.StatusUnprocessableEntity)
	}
	if utf8.RuneCountInString(evidenceRef) > config.PayoutMaxEvidenceRunes {
		return nil, NewError(VALIDATION_FAILED, "evidence_ref exceeds maximum length", http.StatusUnprocessableEntity)
	}
	return s.repo.AddAdjustment(ctx, pid, actorID, req.AmountMinor, reason, evidenceRef)
}

func (s *service) SetHold(ctx context.Context, actorID, role, payableID string, req SetHoldRequest) (*Payable, error) {
	if err := requireRole(role, authmodel.RoleFinance); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.Reason)
	if req.IsOnHold && reason == "" {
		return nil, NewError(VALIDATION_FAILED, "reason is required when placing a payable on hold", http.StatusUnprocessableEntity)
	}
	if utf8.RuneCountInString(reason) > config.PayoutMaxReasonRunes {
		return nil, NewError(VALIDATION_FAILED, "reason exceeds maximum length", http.StatusUnprocessableEntity)
	}
	return s.repo.SetHold(ctx, pid, actorID, req.IsOnHold, reason)
}

// PlaceHoldForBooking implements support.PayableHolder for Flow 17 HOLD decisions.
func (s *service) PlaceHoldForBooking(ctx context.Context, bookingID, reason, actorID string) error {
	bookingID = strings.TrimSpace(bookingID)
	if bookingID == "" {
		return nil
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "Placed on hold by support decision"
	}
	return s.repo.PlaceHoldByBookingID(ctx, bookingID, reason, actorID)
}

func (s *service) VerifyPayeeAccount(ctx context.Context, actorID, role, doctorID string, req VerifyPayeeRequest) (*DoctorPayoutAccount, error) {
	if err := requireRole(role, authmodel.RoleFinance); err != nil {
		return nil, err
	}
	did, err := validateUUID(doctorID, "doctor_id")
	if err != nil {
		return nil, err
	}
	holder := strings.TrimSpace(req.AccountHolderName)
	bank := strings.TrimSpace(req.BankName)
	last4 := strings.TrimSpace(req.AccountLast4)
	evidence := strings.TrimSpace(req.EvidenceRef)
	if holder == "" || utf8.RuneCountInString(holder) > config.PayoutMaxNameRunes {
		return nil, NewError(VALIDATION_FAILED, "account_holder_name is required and must be within limit", http.StatusUnprocessableEntity)
	}
	if bank == "" || utf8.RuneCountInString(bank) > config.PayoutMaxNameRunes {
		return nil, NewError(VALIDATION_FAILED, "bank_name is required and must be within limit", http.StatusUnprocessableEntity)
	}
	if !last4Pattern.MatchString(last4) {
		return nil, NewError(VALIDATION_FAILED, "account_last4 must be exactly 4 digits", http.StatusUnprocessableEntity)
	}
	if utf8.RuneCountInString(evidence) > config.PayoutMaxEvidenceRunes {
		return nil, NewError(VALIDATION_FAILED, "evidence_ref exceeds maximum length", http.StatusUnprocessableEntity)
	}
	req.AccountHolderName = holder
	req.BankName = bank
	req.AccountLast4 = last4
	req.EvidenceRef = evidence
	return s.repo.VerifyPayeeAccount(ctx, did, actorID, req)
}

func (s *service) ProposePayout(ctx context.Context, actorID, role, payableID string) (*Payable, error) {
	if err := requireRole(role, authmodel.RoleFinance); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	return s.repo.ProposePayout(ctx, pid, actorID)
}

func (s *service) ReviewProposal(ctx context.Context, reviewerID, role, payableID string, req ReviewProposalRequest) (*Payable, error) {
	if err := requireRole(role, authmodel.RoleFinanceReviewer); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	decision := strings.ToUpper(strings.TrimSpace(req.Decision))
	reason := strings.TrimSpace(req.Reason)
	if decision != DecisionApproved && decision != DecisionReturned && decision != DecisionRejected {
		return nil, NewError(VALIDATION_FAILED, "decision must be APPROVED, RETURNED, or REJECTED", http.StatusUnprocessableEntity)
	}
	if (decision == DecisionReturned || decision == DecisionRejected) && reason == "" {
		return nil, NewError(VALIDATION_FAILED, "reason is required when returning or rejecting a proposal", http.StatusUnprocessableEntity)
	}
	if utf8.RuneCountInString(reason) > config.PayoutMaxReasonRunes {
		return nil, NewError(VALIDATION_FAILED, "reason exceeds maximum length", http.StatusUnprocessableEntity)
	}
	return s.repo.ReviewProposal(ctx, pid, reviewerID, decision, reason)
}

func (s *service) ExecutePayout(ctx context.Context, executorID, role, payableID string) (*Payable, error) {
	if err := requireRole(role, authmodel.RoleFinanceExecutor); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	return s.repo.ExecutePayout(ctx, pid, executorID)
}

func (s *service) CheckPayoutStatus(ctx context.Context, role, payableID string) (*Payable, error) {
	if err := requireRole(role, authmodel.RoleFinance, authmodel.RoleFinanceReviewer, authmodel.RoleFinanceExecutor); err != nil {
		return nil, err
	}
	pid, err := validateUUID(payableID, "payable_id")
	if err != nil {
		return nil, err
	}
	detail, err := s.repo.GetPayableDetail(ctx, pid)
	if err != nil {
		return nil, err
	}
	return detail.Payable, nil
}

func (s *service) ListDoctorStatements(ctx context.Context, doctorAccountID, role string, limit int) (*DoctorStatementResponse, error) {
	if err := requireRole(role, authmodel.RoleDoctor); err != nil {
		return nil, err
	}
	doctorID, items, err := s.repo.ListDoctorStatements(ctx, doctorAccountID, clampLimit(limit))
	if err != nil {
		return nil, err
	}
	return &DoctorStatementResponse{DoctorID: doctorID, Items: items}, nil
}

func (s *service) GetOperationReceipt(ctx context.Context, actorID, operationID string) (*OperationReceipt, error) {
	operationID = strings.TrimSpace(operationID)
	if operationID == "" {
		return nil, NewError(VALIDATION_FAILED, "operation_id is required", http.StatusUnprocessableEntity)
	}
	return s.repo.GetOperationReceipt(ctx, actorID, operationID)
}
