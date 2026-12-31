package payout

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	authmodel "healthmata/internal/auth/model"
	"healthmata/internal/support"
)

const (
	testBookingUUID = "11111111-1111-4111-8111-111111111111"
	testPayableUUID = "22222222-2222-4222-8222-222222222222"
	testDoctorUUID  = "33333333-3333-4333-8333-333333333333"
)

// Compile-time check that payout.Service satisfies support.PayableHolder (DIP hook).
var _ support.PayableHolder = (Service)(nil)

type fakeRepo struct {
	heldBookingID string
	heldReason    string
	heldActorID   string
	opReceipt     *OperationReceipt
	reviewFn      func(payableID, reviewerID, decision, reason string) (*Payable, error)
}

func (f *fakeRepo) EnsurePayable(_ context.Context, bookingID string) (*Payable, error) {
	return &Payable{ID: testPayableUUID, BookingID: bookingID, ProposalStatus: ProposalNone, PayoutStatus: PayoutNone}, nil
}
func (f *fakeRepo) ListPayables(_ context.Context, _, _ string, _ int) ([]Payable, error) {
	return []Payable{{ID: testPayableUUID}}, nil
}
func (f *fakeRepo) GetPayableDetail(_ context.Context, payableID string) (*PayableDetailResponse, error) {
	return &PayableDetailResponse{Payable: &Payable{ID: payableID, PayoutStatus: PayoutPaid}}, nil
}
func (f *fakeRepo) MatchLedger(_ context.Context, payableID, _ string) (*Payable, error) {
	return &Payable{ID: payableID}, nil
}
func (f *fakeRepo) AddAdjustment(_ context.Context, payableID, _ string, amt int64, _, _ string) (*PayableDetailResponse, error) {
	return &PayableDetailResponse{Payable: &Payable{ID: payableID, AdjustmentMinor: amt}}, nil
}
func (f *fakeRepo) SetHold(_ context.Context, payableID, _ string, isOnHold bool, reason string) (*Payable, error) {
	return &Payable{ID: payableID, IsOnHold: isOnHold, HoldReason: reason}, nil
}
func (f *fakeRepo) PlaceHoldByBookingID(_ context.Context, bookingID, reason, actorID string) error {
	f.heldBookingID = bookingID
	f.heldReason = reason
	f.heldActorID = actorID
	return nil
}
func (f *fakeRepo) VerifyPayeeAccount(_ context.Context, doctorID, _ string, req VerifyPayeeRequest) (*DoctorPayoutAccount, error) {
	return &DoctorPayoutAccount{DoctorID: doctorID, AccountLast4: req.AccountLast4, Version: 1}, nil
}
func (f *fakeRepo) ProposePayout(_ context.Context, payableID, _ string) (*Payable, error) {
	return &Payable{ID: payableID, ProposalStatus: ProposalPending, ProposalVersion: 1}, nil
}
func (f *fakeRepo) ReviewProposal(_ context.Context, payableID, reviewerID, decision, reason string) (*Payable, error) {
	if f.reviewFn != nil {
		return f.reviewFn(payableID, reviewerID, decision, reason)
	}
	return &Payable{ID: payableID, ProposalStatus: decision, ReviewReason: reason}, nil
}
func (f *fakeRepo) ExecutePayout(_ context.Context, payableID, _ string) (*Payable, error) {
	return &Payable{ID: payableID, PayoutStatus: PayoutPaid}, nil
}
func (f *fakeRepo) ListDoctorStatements(_ context.Context, _ string, _ int) (string, []Payable, error) {
	return testDoctorUUID, []Payable{{ID: testPayableUUID}}, nil
}
func (f *fakeRepo) GetOperationReceipt(_ context.Context, _, opID string) (*OperationReceipt, error) {
	if f.opReceipt != nil {
		return f.opReceipt, nil
	}
	return nil, NewError(NOT_FOUND, "operation receipt not found", http.StatusNotFound)
}

func assertValidation422(t *testing.T, err error, label string) {
	t.Helper()
	code, status := FromError(err)
	if code != VALIDATION_FAILED || status != http.StatusUnprocessableEntity {
		t.Fatalf("%s: expected 422 VALIDATION_FAILED, got %d %s (err=%v)", label, status, code, err)
	}
}

func TestServiceRBACAndValidation(t *testing.T) {
	repo := &fakeRepo{}
	svc := NewService(repo)
	ctx := context.Background()

	// Wrong role blocked on every sensitive stage.
	if _, err := svc.EnsurePayable(ctx, authmodel.RoleUser, EnsurePayableRequest{BookingID: testBookingUUID}); err == nil {
		t.Fatal("expected USER to be forbidden from EnsurePayable")
	}
	if _, err := svc.ProposePayout(ctx, "u-1", authmodel.RoleFinanceReviewer, testPayableUUID); err == nil {
		t.Fatal("expected FINANCE_REVIEWER to be forbidden from ProposePayout")
	}
	if _, err := svc.ReviewProposal(ctx, "u-1", authmodel.RoleFinance, testPayableUUID, ReviewProposalRequest{Decision: DecisionApproved}); err == nil {
		t.Fatal("expected FINANCE to be forbidden from ReviewProposal")
	}
	if _, err := svc.ExecutePayout(ctx, "u-1", authmodel.RoleFinanceReviewer, testPayableUUID); err == nil {
		t.Fatal("expected FINANCE_REVIEWER to be forbidden from ExecutePayout")
	}
	if _, err := svc.ListDoctorStatements(ctx, "u-1", authmodel.RoleFinance, 10); err == nil {
		t.Fatal("expected FINANCE to be forbidden from ListDoctorStatements")
	}

	// UUID boundary validation returns 422 VALIDATION_FAILED.
	_, err := svc.EnsurePayable(ctx, authmodel.RoleFinance, EnsurePayableRequest{BookingID: "not-a-uuid"})
	assertValidation422(t, err, "EnsurePayable invalid booking_id")
	_, err = svc.GetPayableDetail(ctx, authmodel.RoleFinance, "not-a-uuid")
	assertValidation422(t, err, "GetPayableDetail invalid payable_id")
	_, err = svc.MatchLedger(ctx, "f-1", authmodel.RoleFinance, "not-a-uuid")
	assertValidation422(t, err, "MatchLedger invalid payable_id")
	_, err = svc.VerifyPayeeAccount(ctx, "f-1", authmodel.RoleFinance, "not-a-uuid", VerifyPayeeRequest{
		AccountHolderName: "Dr. Cindy", BankName: "VCB", AccountLast4: "1234",
	})
	assertValidation422(t, err, "VerifyPayeeAccount invalid doctor_id")
	_, err = svc.ProposePayout(ctx, "f-1", authmodel.RoleFinance, "bad")
	assertValidation422(t, err, "ProposePayout invalid payable_id")
	_, err = svc.ReviewProposal(ctx, "r-1", authmodel.RoleFinanceReviewer, "bad", ReviewProposalRequest{Decision: DecisionApproved})
	assertValidation422(t, err, "ReviewProposal invalid payable_id")
	_, err = svc.ExecutePayout(ctx, "e-1", authmodel.RoleFinanceExecutor, "bad")
	assertValidation422(t, err, "ExecutePayout invalid payable_id")
	_, err = svc.CheckPayoutStatus(ctx, authmodel.RoleFinance, "bad")
	assertValidation422(t, err, "CheckPayoutStatus invalid payable_id")

	// Domain validation rules return 422 VALIDATION_FAILED.
	_, err = svc.VerifyPayeeAccount(ctx, "f-1", authmodel.RoleFinance, testDoctorUUID, VerifyPayeeRequest{
		AccountHolderName: "Dr. Cindy", BankName: "VCB", AccountLast4: "12ab",
	})
	assertValidation422(t, err, "invalid account_last4")
	_, err = svc.AddAdjustment(ctx, "f-1", authmodel.RoleFinance, testPayableUUID, AddAdjustmentRequest{
		AmountMinor: 0, Reason: "zero",
	})
	assertValidation422(t, err, "zero amount_minor")
	_, err = svc.ReviewProposal(ctx, "r-1", authmodel.RoleFinanceReviewer, testPayableUUID, ReviewProposalRequest{
		Decision: DecisionReturned, Reason: "",
	})
	assertValidation422(t, err, "RETURNED without reason")
	_, err = svc.ReviewProposal(ctx, "r-1", authmodel.RoleFinanceReviewer, testPayableUUID, ReviewProposalRequest{
		Decision: DecisionRejected, Reason: "",
	})
	assertValidation422(t, err, "REJECTED without reason")
	_, err = svc.SetHold(ctx, "f-1", authmodel.RoleFinance, testPayableUUID, SetHoldRequest{
		IsOnHold: true, Reason: "",
	})
	assertValidation422(t, err, "hold without reason")

	// RETURNED and REJECTED succeed with a valid reason.
	if p, err := svc.ReviewProposal(ctx, "r-1", authmodel.RoleFinanceReviewer, testPayableUUID, ReviewProposalRequest{
		Decision: DecisionReturned, Reason: "Missing invoice",
	}); err != nil || p.ProposalStatus != DecisionReturned {
		t.Fatalf("expected RETURNED proposal to succeed, got %+v err=%v", p, err)
	}
	if p, err := svc.ReviewProposal(ctx, "r-1", authmodel.RoleFinanceReviewer, testPayableUUID, ReviewProposalRequest{
		Decision: DecisionRejected, Reason: "Duplicate claim",
	}); err != nil || p.ProposalStatus != DecisionRejected {
		t.Fatalf("expected REJECTED proposal to succeed, got %+v err=%v", p, err)
	}

	// Separation of duties error code propagates.
	repo.reviewFn = func(_, _, _, _ string) (*Payable, error) {
		return nil, NewError(SEPARATION_OF_DUTIES_VIOLATION, "same actor", http.StatusForbidden)
	}
	_, err = svc.ReviewProposal(ctx, "f-1", authmodel.RoleFinanceReviewer, testPayableUUID, ReviewProposalRequest{Decision: DecisionApproved})
	code, status := FromError(err)
	if code != SEPARATION_OF_DUTIES_VIOLATION || status != http.StatusForbidden {
		t.Fatalf("expected 403 SEPARATION_OF_DUTIES_VIOLATION, got %d %s", status, code)
	}
}

func TestPlaceHoldForBookingAndOperationReceipt(t *testing.T) {
	repo := &fakeRepo{
		opReceipt: &OperationReceipt{
			ID:              "op-123",
			ResourceScope:   "SUPPORT",
			CommandType:     "SUBMIT_SUPPORT_CASE",
			Status:          "SUCCEEDED",
			ResponsePayload: json.RawMessage(`{"case_id":"c-1"}`),
		},
	}
	svc := NewService(repo)
	ctx := context.Background()

	if err := svc.PlaceHoldForBooking(ctx, testBookingUUID, "", "staff-1"); err != nil {
		t.Fatalf("PlaceHoldForBooking failed: %v", err)
	}
	if repo.heldBookingID != testBookingUUID || repo.heldReason == "" || repo.heldActorID != "staff-1" {
		t.Fatalf("unexpected hold call args: %+v", repo)
	}

	rec, err := svc.GetOperationReceipt(ctx, "user-1", "op-123")
	if err != nil || rec.ID != "op-123" {
		t.Fatalf("expected operation receipt op-123, got %v, err=%v", rec, err)
	}
	_, err = svc.GetOperationReceipt(ctx, "user-1", "   ")
	assertValidation422(t, err, "blank operation_id")
}
