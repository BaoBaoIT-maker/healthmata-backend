package consultation_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"

	"healthmata/internal/config"
	"healthmata/internal/consultation"
	"healthmata/pkg/id"
)

func openIntegrationDB(t *testing.T) *sql.DB {
	t.Helper()
	_ = godotenv.Load("../../.env")
	dsn := strings.TrimSpace(os.Getenv(config.EnvDatabaseURL))
	if dsn == "" {
		t.Skip("skipping PostgreSQL integration test: DATABASE_URL is empty")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("skipping PostgreSQL integration test: open db failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		t.Skipf("skipping PostgreSQL integration test: db unreachable: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPostgreSQL_ConsultationFlow14_15_Integration(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	ownerID := id.NewUUID()
	profileID := id.NewUUID()
	ownerEmail := "it-cons-" + ownerID[:8] + "@example.com"
	docID := "d0000000-0000-4000-8000-000000000001"
	nowUTC := time.Now().UTC()
	slot1 := nowUTC.Truncate(time.Hour).Add(48 * time.Hour)
	slot2 := slot1.Add(4 * time.Hour)
	bookingID := id.NewUUID()
	conflictID := id.NewUUID()
	lateID := id.NewUUID()

	t.Cleanup(func() {
		cc, cancelClean := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancelClean()
		_, _ = db.ExecContext(cc, `DELETE FROM booking_transactions WHERE booking_id IN ($1::uuid, $2::uuid, $3::uuid)`, bookingID, conflictID, lateID)
		_, _ = db.ExecContext(cc, `DELETE FROM consultation_bookings WHERE id IN ($1::uuid, $2::uuid, $3::uuid)`, bookingID, conflictID, lateID)
		_, _ = db.ExecContext(cc, `DELETE FROM profiles WHERE id = $1::uuid`, profileID)
		_, _ = db.ExecContext(cc, `DELETE FROM users WHERE id = $1::uuid`, ownerID)
	})

	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, full_name, email, status, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT Consult Owner', $2, 'active', $3, TRUE)`, ownerID, ownerEmail, nowUTC); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'IT Consult Profile', 'UTC')`, profileID, ownerID); err != nil {
		t.Fatalf("insert profile: %v", err)
	}

	repo := consultation.NewRepository(db)
	docs, err := repo.ListActiveDoctors(ctx, "")
	if err != nil || len(docs) < 3 {
		t.Fatalf("expected >= 3 seeded doctors, got %d err=%v", len(docs), err)
	}

	// 1. Create hold + verify double-booking blocked by partial unique index (409 SLOT_UNAVAILABLE)
	hold1, err := repo.CreateHoldTx(ctx, consultation.Booking{
		ID: bookingID, BookingCode: "HM-IT-" + bookingID[:6], DoctorID: docID,
		PatientProfileID: &profileID, BookerAccountID: &ownerID,
		SlotStartAt: slot1, SlotEndAt: slot1.Add(30 * time.Minute),
		Reason: "IT test", HoldExpiresAt: nowUTC.Add(5 * time.Minute),
		QuoteAmountMinor: 240000, PlatformFeeMinor: 40000, Currency: "VND", CancelCutoffHours: 2,
	}, "it-hold-"+bookingID[:8], "hash-1", nowUTC)
	if err != nil || hold1.Booking.Status != consultation.StatusHeld {
		t.Fatalf("CreateHoldTx failed: %+v err=%v", hold1, err)
	}
	if _, err := repo.CreateHoldTx(ctx, consultation.Booking{
		ID: conflictID, BookingCode: "HM-CF-" + conflictID[:6], DoctorID: docID,
		PatientProfileID: &profileID, BookerAccountID: &ownerID,
		SlotStartAt: slot1, SlotEndAt: slot1.Add(30 * time.Minute),
		HoldExpiresAt: nowUTC.Add(5 * time.Minute), QuoteAmountMinor: 240000, Currency: "VND", CancelCutoffHours: 2,
	}, "it-cf-"+conflictID[:8], "hash-2", nowUTC); !errors.Is(err, consultation.ErrSlotUnavailable) {
		t.Fatalf("expected ErrSlotUnavailable on double booking, got %v", err)
	}

	// 2. Checkout + verify payment -> CONFIRMED
	ref1 := "PAY-IT-" + bookingID[:8]
	if _, _, _, err := repo.CreateOrGetPendingChargeTx(ctx, ownerID, bookingID, ref1, nowUTC); err != nil {
		t.Fatalf("CreateOrGetPendingChargeTx failed: %v", err)
	}
	paid, err := repo.ApplyPaymentVerifiedTx(ctx, ref1, "pi_it_1", 240000, false, nowUTC)
	if err != nil || paid.Booking.Status != consultation.StatusConfirmed {
		t.Fatalf("expected CONFIRMED booking, got %+v err=%v", paid, err)
	}

	// 3. Reschedule atomically to slot2
	rs, err := repo.RescheduleBookingTx(ctx, ownerID, bookingID, slot2, slot2.Add(30*time.Minute), paid.Booking.Version, "it-rs-"+bookingID[:8], "hash-rs", nowUTC)
	if err != nil || !rs.Booking.SlotStartAt.Equal(slot2) {
		t.Fatalf("RescheduleBookingTx failed: %+v err=%v", rs, err)
	}

	// 4. Cancel within cutoff -> CANCELED + PENDING refund -> poll PROCESSING -> VERIFIED
	canceled, err := repo.CancelBookingTx(ctx, ownerID, bookingID, "Changed mind", rs.Booking.Version, "it-cx-"+bookingID[:8], "hash-cx", nowUTC)
	if err != nil || canceled.Booking.Status != consultation.StatusCanceled || canceled.Refund == nil {
		t.Fatalf("CancelBookingTx failed: %+v err=%v", canceled, err)
	}
	rf1, err := repo.PollOrAdvanceRefundTx(ctx, ownerID, bookingID, true, nowUTC)
	if err != nil || rf1.Status != consultation.TxStatusProcessing {
		t.Fatalf("expected PROCESSING refund, got %+v err=%v", rf1, err)
	}
	rf2, err := repo.PollOrAdvanceRefundTx(ctx, ownerID, bookingID, true, nowUTC)
	if err != nil || rf2.Status != consultation.TxStatusVerified {
		t.Fatalf("expected VERIFIED refund, got %+v err=%v", rf2, err)
	}

	// 5. Late payment after hold expiry -> PAID_UNCONFIRMED -> RequestRefundForUnconfirmedTx
	if _, err := repo.CreateHoldTx(ctx, consultation.Booking{
		ID: lateID, BookingCode: "HM-LT-" + lateID[:6], DoctorID: docID,
		PatientProfileID: &profileID, BookerAccountID: &ownerID,
		SlotStartAt: slot1, SlotEndAt: slot1.Add(30 * time.Minute),
		HoldExpiresAt: nowUTC.Add(5 * time.Minute), QuoteAmountMinor: 240000, Currency: "VND", CancelCutoffHours: 2,
	}, "it-lt-"+lateID[:8], "hash-lt", nowUTC); err != nil {
		t.Fatalf("CreateHoldTx late booking failed: %v", err)
	}
	ref2 := "PAY-LT-" + lateID[:8]
	if _, _, _, err := repo.CreateOrGetPendingChargeTx(ctx, ownerID, lateID, ref2, nowUTC); err != nil {
		t.Fatalf("CreateOrGetPendingChargeTx late failed: %v", err)
	}
	latePaid, err := repo.ApplyPaymentVerifiedTx(ctx, ref2, "pi_lt_1", 240000, true, nowUTC)
	if err != nil || latePaid.Booking.Status != consultation.StatusPaidUnconfirmed || !latePaid.NeedsRefund {
		t.Fatalf("expected PAID_UNCONFIRMED, got %+v err=%v", latePaid, err)
	}
	ucRef, err := repo.RequestRefundForUnconfirmedTx(ctx, ownerID, lateID, "Slot expired", nowUTC)
	if err != nil || ucRef.Refund == nil || ucRef.Refund.Status != consultation.TxStatusPending {
		t.Fatalf("RequestRefundForUnconfirmedTx failed: %+v err=%v", ucRef, err)
	}

	// 6. Owner can read a booking booked by a caregiver for their profile + OnAccountLockedTx cancels future CONFIRMED & anonymizes
	caregiverID := id.NewUUID()
	caregiverEmail := "it-cg-" + caregiverID[:8] + "@example.com"
	cgHoldID := id.NewUUID()
	cgConfID := id.NewUUID()
	t.Cleanup(func() {
		cc, cancelClean := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancelClean()
		_, _ = db.ExecContext(cc, `DELETE FROM booking_transactions WHERE booking_id IN ($1::uuid, $2::uuid)`, cgHoldID, cgConfID)
		_, _ = db.ExecContext(cc, `DELETE FROM consultation_bookings WHERE id IN ($1::uuid, $2::uuid)`, cgHoldID, cgConfID)
		_, _ = db.ExecContext(cc, `DELETE FROM users WHERE id = $1::uuid`, caregiverID)
	})
	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, full_name, email, status, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT Caregiver', $2, 'active', $3, TRUE)`, caregiverID, caregiverEmail, nowUTC); err != nil {
		t.Fatalf("insert caregiver: %v", err)
	}
	if _, err := repo.CreateHoldTx(ctx, consultation.Booking{
		ID: cgHoldID, BookingCode: "HM-CH-" + cgHoldID[:6], DoctorID: docID,
		PatientProfileID: &profileID, BookerAccountID: &caregiverID,
		SlotStartAt: slot1, SlotEndAt: slot1.Add(30 * time.Minute),
		HoldExpiresAt: nowUTC.Add(5 * time.Minute), QuoteAmountMinor: 240000, Currency: "VND", CancelCutoffHours: 2,
	}, "it-ch-"+cgHoldID[:8], "hash-ch", nowUTC); err != nil {
		t.Fatalf("caregiver hold failed: %v", err)
	}
	if _, err := repo.CreateHoldTx(ctx, consultation.Booking{
		ID: cgConfID, BookingCode: "HM-CC-" + cgConfID[:6], DoctorID: docID,
		PatientProfileID: &profileID, BookerAccountID: &caregiverID,
		SlotStartAt: slot2, SlotEndAt: slot2.Add(30 * time.Minute),
		HoldExpiresAt: nowUTC.Add(5 * time.Minute), QuoteAmountMinor: 240000, Currency: "VND", CancelCutoffHours: 2,
	}, "it-cc-"+cgConfID[:8], "hash-cc", nowUTC); err != nil {
		t.Fatalf("caregiver conf hold failed: %v", err)
	}
	cgRef := "PAY-CC-" + cgConfID[:8]
	if _, _, _, err := repo.CreateOrGetPendingChargeTx(ctx, caregiverID, cgConfID, cgRef, nowUTC); err != nil {
		t.Fatalf("caregiver checkout failed: %v", err)
	}
	if _, err := repo.ApplyPaymentVerifiedTx(ctx, cgRef, "pi_cc_1", 240000, false, nowUTC); err != nil {
		t.Fatalf("caregiver verify payment failed: %v", err)
	}

	ownerList, err := repo.ListBookingsByBooker(ctx, ownerID, 20, nowUTC)
	if err != nil {
		t.Fatalf("ListBookingsByBooker owner failed: %v", err)
	}
	foundCG := false
	for _, item := range ownerList {
		if item.BookingID == cgConfID {
			foundCG = true
			break
		}
	}
	if !foundCG {
		t.Fatalf("expected profile owner to see caregiver-booked consultation %s", cgConfID)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx for OnAccountLockedTx: %v", err)
	}
	if err := consultation.OnAccountLockedTx(ctx, tx, caregiverID, nowUTC); err != nil {
		_ = tx.Rollback()
		t.Fatalf("OnAccountLockedTx failed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit OnAccountLockedTx: %v", err)
	}

	var holdSt, confSt string
	var holdBooker, confBooker sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT status, booker_account_id::text FROM consultation_bookings WHERE id = $1::uuid`, cgHoldID).Scan(&holdSt, &holdBooker); err != nil {
		t.Fatalf("check held booking after account lock: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT status, booker_account_id::text FROM consultation_bookings WHERE id = $1::uuid`, cgConfID).Scan(&confSt, &confBooker); err != nil {
		t.Fatalf("check confirmed booking after account lock: %v", err)
	}
	if holdSt != consultation.StatusHoldExpired || holdBooker.Valid {
		t.Fatalf("expected HELD -> HOLD_EXPIRED and NULL booker, got status=%s bookerValid=%v", holdSt, holdBooker.Valid)
	}
	if confSt != consultation.StatusCanceled || confBooker.Valid {
		t.Fatalf("expected future CONFIRMED -> CANCELED and NULL booker, got status=%s bookerValid=%v", confSt, confBooker.Valid)
	}
}

func TestPostgreSQL_ConsultationFlow16_Integration(t *testing.T) {
	db := openIntegrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	ownerID := id.NewUUID()
	profileID := id.NewUUID()
	bookingID := id.NewUUID()
	docID := "d0000000-0000-4000-8000-000000000001"
	nowUTC := time.Now().UTC()
	slot1 := nowUTC.Truncate(time.Hour).Add(72 * time.Hour)

	t.Cleanup(func() {
		cc, cancelClean := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancelClean()
		_, _ = db.ExecContext(cc, `DELETE FROM consultation_documents WHERE booking_id = $1::uuid`, bookingID)
		_, _ = db.ExecContext(cc, `DELETE FROM consultation_sessions WHERE booking_id = $1::uuid`, bookingID)
		_, _ = db.ExecContext(cc, `DELETE FROM consultation_packets WHERE booking_id = $1::uuid`, bookingID)
		_, _ = db.ExecContext(cc, `DELETE FROM booking_transactions WHERE booking_id = $1::uuid`, bookingID)
		_, _ = db.ExecContext(cc, `DELETE FROM consultation_bookings WHERE id = $1::uuid`, bookingID)
		_, _ = db.ExecContext(cc, `DELETE FROM profiles WHERE id = $1::uuid`, profileID)
		_, _ = db.ExecContext(cc, `DELETE FROM users WHERE id = $1::uuid`, ownerID)
	})

	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, full_name, email, status, email_verified_at, first_setup_completed) VALUES ($1::uuid, 'IT F16 Owner', $2, 'active', $3, TRUE)`, ownerID, "it-f16-"+ownerID[:8]+"@example.com", nowUTC); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO profiles (id, owner_account_id, display_name, timezone) VALUES ($1::uuid, $2::uuid, 'IT F16 Profile', 'UTC')`, profileID, ownerID); err != nil {
		t.Fatalf("insert profile: %v", err)
	}

	repo := consultation.NewRepository(db)
	if _, err := repo.CreateHoldTx(ctx, consultation.Booking{
		ID: bookingID, BookingCode: "HM-F16-" + bookingID[:6], DoctorID: docID,
		PatientProfileID: &profileID, BookerAccountID: &ownerID,
		SlotStartAt: slot1, SlotEndAt: slot1.Add(30 * time.Minute),
		HoldExpiresAt: nowUTC.Add(5 * time.Minute), QuoteAmountMinor: 240000, Currency: "VND", CancelCutoffHours: 2,
	}, "it-f16-"+bookingID[:8], "hash-f16", nowUTC); err != nil {
		t.Fatalf("CreateHoldTx: %v", err)
	}
	ref := "PAY-F16-" + bookingID[:8]
	if _, _, _, err := repo.CreateOrGetPendingChargeTx(ctx, ownerID, bookingID, ref, nowUTC); err != nil {
		t.Fatalf("CreateOrGetPendingChargeTx: %v", err)
	}
	if _, err := repo.ApplyPaymentVerifiedTx(ctx, ref, "pi_f16_1", 240000, false, nowUTC); err != nil {
		t.Fatalf("ApplyPaymentVerifiedTx: %v", err)
	}

	// 1. Share & revoke packet (server captures snapshot)
	p, err := repo.SharePacketTx(ctx, bookingID, ownerID, []string{consultation.ScopeMedicine, consultation.ScopeHealth}, nowUTC)
	if err != nil || p.Version != 1 || p.Status != consultation.PacketActive {
		t.Fatalf("SharePacketTx failed: %+v err=%v", p, err)
	}
	if _, err := repo.RevokePacketTx(ctx, bookingID, ownerID, nowUTC); err != nil {
		t.Fatalf("RevokePacketTx failed: %v", err)
	}
	active, err := repo.GetActivePacket(ctx, bookingID, nowUTC)
	if err != nil || active != nil {
		t.Fatalf("expected nil active packet after revoke, got %+v err=%v", active, err)
	}

	// 2. Join -> End -> Rejoin rejected -> ConfirmService separate
	sess, err := repo.UpsertSessionOnJoinTx(ctx, bookingID, "SANDBOX", "hm-room-"+bookingID+"-v2", consultation.RolePatient, nowUTC)
	if err != nil || sess.Status != consultation.SessionConnected {
		t.Fatalf("UpsertSessionOnJoinTx failed: %+v err=%v", sess, err)
	}
	if _, err := repo.EndSessionTx(ctx, bookingID, ownerID, nowUTC); err != nil {
		t.Fatalf("EndSessionTx failed: %v", err)
	}
	if _, err := repo.UpsertSessionOnJoinTx(ctx, bookingID, "SANDBOX", "hm-room-"+bookingID+"-v2", consultation.RolePatient, nowUTC); !errors.Is(err, consultation.ErrSessionEnded) {
		t.Fatalf("expected ErrSessionEnded on rejoin, got %v", err)
	}
	conf, err := repo.ConfirmServiceTx(ctx, bookingID, ownerID, nowUTC)
	if err != nil || conf.ServiceConfirmedAt == nil {
		t.Fatalf("ConfirmServiceTx failed: %+v err=%v", conf, err)
	}

	// 3. Draft -> Publish v1 -> Amend v2 (requires reason)
	if _, err := repo.UpsertDocumentDraftTx(ctx, bookingID, ownerID, "IT Summary", "Draft body", nowUTC); err != nil {
		t.Fatalf("UpsertDocumentDraftTx failed: %v", err)
	}
	patDocs, err := repo.ListBookingDocuments(ctx, bookingID, false)
	if err != nil || len(patDocs) != 0 {
		t.Fatalf("expected 0 published docs before publish, got %d err=%v", len(patDocs), err)
	}
	if _, err := repo.PublishDocumentTx(ctx, bookingID, ownerID, "", "", "", nowUTC); err != nil {
		t.Fatalf("PublishDocumentTx v1 failed: %v", err)
	}
	if _, err := repo.PublishDocumentTx(ctx, bookingID, ownerID, "IT Summary v2", "Amended body", "", nowUTC); !errors.Is(err, consultation.ErrValidationFailed) {
		t.Fatalf("expected amendment_reason validation error, got %v", err)
	}
	if _, err := repo.PublishDocumentTx(ctx, bookingID, ownerID, "IT Summary v2", "Amended body", "Updated note", nowUTC); err != nil {
		t.Fatalf("PublishDocumentTx v2 failed: %v", err)
	}
	allPub, err := repo.ListBookingDocuments(ctx, bookingID, false)
	if err != nil || len(allPub) != 2 || *allPub[0].Version != 2 || *allPub[1].Version != 1 {
		t.Fatalf("expected [v2, v1] published docs, got %+v err=%v", allPub, err)
	}
}
