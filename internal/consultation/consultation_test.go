package consultation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	"healthmata/pkg/stripeutil"
)

type memConsultationRepo struct {
	mu       sync.Mutex
	doctors  map[string]Doctor
	bookings map[string]*Booking
	txs      map[string]*BookingTransaction
	ops      map[string]string
}

func newMemConsultationRepo() *memConsultationRepo {
	docID := "d0000000-0000-4000-8000-000000000001"
	return &memConsultationRepo{
		doctors: map[string]Doctor{
			docID: {
				ID:                   docID,
				FullName:             "BS. Cindy Hoa",
				SpecialtyI18n:        map[string]string{"vi": "Nội tổng quát", "en": "Internal Medicine"},
				BioI18n:              map[string]string{"vi": "Tư vấn", "en": "General consult"},
				ExperienceYears:      15,
				Languages:            []string{"vi", "en"},
				Timezone:             "Asia/Ho_Chi_Minh",
				SlotDurationMinutes:  30,
				DailySlots:           []string{"09:00", "14:30", "16:00"},
				ConsultationFeeMinor: 240000,
				PlatformFeeMinor:     40000,
				Currency:             "VND",
				Status:               DoctorStatusActive,
			},
		},
		bookings: map[string]*Booking{},
		txs:      map[string]*BookingTransaction{},
		ops:      map[string]string{},
	}
}

func (m *memConsultationRepo) ListActiveDoctors(context.Context, string) ([]Doctor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Doctor, 0, len(m.doctors))
	for _, d := range m.doctors {
		if d.Status == DoctorStatusActive {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memConsultationRepo) GetDoctorByID(_ context.Context, doctorID string) (*Doctor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.doctors[doctorID]
	if !ok {
		return nil, ErrNotFound
	}
	return &d, nil
}

func (m *memConsultationRepo) ListOccupiedSlotStarts(_ context.Context, doctorID string, startUTC, endUTC, nowUTC time.Time) ([]time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []time.Time{}
	for _, b := range m.bookings {
		if b.DoctorID == doctorID && !b.SlotStartAt.Before(startUTC) && b.SlotStartAt.Before(endUTC) {
			if b.Status == StatusConfirmed || (b.Status == StatusHeld && nowUTC.Before(b.HoldExpiresAt)) {
				out = append(out, b.SlotStartAt)
			}
		}
	}
	return out, nil
}

func (m *memConsultationRepo) CreateHoldTx(_ context.Context, booking Booking, key, hash string, nowUTC time.Time) (*BookingActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key != "" {
		if prev, ok := m.ops[*booking.BookerAccountID+"|"+key]; ok && prev != hash {
			return nil, ErrOperationKeyReused
		}
	}
	for _, b := range m.bookings {
		if b.DoctorID == booking.DoctorID && b.SlotStartAt.Equal(booking.SlotStartAt) {
			if b.Status == StatusHeld && !nowUTC.Before(b.HoldExpiresAt) {
				b.Status = StatusHoldExpired
				continue
			}
			if b.Status == StatusHeld || b.Status == StatusConfirmed {
				return nil, ErrSlotUnavailable
			}
		}
	}
	booking.Status = StatusHeld
	booking.Version = 1
	booking.CreatedAt = nowUTC
	booking.UpdatedAt = nowUTC
	cp := booking
	m.bookings[booking.ID] = &cp
	if key != "" {
		m.ops[*booking.BookerAccountID+"|"+key] = hash
	}
	return &BookingActionResponse{OperationID: key, Booking: toBookingView(cp, PaymentUnpaid, nowUTC)}, nil
}

func (m *memConsultationRepo) GetBookingDetail(_ context.Context, bookingID string) (*Booking, string, *BookingTransaction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bookings[bookingID]
	if !ok {
		return nil, "", nil, ErrNotFound
	}
	pay := PaymentUnpaid
	var rf *BookingTransaction
	for _, t := range m.txs {
		if t.BookingID == bookingID && t.Kind == TxKindCharge {
			pay = t.Status
		}
		if t.BookingID == bookingID && t.Kind == TxKindRefund {
			cp := *t
			rf = &cp
		}
	}
	cp := *b
	return &cp, pay, rf, nil
}

func (m *memConsultationRepo) ListBookingsByBooker(_ context.Context, actorID string, _ int, nowUTC time.Time) ([]BookingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []BookingView{}
	for _, b := range m.bookings {
		if canReadBooking(*b, actorID) {
			out = append(out, toBookingView(*b, PaymentUnpaid, nowUTC))
		}
	}
	return out, nil
}

func (m *memConsultationRepo) CreateOrGetPendingChargeTx(_ context.Context, actorID, bookingID, refCode string, nowUTC time.Time) (*Booking, *BookingTransaction, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bookings[bookingID]
	if !ok {
		return nil, nil, false, ErrNotFound
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, nil, false, ErrAccessDenied
	}
	if b.Status != StatusHeld {
		return nil, nil, false, ErrResourceState
	}
	if !nowUTC.Before(b.HoldExpiresAt) {
		b.Status = StatusHoldExpired
		return nil, nil, false, ErrHoldExpired
	}
	for _, t := range m.txs {
		if t.BookingID == bookingID && t.Kind == TxKindCharge && t.Status == TxStatusPending {
			cb, ct := *b, *t
			return &cb, &ct, true, nil
		}
	}
	ch := &BookingTransaction{
		ID: id.NewUUID(), BookingID: bookingID, ActorAccountID: &actorID,
		Kind: TxKindCharge, ReferenceCode: refCode, AmountMinor: b.QuoteAmountMinor,
		Status: TxStatusPending, CreatedAt: nowUTC, UpdatedAt: nowUTC,
	}
	m.txs[ch.ID] = ch
	cb, ct := *b, *ch
	return &cb, &ct, false, nil
}

func (m *memConsultationRepo) AttachChargeExternalID(_ context.Context, txID, ext string, _ time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.txs[txID]; ok {
		t.ExternalTxID = &ext
	}
	return nil
}

func (m *memConsultationRepo) GetLatestVerifiedChargeTx(_ context.Context, bookingID string) (*BookingTransaction, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.txs {
		if t.BookingID == bookingID && t.Kind == TxKindCharge && t.Status == TxStatusVerified {
			cp := *t
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memConsultationRepo) AttachRefundResult(_ context.Context, bookingID, refundRef, externalTxID, status string, nowUTC time.Time) (*RefundView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.bookings[bookingID]
	for _, t := range m.txs {
		if t.BookingID == bookingID && t.Kind == TxKindRefund && t.ReferenceCode == refundRef {
			if externalTxID != "" {
				ext := externalTxID
				t.ExternalTxID = &ext
			}
			if status != "" {
				t.Status = status
			}
			if status == TxStatusVerified {
				t.VerifiedAt = &nowUTC
			}
			t.UpdatedAt = nowUTC
			v := toRefundView(*t, b.Currency)
			return &v, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memConsultationRepo) ApplyRefundSucceededTx(_ context.Context, refundRef, paymentIntentID, externalTxID string, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.txs {
		if t.Kind != TxKindRefund {
			continue
		}
		if refundRef != "" && t.ReferenceCode == refundRef {
			t.Status = TxStatusVerified
			t.ExternalTxID = &externalTxID
			t.VerifiedAt = &nowUTC
			return nil
		}
		if paymentIntentID != "" {
			for _, ch := range m.txs {
				if ch.BookingID == t.BookingID && ch.Kind == TxKindCharge && ch.ExternalTxID != nil && *ch.ExternalTxID == paymentIntentID {
					t.Status = TxStatusVerified
					t.ExternalTxID = &externalTxID
					t.VerifiedAt = &nowUTC
					return nil
				}
			}
		}
	}
	return ErrNotFound
}

func (m *memConsultationRepo) ApplyPaymentVerifiedTx(_ context.Context, refCode, ext string, amount int64, forceLate bool, nowUTC time.Time) (*PaymentResultResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ch *BookingTransaction
	for _, t := range m.txs {
		if t.ReferenceCode == refCode && t.Kind == TxKindCharge {
			ch = t
			break
		}
	}
	if ch == nil {
		return nil, ErrNotFound
	}
	if amount > 0 && amount != ch.AmountMinor {
		return nil, ErrValidationFailed
	}
	b := m.bookings[ch.BookingID]
	ch.Status = TxStatusVerified
	ch.ExternalTxID = &ext
	ch.VerifiedAt = &nowUTC
	if !forceLate && b.Status == StatusHeld && nowUTC.Before(b.HoldExpiresAt) {
		b.Status = StatusConfirmed
	} else {
		b.Status = StatusPaidUnconfirmed
	}
	b.Version++
	b.UpdatedAt = nowUTC
	cp := *b
	return &PaymentResultResponse{
		PaymentReference: ch.ReferenceCode, PaymentStatus: TxStatusVerified,
		Booking: toBookingView(cp, TxStatusVerified, nowUTC), NeedsRefund: cp.Status == StatusPaidUnconfirmed,
	}, nil
}

func (m *memConsultationRepo) RescheduleBookingTx(_ context.Context, actorID, bookingID string, newStart, newEnd time.Time, expectedVersion int, key, _ string, nowUTC time.Time) (*BookingActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bookings[bookingID]
	if !ok {
		return nil, ErrNotFound
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if b.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if !CanModifyWithinCutoff(*b, nowUTC) {
		return nil, ErrResourceState
	}
	for _, other := range m.bookings {
		if other.ID != b.ID && other.DoctorID == b.DoctorID && other.SlotStartAt.Equal(newStart) && (other.Status == StatusHeld || other.Status == StatusConfirmed) {
			return nil, ErrSlotUnavailable
		}
	}
	b.SlotStartAt, b.SlotEndAt = newStart, newEnd
	b.Version++
	b.UpdatedAt = nowUTC
	cp := *b
	return &BookingActionResponse{OperationID: key, Booking: toBookingView(cp, TxStatusVerified, nowUTC)}, nil
}

func (m *memConsultationRepo) CancelBookingTx(_ context.Context, actorID, bookingID, reason string, expectedVersion int, key, _ string, nowUTC time.Time) (*BookingActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bookings[bookingID]
	if !ok {
		return nil, ErrNotFound
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if b.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	eligible := CanModifyWithinCutoff(*b, nowUTC)
	b.Status = StatusCanceled
	b.ResolvedAt = &nowUTC
	b.CancelReason = reason
	b.Version++
	var rv *RefundView
	if eligible {
		rf := &BookingTransaction{
			ID: id.NewUUID(), BookingID: b.ID, ActorAccountID: &actorID,
			Kind: TxKindRefund, ReferenceCode: "REF-" + b.ID[:8],
			AmountMinor: b.QuoteAmountMinor, Status: TxStatusPending, Note: reason, CreatedAt: nowUTC, UpdatedAt: nowUTC,
		}
		m.txs[rf.ID] = rf
		v := toRefundView(*rf, b.Currency)
		rv = &v
	}
	cp := *b
	return &BookingActionResponse{OperationID: key, Booking: toBookingView(cp, TxStatusVerified, nowUTC), Refund: rv}, nil
}

func (m *memConsultationRepo) RequestRefundForUnconfirmedTx(_ context.Context, actorID, bookingID, reason string, nowUTC time.Time) (*BookingActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.bookings[bookingID]
	if b.Status != StatusPaidUnconfirmed {
		return nil, ErrResourceState
	}
	b.Status = StatusCanceled
	b.ResolvedAt = &nowUTC
	rf := &BookingTransaction{
		ID: id.NewUUID(), BookingID: b.ID, ActorAccountID: &actorID,
		Kind: TxKindRefund, ReferenceCode: "REF-UC-" + b.ID[:6],
		AmountMinor: b.QuoteAmountMinor, Status: TxStatusPending, Note: reason, CreatedAt: nowUTC, UpdatedAt: nowUTC,
	}
	m.txs[rf.ID] = rf
	v := toRefundView(*rf, b.Currency)
	return &BookingActionResponse{OperationID: id.NewUUID(), Booking: toBookingView(*b, TxStatusVerified, nowUTC), Refund: &v}, nil
}

func (m *memConsultationRepo) PollOrAdvanceRefundTx(_ context.Context, actorID, bookingID string, advance bool, nowUTC time.Time) (*RefundView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.bookings[bookingID]
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	for _, t := range m.txs {
		if t.BookingID == bookingID && t.Kind == TxKindRefund {
			if advance {
				if t.Status == TxStatusPending {
					t.Status = TxStatusProcessing
				} else if t.Status == TxStatusProcessing {
					t.Status = TxStatusVerified
					t.VerifiedAt = &nowUTC
				}
			}
			v := toRefundView(*t, b.Currency)
			return &v, nil
		}
	}
	return nil, ErrNotFound
}

type stubConsultAuthz struct{ ownerID string }

func (a stubConsultAuthz) AuthorizeProfile(ctx context.Context, actorID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeWriteHealth)
}

func (a stubConsultAuthz) AuthorizeProfileScope(_ context.Context, actorID, profileID string, _ authz.Scope) (*authz.ProfileAccess, error) {
	if actorID != a.ownerID {
		return nil, authz.ErrProfileForbidden
	}
	return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: a.ownerID, IsOwner: true}, nil
}

func TestConsultation_HoldPayRescheduleCancelRefundAndStripeSig(t *testing.T) {
	ownerID := "11111111-1111-4111-8111-111111111111"
	profileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	docID := "d0000000-0000-4000-8000-000000000001"
	repo := newMemConsultationRepo()
	svc := NewService(repo, stubConsultAuthz{ownerID: ownerID}, NewSandboxGateway()).(*serviceImpl)
	ctx := context.Background()

	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	nowUTC := time.Now().UTC()
	tomorrow := nowUTC.In(loc).AddDate(0, 0, 1).Format("2006-01-02")
	t1, _ := time.ParseInLocation("2006-01-02 15:04", tomorrow+" 09:00", loc)
	t2, _ := time.ParseInLocation("2006-01-02 15:04", tomorrow+" 14:30", loc)
	t3, _ := time.ParseInLocation("2006-01-02 15:04", tomorrow+" 16:00", loc)
	slot1 := t1.UTC()
	slot2 := t2.UTC()
	slot3 := t3.UTC()

	// 1. Create hold requires confirm_patient=true and valid doctor daily_slots grid
	if _, err := svc.CreateHold(ctx, ownerID, "k-no-confirm", CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slot1, ConfirmPatient: false,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed without confirm_patient, got %v", err)
	}
	if _, err := svc.CreateHold(ctx, ownerID, "k-off-grid", CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slot1.Add(15 * time.Minute), ConfirmPatient: true,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for off-grid slot, got %v", err)
	}

	// 2. Valid hold + duplicate slot conflict
	h1, err := svc.CreateHold(ctx, ownerID, "k-hold-1", CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slot1, ConfirmPatient: true, Reason: "Checkup",
	})
	if err != nil || h1.Booking.Status != StatusHeld {
		t.Fatalf("expected HELD booking, got %+v err=%v", h1, err)
	}
	if _, err := svc.CreateHold(ctx, ownerID, "k-hold-dup", CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slot1, ConfirmPatient: true,
	}); !errors.Is(err, ErrSlotUnavailable) {
		t.Fatalf("expected ErrSlotUnavailable for double booking, got %v", err)
	}

	// 3. Checkout + Sandbox pay -> CONFIRMED
	co, err := svc.CreateCheckout(ctx, ownerID, h1.Booking.BookingID)
	if err != nil || co.ActionType != ActionTypeSandbox {
		t.Fatalf("expected SANDBOX checkout, got %+v err=%v", co, err)
	}
	paid, err := svc.SandboxPay(ctx, ownerID, h1.Booking.BookingID, SandboxPayRequest{Outcome: SandboxPayConfirmed})
	if err != nil || paid.Booking.Status != StatusConfirmed || paid.PaymentStatus != TxStatusVerified {
		t.Fatalf("expected CONFIRMED + VERIFIED payment, got %+v err=%v", paid, err)
	}

	// 4. Reschedule to same slot -> 422; reschedule to occupied slot -> 409 keeping original slot; valid reschedule -> slot2
	if _, err := svc.RescheduleBooking(ctx, ownerID, h1.Booking.BookingID, "k-rs-same", RescheduleRequest{
		NewSlotStartAt: slot1, ExpectedVersion: paid.Booking.Version,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for identical reschedule slot, got %v", err)
	}
	hOcc, _ := svc.CreateHold(ctx, ownerID, "k-hold-occ", CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slot3, ConfirmPatient: true,
	})
	if _, err := svc.RescheduleBooking(ctx, ownerID, h1.Booking.BookingID, "k-rs-occ", RescheduleRequest{
		NewSlotStartAt: slot3, ExpectedVersion: paid.Booking.Version,
	}); !errors.Is(err, ErrSlotUnavailable) {
		t.Fatalf("expected ErrSlotUnavailable when target slot occupied, got %v", err)
	}
	still1, _, _, _ := repo.GetBookingDetail(ctx, h1.Booking.BookingID)
	if !still1.SlotStartAt.Equal(slot1) {
		t.Fatalf("expected original slot %s preserved after failed reschedule, got %s", slot1, still1.SlotStartAt)
	}
	rs, err := svc.RescheduleBooking(ctx, ownerID, h1.Booking.BookingID, "k-rs-1", RescheduleRequest{
		NewSlotStartAt: slot2, ExpectedVersion: paid.Booking.Version,
	})
	if err != nil || !rs.Booking.SlotStartAt.Equal(slot2) {
		t.Fatalf("expected rescheduled booking at %s, got %+v err=%v", slot2, rs, err)
	}

	// 5. Cancel within cutoff creates refund; SandboxGateway.CreateRefund auto-verifies refund
	canceled, err := svc.CancelBooking(ctx, ownerID, h1.Booking.BookingID, "k-cancel-1", CancelBookingRequest{
		Reason: "Schedule changed", ExpectedVersion: rs.Booking.Version,
	})
	if err != nil || canceled.Booking.Status != StatusCanceled || canceled.Refund == nil || canceled.Refund.Status != TxStatusVerified {
		t.Fatalf("expected CANCELED with VERIFIED sandbox refund, got %+v err=%v", canceled, err)
	}

	// 6. Expired hold checkout -> 409 HOLD_EXPIRED
	svc.nowFn = func() time.Time { return nowUTC.Add(10 * time.Minute) }
	if _, err := svc.CreateCheckout(ctx, ownerID, hOcc.Booking.BookingID); !errors.Is(err, ErrHoldExpired) {
		t.Fatalf("expected ErrHoldExpired when checking out expired hold, got %v", err)
	}
	svc.nowFn = func() time.Time { return nowUTC }

	// 7. Post-cutoff cancel (< 2h) gives 0 refund and post-cutoff reschedule returns 409
	hLate, err := svc.CreateHold(ctx, ownerID, "k-hold-late-cut", CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slot1, ConfirmPatient: true,
	})
	if err != nil {
		t.Fatalf("create hold for cutoff test: %v", err)
	}
	paidLate, _ := svc.SandboxPay(ctx, ownerID, hLate.Booking.BookingID, SandboxPayRequest{Outcome: SandboxPayConfirmed})
	svc.nowFn = func() time.Time { return slot1.Add(-90 * time.Minute) }
	if _, err := svc.RescheduleBooking(ctx, ownerID, hLate.Booking.BookingID, "k-rs-cut", RescheduleRequest{
		NewSlotStartAt: slot2, ExpectedVersion: paidLate.Booking.Version,
	}); !errors.Is(err, ErrResourceState) {
		t.Fatalf("expected ErrResourceState on post-cutoff reschedule, got %v", err)
	}
	cxLate, err := svc.CancelBooking(ctx, ownerID, hLate.Booking.BookingID, "k-cx-cut", CancelBookingRequest{
		Reason: "Too late", ExpectedVersion: paidLate.Booking.Version,
	})
	if err != nil || cxLate.Booking.Status != StatusCanceled || cxLate.Refund != nil {
		t.Fatalf("expected CANCELED with nil refund after cutoff, got %+v err=%v", cxLate, err)
	}
	svc.nowFn = func() time.Time { return nowUTC }

	// 8. Paid after hold expiry -> PAID_UNCONFIRMED -> RequestRefund (s54 -> s58)
	h2, _ := svc.CreateHold(ctx, ownerID, "k-hold-2", CreateHoldRequest{
		DoctorID: docID, PatientProfileID: profileID, SlotStartAt: slot1, ConfirmPatient: true,
	})
	late, err := svc.SandboxPay(ctx, ownerID, h2.Booking.BookingID, SandboxPayRequest{Outcome: SandboxPayLateAfterExpiry})
	if err != nil || late.Booking.Status != StatusPaidUnconfirmed || !late.NeedsRefund {
		t.Fatalf("expected PAID_UNCONFIRMED with needs_refund=true, got %+v err=%v", late, err)
	}
	ucRef, err := svc.RequestRefund(ctx, ownerID, h2.Booking.BookingID, RequestRefundRequest{Reason: "Hold expired"})
	if err != nil || ucRef.Refund == nil {
		t.Fatalf("expected refund initiated for PAID_UNCONFIRMED, got %+v err=%v", ucRef, err)
	}

	// 9. StripeGateway mock server: CreateCheckout, CreateRefund, HandleStripeWebhook (payment_intent.succeeded & charge.refunded & replay rejected)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/payment_intents":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "pi_mock_1", "client_secret": "pi_mock_1_secret_abc"})
		case "/v1/refunds":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "re_mock_1", "status": "pending"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	secret := "whsec_test_123456"
	gw := NewStripeGateway(config.PaymentConfig{
		Gateway:             config.PaymentGatewayStripe,
		StripeSecretKey:     "sk_test_123",
		StripeWebhookSecret: secret,
		StripeAPIBaseURL:    srv.URL,
	})
	gw.nowFn = func() time.Time { return nowUTC }

	coStripe, err := gw.CreateCheckout(ctx, CheckoutInput{ReferenceCode: "PAY-MOCK1", AmountMinor: 240000, Currency: "VND", BookingCode: "HM-1"})
	if err != nil || coStripe.ExternalTxID != "pi_mock_1" || coStripe.ClientSecret == "" {
		t.Fatalf("expected Stripe checkout instruction, got %+v err=%v", coStripe, err)
	}
	rfStripe, err := gw.CreateRefund(ctx, RefundInput{ReferenceCode: "REF-MOCK1", PaymentIntentID: "pi_mock_1", BookingID: h2.Booking.BookingID, AmountMinor: 240000})
	if err != nil || rfStripe.ExternalTxID != "re_mock_1" || rfStripe.Status != TxStatusPending {
		t.Fatalf("expected Stripe PENDING refund, got %+v err=%v", rfStripe, err)
	}

	whPay, _ := json.Marshal(map[string]any{
		"type": StripeEventPaymentIntentSucceeded,
		"data": map[string]any{"object": map[string]any{"id": "pi_mock_1", "amount": 240000, "metadata": map[string]string{"reference_code": "PAY-MOCK1"}}},
	})
	hdr := make(http.Header)
	hdr.Set(HeaderStripeSig, stripeutil.SignPayload(whPay, secret, nowUTC))
	ev, err := gw.ParseWebhook(ctx, hdr, whPay)
	if err != nil || ev.EventType != StripeEventPaymentIntentSucceeded || ev.ReferenceCode != "PAY-MOCK1" {
		t.Fatalf("expected parsed payment_intent.succeeded, got %+v err=%v", ev, err)
	}

	staleHdr := make(http.Header)
	staleHdr.Set(HeaderStripeSig, stripeutil.SignPayload(whPay, secret, nowUTC.Add(-10*time.Minute)))
	if _, err := gw.ParseWebhook(ctx, staleHdr, whPay); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("expected ErrInvalidSignature for replay-expired webhook, got %v", err)
	}

	whRef, _ := json.Marshal(map[string]any{
		"type": StripeEventChargeRefunded,
		"data": map[string]any{"object": map[string]any{"id": "ch_mock_1", "payment_intent": "pi_mock_1", "metadata": map[string]string{"refund_ref": ucRef.Refund.ReferenceCode}}},
	})
	stripeSvc := NewService(repo, stubConsultAuthz{ownerID: ownerID}, gw).(*serviceImpl)
	stripeSvc.nowFn = func() time.Time { return nowUTC }
	refHdr := make(http.Header)
	refHdr.Set(HeaderStripeSig, stripeutil.SignPayload(whRef, secret, nowUTC))
	whRes, err := stripeSvc.HandleStripeWebhook(ctx, refHdr, whRef)
	if err != nil || whRes.Result != WebhookResultProcessed {
		t.Fatalf("expected PROCESSED charge.refunded webhook, got %+v err=%v", whRes, err)
	}
	_, _, rfAfter, _ := repo.GetBookingDetail(ctx, h2.Booking.BookingID)
	if rfAfter == nil || rfAfter.Status != TxStatusVerified {
		t.Fatalf("expected refund marked VERIFIED by charge.refunded webhook, got %+v", rfAfter)
	}

	unconf := NewStripeGateway(config.PaymentConfig{Gateway: config.PaymentGatewayStripe})
	if _, err := unconf.ParseWebhook(ctx, http.Header{}, whPay); !errors.Is(err, ErrGatewayUnconfigured) {
		t.Fatalf("expected ErrGatewayUnconfigured when webhook secret missing, got %v", err)
	}
}
