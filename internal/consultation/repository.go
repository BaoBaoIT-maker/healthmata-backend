package consultation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"healthmata/internal/config"
	"healthmata/pkg/id"
)

const (
	pgUniqueViolation             = "23505"
	constraintDoctorSlotActiveIdx = "uq_consultation_bookings_doctor_slot_active"
)

// Repository defines persistence operations for Flows 14 & 15 (strict 3NF: 3 tables).
type Repository interface {
	ListActiveDoctors(ctx context.Context, query string) ([]Doctor, error)
	GetDoctorByID(ctx context.Context, doctorID string) (*Doctor, error)
	ListOccupiedSlotStarts(ctx context.Context, doctorID string, startUTC, endUTC, nowUTC time.Time) ([]time.Time, error)

	CreateHoldTx(ctx context.Context, booking Booking, idempotencyKey, payloadHash string, nowUTC time.Time) (*BookingActionResponse, error)
	GetBookingAccess(ctx context.Context, bookingID string) (*Booking, error)
	GetBookingDetail(ctx context.Context, bookingID string) (*Booking, string, *BookingTransaction, error)
	ListBookingsByBooker(ctx context.Context, actorID string, limit int, nowUTC time.Time) ([]BookingView, error)

	CreateOrGetPendingChargeTx(ctx context.Context, actorID, bookingID, refCode string, nowUTC time.Time) (*Booking, *BookingTransaction, bool, error)
	AttachChargeExternalID(ctx context.Context, txID, externalTxID string, nowUTC time.Time) error
	GetLatestVerifiedChargeTx(ctx context.Context, bookingID string) (*BookingTransaction, error)
	ApplyPaymentVerifiedTx(ctx context.Context, referenceCode, externalTxID string, amountMinor int64, forceLateAfterExpiry bool, nowUTC time.Time) (*PaymentResultResponse, error)
	AttachRefundResult(ctx context.Context, bookingID, refundRef, externalTxID, status string, nowUTC time.Time) (*RefundView, error)
	ApplyRefundSucceededTx(ctx context.Context, refundRef, paymentIntentID, externalTxID string, nowUTC time.Time) error

	RescheduleBookingTx(ctx context.Context, actorID, bookingID string, newStart, newEnd time.Time, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*BookingActionResponse, error)
	CancelBookingTx(ctx context.Context, actorID, bookingID, reason string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*BookingActionResponse, error)
	RequestRefundForUnconfirmedTx(ctx context.Context, actorID, bookingID, reason string, nowUTC time.Time) (*BookingActionResponse, error)
	PollOrAdvanceRefundTx(ctx context.Context, actorID, bookingID string, advanceSandbox bool, nowUTC time.Time) (*RefundView, error)

	// Flow 16 — Doctor directory, packets, live sessions & post-consultation documents
	GetDoctorByAccountID(ctx context.Context, accountID string) (*Doctor, error)
	ListDoctorBookings(ctx context.Context, doctorID string, limit int, nowUTC time.Time) ([]BookingView, error)

	SharePacketTx(ctx context.Context, bookingID, actorID string, scopes []string, nowUTC time.Time) (*ConsultationPacket, error)
	GetActivePacket(ctx context.Context, bookingID string, nowUTC time.Time) (*ConsultationPacket, error)
	RevokePacketTx(ctx context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationPacket, error)

	UpsertSessionOnJoinTx(ctx context.Context, bookingID, channel, roomName, role string, nowUTC time.Time) (*ConsultationSession, error)
	GetSessionSummary(ctx context.Context, bookingID string, nowUTC time.Time) (*SessionSummary, error)
	EndSessionTx(ctx context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationSession, error)
	ConfirmServiceTx(ctx context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationSession, error)

	UpsertDocumentDraftTx(ctx context.Context, bookingID, authorID, title, body string, nowUTC time.Time) (*ConsultationDocument, error)
	PublishDocumentTx(ctx context.Context, bookingID, authorID, title, body, amendmentReason string, nowUTC time.Time) (*ConsultationDocument, error)
	ListBookingDocuments(ctx context.Context, bookingID string, includeDraft bool) ([]ConsultationDocument, error)
}

type pgRepository struct {
	db *sql.DB
}

// NewRepository constructs a PostgreSQL-backed consultation Repository.
func NewRepository(db *sql.DB) Repository {
	return &pgRepository{db: db}
}

func isSlotConflict(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation && pgErr.ConstraintName == constraintDoctorSlotActiveIdx
}

func checkOpTx(ctx context.Context, tx *sql.Tx, actorID, key, payloadHash string) ([]byte, bool, error) {
	if strings.TrimSpace(key) == "" {
		return nil, false, nil
	}
	var existingHash string
	var raw []byte
	err := tx.QueryRowContext(ctx, `
		SELECT payload_hash, response_payload
		FROM operations
		WHERE actor_account_id = $1::uuid AND id = $2
	`, actorID, key).Scan(&existingHash, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("lookup consultation operation: %w", err)
	}
	if existingHash != payloadHash {
		return nil, true, ErrOperationKeyReused
	}
	return raw, true, nil
}

func saveOpTx(ctx context.Context, tx *sql.Tx, actorID, profileID, opID, cmdType, payloadHash string, resp any) error {
	if strings.TrimSpace(opID) == "" {
		return nil
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal consultation operation: %w", err)
	}
	var profileArg any
	if strings.TrimSpace(profileID) != "" {
		profileArg = profileID
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operations (id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`, opID, actorID, profileArg, OperationScopeConsultation, cmdType, payloadHash, OpStatusSucceeded, b); err != nil {
		return fmt.Errorf("save consultation operation: %w", err)
	}
	return nil
}

func nullStrPtr(p *string) any {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	return *p
}

const doctorCols = `
	id, account_id::text, full_name, specialty_i18n, bio_i18n, experience_years,
	languages, timezone, slot_duration_minutes, daily_slots,
	consultation_fee_minor, platform_fee_minor, currency, status, version, updated_at
`

func scanDoctor(row interface{ Scan(...any) error }) (Doctor, error) {
	var (
		d                                     Doctor
		acc                                   sql.NullString
		specRaw, bioRaw, langRaw, dailyRaw []byte
	)
	if err := row.Scan(
		&d.ID, &acc, &d.FullName, &specRaw, &bioRaw, &d.ExperienceYears,
		&langRaw, &d.Timezone, &d.SlotDurationMinutes, &dailyRaw,
		&d.ConsultationFeeMinor, &d.PlatformFeeMinor, &d.Currency, &d.Status, &d.Version, &d.UpdatedAt,
	); err != nil {
		return d, err
	}
	if acc.Valid {
		v := acc.String
		d.AccountID = &v
	}
	_ = json.Unmarshal(specRaw, &d.SpecialtyI18n)
	_ = json.Unmarshal(bioRaw, &d.BioI18n)
	_ = json.Unmarshal(langRaw, &d.Languages)
	_ = json.Unmarshal(dailyRaw, &d.DailySlots)
	return d, nil
}

func (r *pgRepository) ListActiveDoctors(ctx context.Context, query string) ([]Doctor, error) {
	q := strings.TrimSpace(strings.ToLower(query))
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+doctorCols+`
		FROM doctors
		WHERE status = $1
			AND ($2 = '' OR LOWER(full_name) LIKE '%' || $2 || '%' OR LOWER(specialty_i18n::text) LIKE '%' || $2 || '%')
		ORDER BY full_name ASC
	`, DoctorStatusActive, q)
	if err != nil {
		return nil, fmt.Errorf("list active doctors: %w", err)
	}
	defer rows.Close()

	out := make([]Doctor, 0)
	for rows.Next() {
		d, err := scanDoctor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *pgRepository) GetDoctorByID(ctx context.Context, doctorID string) (*Doctor, error) {
	d, err := scanDoctor(r.db.QueryRowContext(ctx, `SELECT `+doctorCols+` FROM doctors WHERE id = $1::uuid`, doctorID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get doctor: %w", err)
	}
	return &d, nil
}

func (r *pgRepository) ListOccupiedSlotStarts(ctx context.Context, doctorID string, startUTC, endUTC, nowUTC time.Time) ([]time.Time, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT slot_start_at
		FROM consultation_bookings
		WHERE doctor_id = $1::uuid
			AND slot_start_at >= $2 AND slot_start_at < $3
			AND (status = $4 OR (status = $5 AND hold_expires_at > $6))
	`, doctorID, startUTC, endUTC, StatusConfirmed, StatusHeld, nowUTC)
	if err != nil {
		return nil, fmt.Errorf("list occupied slots: %w", err)
	}
	defer rows.Close()

	out := make([]time.Time, 0)
	for rows.Next() {
		var ts time.Time
		if err := rows.Scan(&ts); err != nil {
			return nil, err
		}
		out = append(out, ts.UTC())
	}
	return out, rows.Err()
}

const bookingCols = `
	b.id, b.booking_code, b.doctor_id, d.account_id::text, d.status, d.full_name, d.timezone, d.slot_duration_minutes,
	b.patient_profile_id::text, p.owner_account_id::text, b.booker_account_id::text,
	b.slot_start_at, b.slot_end_at, b.reason, b.status, b.hold_expires_at,
	b.quote_amount_minor, b.platform_fee_minor, b.currency, b.cancel_cutoff_hours,
	b.resolved_at, b.canceled_by_account_id::text, b.cancel_reason,
	b.version, b.created_at, b.updated_at
`

func scanBooking(row interface{ Scan(...any) error }) (Booking, error) {
	var (
		b                                   Booking
		docAcc, patient, pOwner, booker, cBy sql.NullString
		resolvedAt                          sql.NullTime
	)
	if err := row.Scan(
		&b.ID, &b.BookingCode, &b.DoctorID, &docAcc, &b.DoctorStatus, &b.DoctorName, &b.DoctorTimezone, &b.SlotDurationMinutes,
		&patient, &pOwner, &booker,
		&b.SlotStartAt, &b.SlotEndAt, &b.Reason, &b.Status, &b.HoldExpiresAt,
		&b.QuoteAmountMinor, &b.PlatformFeeMinor, &b.Currency, &b.CancelCutoffHours,
		&resolvedAt, &cBy, &b.CancelReason,
		&b.Version, &b.CreatedAt, &b.UpdatedAt,
	); err != nil {
		return b, err
	}
	if docAcc.Valid {
		v := docAcc.String
		b.DoctorAccountID = &v
	}
	if patient.Valid {
		v := patient.String
		b.PatientProfileID = &v
	}
	if pOwner.Valid {
		v := pOwner.String
		b.PatientOwnerID = &v
	}
	if booker.Valid {
		v := booker.String
		b.BookerAccountID = &v
	}
	if resolvedAt.Valid {
		v := resolvedAt.Time
		b.ResolvedAt = &v
	}
	if cBy.Valid {
		v := cBy.String
		b.CanceledByAccountID = &v
	}
	return b, nil
}

// scanBookingRows scans a booking JOIN doctors LEFT JOIN profiles query with trailing pay_status (DRY helper).
func scanBookingRows(rows *sql.Rows, nowUTC time.Time) ([]BookingView, error) {
	out := make([]BookingView, 0)
	for rows.Next() {
		var (
			b                                   Booking
			docAcc, patient, pOwner, booker, cBy sql.NullString
			resolvedAt                          sql.NullTime
			payStatus                           string
		)
		if err := rows.Scan(
			&b.ID, &b.BookingCode, &b.DoctorID, &docAcc, &b.DoctorStatus, &b.DoctorName, &b.DoctorTimezone, &b.SlotDurationMinutes,
			&patient, &pOwner, &booker,
			&b.SlotStartAt, &b.SlotEndAt, &b.Reason, &b.Status, &b.HoldExpiresAt,
			&b.QuoteAmountMinor, &b.PlatformFeeMinor, &b.Currency, &b.CancelCutoffHours,
			&resolvedAt, &cBy, &b.CancelReason,
			&b.Version, &b.CreatedAt, &b.UpdatedAt, &payStatus,
		); err != nil {
			return nil, err
		}
		if docAcc.Valid {
			v := docAcc.String
			b.DoctorAccountID = &v
		}
		if patient.Valid {
			v := patient.String
			b.PatientProfileID = &v
		}
		if pOwner.Valid {
			v := pOwner.String
			b.PatientOwnerID = &v
		}
		if booker.Valid {
			v := booker.String
			b.BookerAccountID = &v
		}
		if resolvedAt.Valid {
			v := resolvedAt.Time
			b.ResolvedAt = &v
		}
		out = append(out, toBookingView(b, payStatus, nowUTC))
	}
	return out, rows.Err()
}

func scanBookingTx(row interface{ Scan(...any) error }) (BookingTransaction, error) {
	var (
		t          BookingTransaction
		actor, ext sql.NullString
		verifiedAt sql.NullTime
	)
	if err := row.Scan(
		&t.ID, &t.BookingID, &actor, &t.Kind, &t.ReferenceCode, &ext,
		&t.AmountMinor, &t.Status, &t.Note, &verifiedAt, &t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		return t, err
	}
	if actor.Valid {
		v := actor.String
		t.ActorAccountID = &v
	}
	if ext.Valid {
		v := ext.String
		t.ExternalTxID = &v
	}
	if verifiedAt.Valid {
		v := verifiedAt.Time
		t.VerifiedAt = &v
	}
	return t, nil
}

const txCols = `id, booking_id, actor_account_id::text, kind, reference_code, external_tx_id, amount_minor, status, note, verified_at, created_at, updated_at`

func lockBookingTx(ctx context.Context, tx *sql.Tx, bookingID string) (*Booking, error) {
	b, err := scanBooking(tx.QueryRowContext(ctx, `
		SELECT `+bookingCols+`
		FROM consultation_bookings b
		JOIN doctors d ON d.id = b.doctor_id
		LEFT JOIN profiles p ON p.id = b.patient_profile_id
		WHERE b.id = $1::uuid
		FOR UPDATE OF b
	`, bookingID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock booking: %w", err)
	}
	return &b, nil
}

func lazyExpireSlotHoldTx(ctx context.Context, tx *sql.Tx, doctorID string, slotStart, nowUTC time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings
		SET status = $3, version = version + 1, updated_at = $4
		WHERE doctor_id = $1::uuid
			AND slot_start_at = $2
			AND status = $5
			AND hold_expires_at <= $4
	`, doctorID, slotStart, StatusHoldExpired, nowUTC, StatusHeld); err != nil {
		return fmt.Errorf("lazy expire slot hold: %w", err)
	}
	return nil
}

func chargeStatusForBookingTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, bookingID string) string {
	var st string
	err := q.QueryRowContext(ctx, `
		SELECT status FROM booking_transactions
		WHERE booking_id = $1::uuid AND kind = $2
		ORDER BY created_at DESC LIMIT 1
	`, bookingID, TxKindCharge).Scan(&st)
	if err != nil {
		return PaymentUnpaid
	}
	return st
}

func (r *pgRepository) CreateHoldTx(ctx context.Context, booking Booking, idempotencyKey, payloadHash string, nowUTC time.Time) (*BookingActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	bookerID := *booking.BookerAccountID
	if raw, hit, err := checkOpTx(ctx, tx, bookerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		var cached BookingActionResponse
		if err := json.Unmarshal(raw, &cached); err == nil && cached.Booking.BookingID != "" {
			return &cached, nil
		}
	}

	if err := lazyExpireSlotHoldTx(ctx, tx, booking.DoctorID, booking.SlotStartAt, nowUTC); err != nil {
		return nil, err
	}

	booking.Status = StatusHeld
	booking.Version = 1
	booking.CreatedAt = nowUTC
	booking.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO consultation_bookings (
			id, booking_code, doctor_id, patient_profile_id, booker_account_id,
			slot_start_at, slot_end_at, reason, status, hold_expires_at,
			quote_amount_minor, platform_fee_minor, currency, cancel_cutoff_hours,
			version, created_at, updated_at
		) VALUES ($1::uuid, $2, $3::uuid, $4::uuid, $5::uuid, $6, $7, $8, $9, $10, $11, $12, $13, $14, 1, $15, $15)
	`, booking.ID, booking.BookingCode, booking.DoctorID, nullStrPtr(booking.PatientProfileID), bookerID,
		booking.SlotStartAt, booking.SlotEndAt, booking.Reason, booking.Status, booking.HoldExpiresAt,
		booking.QuoteAmountMinor, booking.PlatformFeeMinor, booking.Currency, booking.CancelCutoffHours, nowUTC); err != nil {
		if isSlotConflict(err) {
			return nil, ErrSlotUnavailable
		}
		return nil, fmt.Errorf("insert booking hold: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &BookingActionResponse{
		OperationID: opID,
		Booking:     toBookingView(booking, PaymentUnpaid, nowUTC),
	}
	profileID := ""
	if booking.PatientProfileID != nil {
		profileID = *booking.PatientProfileID
	}
	if err := saveOpTx(ctx, tx, bookerID, profileID, opID, CommandCreateHold, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

// GetBookingAccess performs a single PK JOIN query to verify booking state and participant access (zero tx table scans).
func (r *pgRepository) GetBookingAccess(ctx context.Context, bookingID string) (*Booking, error) {
	b, err := scanBooking(r.db.QueryRowContext(ctx, `
		SELECT `+bookingCols+`
		FROM consultation_bookings b
		JOIN doctors d ON d.id = b.doctor_id
		LEFT JOIN profiles p ON p.id = b.patient_profile_id
		WHERE b.id = $1::uuid
	`, bookingID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get booking access: %w", err)
	}
	return &b, nil
}

func (r *pgRepository) GetBookingDetail(ctx context.Context, bookingID string) (*Booking, string, *BookingTransaction, error) {
	b, err := scanBooking(r.db.QueryRowContext(ctx, `
		SELECT `+bookingCols+`
		FROM consultation_bookings b
		JOIN doctors d ON d.id = b.doctor_id
		LEFT JOIN profiles p ON p.id = b.patient_profile_id
		WHERE b.id = $1::uuid
	`, bookingID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil, ErrNotFound
	}
	if err != nil {
		return nil, "", nil, fmt.Errorf("get booking detail: %w", err)
	}
	payStatus := chargeStatusForBookingTx(ctx, r.db, bookingID)
	var refundPtr *BookingTransaction
	rf, err := scanBookingTx(r.db.QueryRowContext(ctx, `
		SELECT `+txCols+` FROM booking_transactions
		WHERE booking_id = $1::uuid AND kind = $2
		ORDER BY created_at DESC LIMIT 1
	`, bookingID, TxKindRefund))
	if err == nil {
		refundPtr = &rf
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil, fmt.Errorf("get booking refund: %w", err)
	}
	return &b, payStatus, refundPtr, nil
}

func (r *pgRepository) ListBookingsByBooker(ctx context.Context, actorID string, limit int, nowUTC time.Time) ([]BookingView, error) {
	if limit <= 0 || limit > config.ConsultationListMaxLimit {
		limit = config.ConsultationListDefaultLimit
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT `+bookingCols+`,
			COALESCE((
				SELECT t.status FROM booking_transactions t
				WHERE t.booking_id = b.id AND t.kind = $3
				ORDER BY t.created_at DESC LIMIT 1
			), $4) AS pay_status
		FROM consultation_bookings b
		JOIN doctors d ON d.id = b.doctor_id
		LEFT JOIN profiles p ON p.id = b.patient_profile_id
		WHERE b.booker_account_id = $1::uuid OR p.owner_account_id = $1::uuid
		ORDER BY b.created_at DESC, b.id DESC
		LIMIT $2
	`, actorID, limit, TxKindCharge, PaymentUnpaid)
	if err != nil {
		return nil, fmt.Errorf("list bookings: %w", err)
	}
	defer rows.Close()
	return scanBookingRows(rows, nowUTC)
}

func (r *pgRepository) CreateOrGetPendingChargeTx(ctx context.Context, actorID, bookingID, refCode string, nowUTC time.Time) (*Booking, *BookingTransaction, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	b, err := lockBookingTx(ctx, tx, bookingID)
	if err != nil {
		return nil, nil, false, err
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, nil, false, ErrAccessDenied
	}
	if b.Status != StatusHeld {
		return nil, nil, false, fmt.Errorf("%w: booking is %s", ErrResourceState, b.Status)
	}
	if !nowUTC.Before(b.HoldExpiresAt) {
		if _, err := tx.ExecContext(ctx, `UPDATE consultation_bookings SET status = $2, version = version + 1, updated_at = $3 WHERE id = $1::uuid`, b.ID, StatusHoldExpired, nowUTC); err != nil {
			return nil, nil, false, err
		}
		if err := tx.Commit(); err != nil {
			return nil, nil, false, err
		}
		return nil, nil, false, ErrHoldExpired
	}

	existing, err := scanBookingTx(tx.QueryRowContext(ctx, `
		SELECT `+txCols+` FROM booking_transactions
		WHERE booking_id = $1::uuid AND kind = $2 AND status = $3
		ORDER BY created_at DESC LIMIT 1
	`, b.ID, TxKindCharge, TxStatusPending))
	if err == nil {
		return b, &existing, true, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, false, err
	}

	charge := BookingTransaction{
		ID:             id.NewUUID(),
		BookingID:      b.ID,
		ActorAccountID: &actorID,
		Kind:           TxKindCharge,
		ReferenceCode:  refCode,
		AmountMinor:    b.QuoteAmountMinor,
		Status:         TxStatusPending,
		CreatedAt:      nowUTC,
		UpdatedAt:      nowUTC,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO booking_transactions (id, booking_id, actor_account_id, kind, reference_code, amount_minor, status, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $8)
	`, charge.ID, charge.BookingID, actorID, charge.Kind, charge.ReferenceCode, charge.AmountMinor, charge.Status, nowUTC); err != nil {
		return nil, nil, false, fmt.Errorf("insert pending charge: %w", err)
	}
	return b, &charge, false, tx.Commit()
}

func (r *pgRepository) AttachChargeExternalID(ctx context.Context, txID, externalTxID string, nowUTC time.Time) error {
	_, err := r.db.ExecContext(ctx, `
		UPDATE booking_transactions SET external_tx_id = $2, updated_at = $3 WHERE id = $1::uuid
	`, txID, externalTxID, nowUTC)
	return err
}

func (r *pgRepository) GetLatestVerifiedChargeTx(ctx context.Context, bookingID string) (*BookingTransaction, error) {
	ch, err := scanBookingTx(r.db.QueryRowContext(ctx, `
		SELECT `+txCols+` FROM booking_transactions
		WHERE booking_id = $1::uuid AND kind = $2 AND status = $3
		ORDER BY created_at DESC LIMIT 1
	`, bookingID, TxKindCharge, TxStatusVerified))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get verified charge: %w", err)
	}
	return &ch, nil
}

func (r *pgRepository) AttachRefundResult(ctx context.Context, bookingID, refundRef, externalTxID, status string, nowUTC time.Time) (*RefundView, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rf, err := scanBookingTx(tx.QueryRowContext(ctx, `
		UPDATE booking_transactions
		SET external_tx_id = COALESCE(NULLIF($3, ''), external_tx_id),
			status = COALESCE(NULLIF($4, ''), status),
			verified_at = CASE WHEN $4 = $5 THEN COALESCE(verified_at, $6) ELSE verified_at END,
			updated_at = $6
		WHERE booking_id = $1::uuid AND kind = $2 AND reference_code = $7
		RETURNING `+txCols+`
	`, bookingID, TxKindRefund, externalTxID, status, TxStatusVerified, nowUTC, refundRef))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("attach refund result: %w", err)
	}
	var currency string
	if err := tx.QueryRowContext(ctx, `SELECT currency FROM consultation_bookings WHERE id = $1::uuid`, bookingID).Scan(&currency); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rv := toRefundView(rf, currency)
	return &rv, nil
}

func (r *pgRepository) ApplyRefundSucceededTx(ctx context.Context, refundRef, paymentIntentID, externalTxID string, nowUTC time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var rfID string
	if strings.TrimSpace(refundRef) != "" {
		err = tx.QueryRowContext(ctx, `
			SELECT id FROM booking_transactions
			WHERE kind = $1 AND reference_code = $2
			FOR UPDATE
		`, TxKindRefund, refundRef).Scan(&rfID)
	} else if strings.TrimSpace(paymentIntentID) != "" {
		err = tx.QueryRowContext(ctx, `
			SELECT rf.id
			FROM booking_transactions rf
			JOIN booking_transactions ch ON ch.booking_id = rf.booking_id AND ch.kind = $2
			WHERE rf.kind = $1 AND ch.external_tx_id = $3
			ORDER BY rf.created_at DESC LIMIT 1
			FOR UPDATE OF rf
		`, TxKindRefund, TxKindCharge, paymentIntentID).Scan(&rfID)
	} else {
		return ErrNotFound
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock refund tx: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE booking_transactions
		SET status = $2,
			external_tx_id = COALESCE(NULLIF($3, ''), external_tx_id),
			verified_at = COALESCE(verified_at, $4),
			updated_at = $4
		WHERE id = $1::uuid
	`, rfID, TxStatusVerified, externalTxID, nowUTC); err != nil {
		return fmt.Errorf("mark refund succeeded: %w", err)
	}
	return tx.Commit()
}

func (r *pgRepository) ApplyPaymentVerifiedTx(ctx context.Context, referenceCode, externalTxID string, amountMinor int64, forceLateAfterExpiry bool, nowUTC time.Time) (*PaymentResultResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	charge, err := scanBookingTx(tx.QueryRowContext(ctx, `
		SELECT `+txCols+` FROM booking_transactions
		WHERE reference_code = $1 AND kind = $2
		FOR UPDATE
	`, referenceCode, TxKindCharge))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock charge tx: %w", err)
	}
	b, err := lockBookingTx(ctx, tx, charge.BookingID)
	if err != nil {
		return nil, err
	}
	if amountMinor > 0 && amountMinor != charge.AmountMinor {
		return nil, fmt.Errorf("%w: paid amount does not match quote", ErrValidationFailed)
	}
	if charge.Status == TxStatusVerified {
		return &PaymentResultResponse{
			PaymentReference: charge.ReferenceCode,
			PaymentStatus:    charge.Status,
			Booking:          toBookingView(*b, charge.Status, nowUTC),
			NeedsRefund:      b.Status == StatusPaidUnconfirmed,
		}, tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE booking_transactions
		SET status = $2, external_tx_id = COALESCE(NULLIF($3, ''), external_tx_id), verified_at = $4, updated_at = $4
		WHERE id = $1::uuid
	`, charge.ID, TxStatusVerified, externalTxID, nowUTC); err != nil {
		return nil, fmt.Errorf("verify charge tx: %w", err)
	}
	charge.Status = TxStatusVerified

	// Paid ≠ Confirmed: late payment after hold expiry becomes PAID_UNCONFIRMED (never steals another user's slot).
	if !forceLateAfterExpiry && b.Status == StatusHeld && nowUTC.Before(b.HoldExpiresAt) {
		b.Status = StatusConfirmed
	} else if b.Status == StatusHeld || b.Status == StatusHoldExpired {
		b.Status = StatusPaidUnconfirmed
	}
	b.Version++
	b.UpdatedAt = nowUTC
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings SET status = $2, version = $3, updated_at = $4 WHERE id = $1::uuid
	`, b.ID, b.Status, b.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("update booking after payment: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &PaymentResultResponse{
		PaymentReference: charge.ReferenceCode,
		PaymentStatus:    TxStatusVerified,
		Booking:          toBookingView(*b, TxStatusVerified, nowUTC),
		NeedsRefund:      b.Status == StatusPaidUnconfirmed,
	}, nil
}

func (r *pgRepository) RescheduleBookingTx(ctx context.Context, actorID, bookingID string, newStart, newEnd time.Time, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*BookingActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		var cached BookingActionResponse
		if err := json.Unmarshal(raw, &cached); err == nil && cached.Booking.BookingID != "" {
			return &cached, nil
		}
	}

	b, err := lockBookingTx(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if b.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if !CanModifyWithinCutoff(*b, nowUTC) {
		return nil, fmt.Errorf("%w: booking cannot be rescheduled after cutoff window", ErrResourceState)
	}

	if err := lazyExpireSlotHoldTx(ctx, tx, b.DoctorID, newStart, nowUTC); err != nil {
		return nil, err
	}

	b.SlotStartAt = newStart
	b.SlotEndAt = newEnd
	b.Version++
	b.UpdatedAt = nowUTC

	// Atomic slot swap: if new slot is taken, PostgreSQL rolls back and the original booking stays intact (HM-FLOW-15).
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings
		SET slot_start_at = $2, slot_end_at = $3, version = $4, updated_at = $5
		WHERE id = $1::uuid
	`, b.ID, newStart, newEnd, b.Version, nowUTC); err != nil {
		if isSlotConflict(err) {
			return nil, ErrSlotUnavailable
		}
		return nil, fmt.Errorf("reschedule booking: %w", err)
	}

	// Keep active Flow 16 packet expiry aligned with rescheduled slot end.
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_packets
		SET expires_at = $2, updated_at = $3
		WHERE booking_id = $1::uuid AND status = $4
	`, b.ID, newEnd.Add(config.ConsultationPacketExpiryAfterSlot), nowUTC, PacketActive); err != nil {
		return nil, fmt.Errorf("sync packet expiry on reschedule: %w", err)
	}

	payStatus := chargeStatusForBookingTx(ctx, tx, b.ID)
	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &BookingActionResponse{
		OperationID: opID,
		Booking:     toBookingView(*b, payStatus, nowUTC),
	}
	if err := saveOpTx(ctx, tx, actorID, "", opID, CommandRescheduleBooking, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) CancelBookingTx(ctx context.Context, actorID, bookingID, reason string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*BookingActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		var cached BookingActionResponse
		if err := json.Unmarshal(raw, &cached); err == nil && cached.Booking.BookingID != "" {
			return &cached, nil
		}
	}

	b, err := lockBookingTx(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if b.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if b.Status != StatusConfirmed && b.Status != StatusHeld {
		return nil, fmt.Errorf("%w: booking is %s", ErrResourceState, b.Status)
	}

	eligibleRefund := CanModifyWithinCutoff(*b, nowUTC)
	payStatus := chargeStatusForBookingTx(ctx, tx, b.ID)

	b.Status = StatusCanceled
	b.ResolvedAt = &nowUTC
	b.CanceledByAccountID = &actorID
	b.CancelReason = reason
	b.Version++
	b.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings
		SET status = $2, resolved_at = $3, canceled_by_account_id = $4::uuid, cancel_reason = $5, version = $6, updated_at = $3
		WHERE id = $1::uuid
	`, b.ID, b.Status, nowUTC, actorID, reason, b.Version); err != nil {
		return nil, fmt.Errorf("cancel booking: %w", err)
	}

	// Revoke any active Flow 16 packet and close any open session atomically with booking cancellation.
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_packets
		SET status = $2, revoked_at = $3, updated_at = $3
		WHERE booking_id = $1::uuid AND status = $4
	`, b.ID, PacketRevoked, nowUTC, PacketActive); err != nil {
		return nil, fmt.Errorf("revoke packet on cancel: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_sessions
		SET status = $2, ended_at = COALESCE(ended_at, $3), ended_by_account_id = COALESCE(ended_by_account_id, $4::uuid), version = version + 1, updated_at = $3
		WHERE booking_id = $1::uuid AND status <> $2
	`, b.ID, SessionEnded, nowUTC, actorID); err != nil {
		return nil, fmt.Errorf("end session on cancel: %w", err)
	}

	var refundView *RefundView
	if eligibleRefund && payStatus == TxStatusVerified {
		rf := BookingTransaction{
			ID:             id.NewUUID(),
			BookingID:      b.ID,
			ActorAccountID: &actorID,
			Kind:           TxKindRefund,
			ReferenceCode:  config.ConsultationRefundRefPrefix + strings.ToUpper(strings.ReplaceAll(id.NewUUID(), "-", "")[:10]),
			AmountMinor:    b.QuoteAmountMinor,
			Status:         TxStatusPending,
			Note:           reason,
			CreatedAt:      nowUTC,
			UpdatedAt:      nowUTC,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO booking_transactions (id, booking_id, actor_account_id, kind, reference_code, amount_minor, status, note, created_at, updated_at)
			VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $9)
		`, rf.ID, rf.BookingID, actorID, rf.Kind, rf.ReferenceCode, rf.AmountMinor, rf.Status, rf.Note, nowUTC); err != nil {
			return nil, fmt.Errorf("insert refund request: %w", err)
		}
		rv := toRefundView(rf, b.Currency)
		refundView = &rv
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &BookingActionResponse{
		OperationID: opID,
		Booking:     toBookingView(*b, payStatus, nowUTC),
		Refund:      refundView,
	}
	if err := saveOpTx(ctx, tx, actorID, "", opID, CommandCancelBooking, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) RequestRefundForUnconfirmedTx(ctx context.Context, actorID, bookingID, reason string, nowUTC time.Time) (*BookingActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	b, err := lockBookingTx(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if b.Status != StatusPaidUnconfirmed {
		return nil, fmt.Errorf("%w: refund request here requires PAID_UNCONFIRMED booking", ErrResourceState)
	}
	payStatus := chargeStatusForBookingTx(ctx, tx, b.ID)
	if payStatus != TxStatusVerified {
		return nil, fmt.Errorf("%w: no verified charge found", ErrResourceState)
	}

	b.Status = StatusCanceled
	b.ResolvedAt = &nowUTC
	b.CanceledByAccountID = &actorID
	b.CancelReason = reason
	b.Version++
	b.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings
		SET status = $2, resolved_at = $3, canceled_by_account_id = $4::uuid, cancel_reason = $5, version = $6, updated_at = $3
		WHERE id = $1::uuid
	`, b.ID, b.Status, nowUTC, actorID, reason, b.Version); err != nil {
		return nil, err
	}

	rf := BookingTransaction{
		ID:             id.NewUUID(),
		BookingID:      b.ID,
		ActorAccountID: &actorID,
		Kind:           TxKindRefund,
		ReferenceCode:  config.ConsultationRefundRefPrefix + strings.ToUpper(strings.ReplaceAll(id.NewUUID(), "-", "")[:10]),
		AmountMinor:    b.QuoteAmountMinor,
		Status:         TxStatusPending,
		Note:           reason,
		CreatedAt:      nowUTC,
		UpdatedAt:      nowUTC,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO booking_transactions (id, booking_id, actor_account_id, kind, reference_code, amount_minor, status, note, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $9)
	`, rf.ID, rf.BookingID, actorID, rf.Kind, rf.ReferenceCode, rf.AmountMinor, rf.Status, rf.Note, nowUTC); err != nil {
		return nil, fmt.Errorf("insert unconfirmed refund: %w", err)
	}
	rv := toRefundView(rf, b.Currency)
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &BookingActionResponse{
		OperationID: id.NewUUID(),
		Booking:     toBookingView(*b, payStatus, nowUTC),
		Refund:      &rv,
	}, nil
}

func (r *pgRepository) PollOrAdvanceRefundTx(ctx context.Context, actorID, bookingID string, advanceSandbox bool, nowUTC time.Time) (*RefundView, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	b, err := lockBookingTx(ctx, tx, bookingID)
	if err != nil {
		return nil, err
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	rf, err := scanBookingTx(tx.QueryRowContext(ctx, `
		SELECT `+txCols+` FROM booking_transactions
		WHERE booking_id = $1::uuid AND kind = $2
		ORDER BY created_at DESC LIMIT 1
		FOR UPDATE
	`, bookingID, TxKindRefund))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if advanceSandbox && rf.Status != TxStatusVerified {
		if rf.Status == TxStatusPending {
			rf.Status = TxStatusProcessing
			rf.UpdatedAt = nowUTC
			if _, err := tx.ExecContext(ctx, `UPDATE booking_transactions SET status = $2, updated_at = $3 WHERE id = $1::uuid`, rf.ID, rf.Status, nowUTC); err != nil {
				return nil, err
			}
		} else if rf.Status == TxStatusProcessing {
			rf.Status = TxStatusVerified
			rf.VerifiedAt = &nowUTC
			rf.UpdatedAt = nowUTC
			if _, err := tx.ExecContext(ctx, `UPDATE booking_transactions SET status = $2, verified_at = $3, updated_at = $3 WHERE id = $1::uuid`, rf.ID, rf.Status, nowUTC); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rv := toRefundView(rf, b.Currency)
	return &rv, nil
}

// OnAccountLockedTx is registered as a privacy.AccountLockedTxHook (SOLID DIP).
// Expires open HELD bookings, cancels future CONFIRMED bookings (freeing doctor slots),
// and anonymizes booker_account_id / canceled_by_account_id on account tombstone deletion in Flow 10.
func OnAccountLockedTx(ctx context.Context, tx *sql.Tx, accountID string, nowUTC time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings
		SET status = $2, version = version + 1, updated_at = $3
		WHERE booker_account_id = $1::uuid AND status = $4
	`, accountID, StatusHoldExpired, nowUTC, StatusHeld); err != nil {
		return fmt.Errorf("expire held bookings on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings
		SET status = $2, resolved_at = $3, cancel_reason = $4, version = version + 1, updated_at = $3
		WHERE booker_account_id = $1::uuid AND status = $5 AND slot_start_at > $3
	`, accountID, StatusCanceled, nowUTC, CancelReasonAccountDeleted, StatusConfirmed); err != nil {
		return fmt.Errorf("cancel future confirmed bookings on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_bookings
		SET booker_account_id = CASE WHEN booker_account_id = $1::uuid THEN NULL ELSE booker_account_id END,
			canceled_by_account_id = CASE WHEN canceled_by_account_id = $1::uuid THEN NULL ELSE canceled_by_account_id END,
			updated_at = $2
		WHERE booker_account_id = $1::uuid OR canceled_by_account_id = $1::uuid
	`, accountID, nowUTC); err != nil {
		return fmt.Errorf("anonymize bookings on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_packets
		SET status = $2, revoked_at = COALESCE(revoked_at, $3), shared_by_account_id = NULL, updated_at = $3
		WHERE shared_by_account_id = $1::uuid AND status = $4
	`, accountID, PacketRevoked, nowUTC, PacketActive); err != nil {
		return fmt.Errorf("revoke packets on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_packets
		SET shared_by_account_id = NULL, updated_at = $2
		WHERE shared_by_account_id = $1::uuid
	`, accountID, nowUTC); err != nil {
		return fmt.Errorf("anonymize packets on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_sessions s
		SET status = $1, ended_at = COALESCE(s.ended_at, $2), updated_at = $2
		FROM consultation_bookings b
		WHERE s.booking_id = b.id AND b.status = $3 AND s.status <> $1
	`, SessionEnded, nowUTC, StatusCanceled); err != nil {
		return fmt.Errorf("end canceled booking sessions on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_sessions
		SET ended_by_account_id = CASE WHEN ended_by_account_id = $1::uuid THEN NULL ELSE ended_by_account_id END,
			service_confirmed_by_account_id = CASE WHEN service_confirmed_by_account_id = $1::uuid THEN NULL ELSE service_confirmed_by_account_id END,
			updated_at = $2
		WHERE ended_by_account_id = $1::uuid OR service_confirmed_by_account_id = $1::uuid
	`, accountID, nowUTC); err != nil {
		return fmt.Errorf("anonymize sessions on account lock: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE consultation_documents
		SET author_account_id = NULL, updated_at = $2
		WHERE author_account_id = $1::uuid
	`, accountID, nowUTC); err != nil {
		return fmt.Errorf("anonymize documents on account lock: %w", err)
	}
	return nil
}
