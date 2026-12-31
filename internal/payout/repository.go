package payout

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"healthmata/internal/config"
	"healthmata/pkg/id"
)

// Repository defines PostgreSQL persistence for Flow 18 and Flow 09.
type Repository interface {
	EnsurePayable(ctx context.Context, bookingID string) (*Payable, error)
	ListPayables(ctx context.Context, payoutStatus, proposalStatus string, limit int) ([]Payable, error)
	GetPayableDetail(ctx context.Context, payableID string) (*PayableDetailResponse, error)
	MatchLedger(ctx context.Context, payableID, actorID string) (*Payable, error)
	AddAdjustment(ctx context.Context, payableID, actorID string, amountMinor int64, reason, evidenceRef string) (*PayableDetailResponse, error)
	SetHold(ctx context.Context, payableID, actorID string, isOnHold bool, reason string) (*Payable, error)
	PlaceHoldByBookingID(ctx context.Context, bookingID, reason, actorID string) error
	VerifyPayeeAccount(ctx context.Context, doctorID, actorID string, req VerifyPayeeRequest) (*DoctorPayoutAccount, error)
	ProposePayout(ctx context.Context, payableID, actorID string) (*Payable, error)
	ReviewProposal(ctx context.Context, payableID, reviewerID, decision, reason string) (*Payable, error)
	ExecutePayout(ctx context.Context, payableID, executorID string) (*Payable, error)
	ListDoctorStatements(ctx context.Context, doctorAccountID string, limit int) (string, []Payable, error)
	GetOperationReceipt(ctx context.Context, actorID, operationID string) (*OperationReceipt, error)
}

type sqlRepository struct {
	db *sql.DB
}

// NewRepository constructs a PostgreSQL payout repository.
func NewRepository(db *sql.DB) Repository {
	return &sqlRepository{db: db}
}

const payableSelectSQL = `
	SELECT
		cp.id, cp.payable_code, cp.booking_id, cb.booking_code,
		cb.doctor_id, d.full_name, cb.status,
		cb.quote_amount_minor, cb.platform_fee_minor,
		COALESCE((SELECT SUM(la.amount_minor) FROM ledger_adjustments la WHERE la.payable_id = cp.id), 0) AS adj_minor,
		cb.currency,
		EXISTS(SELECT 1 FROM booking_transactions bt WHERE bt.booking_id = cb.id AND bt.kind = 'CHARGE' AND bt.status = 'VERIFIED') AS charge_verified,
		cs.service_confirmed_at,
		cp.ledger_matched_at, cp.matched_by_account_id::text,
		cp.is_on_hold, cp.hold_reason,
		cp.proposal_status, cp.proposal_version,
		cp.prepared_by_account_id::text, cp.reviewed_by_account_id::text, cp.reviewed_at, cp.review_reason,
		cp.payout_status, cp.payout_reference, cp.payout_snapshot,
		cp.executed_by_account_id::text, cp.paid_at,
		cp.version, cp.created_at, cp.updated_at
	FROM consultation_payables cp
	JOIN consultation_bookings cb ON cb.id = cp.booking_id
	JOIN doctors d ON d.id = cb.doctor_id
	LEFT JOIN consultation_sessions cs ON cs.booking_id = cb.id
`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPayable(s rowScanner) (*Payable, error) {
	var p Payable
	var adj int64
	var rawSnapshot []byte
	err := s.Scan(
		&p.ID, &p.PayableCode, &p.BookingID, &p.BookingCode,
		&p.DoctorID, &p.DoctorName, &p.BookingStatus,
		&p.GrossMinor, &p.PlatformFeeMinor, &adj, &p.Currency,
		&p.ChargeVerified, &p.ServiceConfirmedAt,
		&p.LedgerMatchedAt, &p.MatchedByAccountID,
		&p.IsOnHold, &p.HoldReason,
		&p.ProposalStatus, &p.ProposalVersion,
		&p.PreparedByAccountID, &p.ReviewedByAccountID, &p.ReviewedAt, &p.ReviewReason,
		&p.PayoutStatus, &p.PayoutReference, &rawSnapshot,
		&p.ExecutedByAccountID, &p.PaidAt,
		&p.Version, &p.CreatedAt, &p.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	p.AdjustmentMinor = adj
	p.NetPayableMinor = p.GrossMinor - p.PlatformFeeMinor + adj
	if len(rawSnapshot) > 0 {
		var snap PayoutSnapshot
		if jsonErr := json.Unmarshal(rawSnapshot, &snap); jsonErr == nil {
			p.PayoutSnapshot = &snap
		}
	}
	return &p, nil
}

func shortCode(prefix string) string {
	return prefix + strings.ToUpper(strings.ReplaceAll(id.NewUUID(), "-", "")[:8])
}

func (r *sqlRepository) getPayableByIDTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, payableID string) (*Payable, error) {
	row := q.QueryRowContext(ctx, payableSelectSQL+` WHERE cp.id = $1::uuid`, payableID)
	p, err := scanPayable(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(NOT_FOUND, "payable not found", http.StatusNotFound)
	}
	return p, err
}

func (r *sqlRepository) getPayeeAccountTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, doctorID string) (*DoctorPayoutAccount, error) {
	var a DoctorPayoutAccount
	err := q.QueryRowContext(ctx, `
		SELECT doctor_id, account_holder_name, bank_name, account_last4, evidence_ref,
		       verified_by_account_id::text, verified_at, version, updated_at
		FROM doctor_payout_accounts
		WHERE doctor_id = $1::uuid
	`, doctorID).Scan(
		&a.DoctorID, &a.AccountHolderName, &a.BankName, &a.AccountLast4, &a.EvidenceRef,
		&a.VerifiedByAccountID, &a.VerifiedAt, &a.Version, &a.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (r *sqlRepository) listAdjustmentsTx(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, payableID string) ([]LedgerAdjustment, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, adjustment_code, payable_id, evidence_ref, amount_minor, reason, created_by_account_id::text, created_at
		FROM ledger_adjustments
		WHERE payable_id = $1::uuid
		ORDER BY created_at ASC
	`, payableID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]LedgerAdjustment, 0)
	for rows.Next() {
		var a LedgerAdjustment
		if err := rows.Scan(&a.ID, &a.AdjustmentCode, &a.PayableID, &a.EvidenceRef, &a.AmountMinor, &a.Reason, &a.CreatedByAccountID, &a.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, a)
	}
	return items, rows.Err()
}

func (r *sqlRepository) EnsurePayable(ctx context.Context, bookingID string) (*Payable, error) {
	var exists bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM consultation_bookings WHERE id = $1::uuid)`, bookingID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, NewError(NOT_FOUND, "consultation booking not found", http.StatusNotFound)
	}

	code := shortCode(config.PayoutPayableCodePrefix)
	var id string
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO consultation_payables (payable_code, booking_id)
		VALUES ($1, $2::uuid)
		ON CONFLICT (booking_id) DO UPDATE SET updated_at = consultation_payables.updated_at
		RETURNING id
	`, code, bookingID).Scan(&id)
	if err != nil {
		return nil, err
	}
	return r.getPayableByIDTx(ctx, r.db, id)
}

func (r *sqlRepository) ListPayables(ctx context.Context, payoutStatus, proposalStatus string, limit int) ([]Payable, error) {
	var args []any
	var conds []string
	if payoutStatus != "" {
		args = append(args, payoutStatus)
		conds = append(conds, fmt.Sprintf("cp.payout_status = $%d", len(args)))
	}
	if proposalStatus != "" {
		args = append(args, proposalStatus)
		conds = append(conds, fmt.Sprintf("cp.proposal_status = $%d", len(args)))
	}
	q := payableSelectSQL
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit)
	q += fmt.Sprintf(" ORDER BY cp.updated_at DESC LIMIT $%d", len(args))

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Payable, 0)
	for rows.Next() {
		p, err := scanPayable(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *p)
	}
	return items, rows.Err()
}

func (r *sqlRepository) GetPayableDetail(ctx context.Context, payableID string) (*PayableDetailResponse, error) {
	p, err := r.getPayableByIDTx(ctx, r.db, payableID)
	if err != nil {
		return nil, err
	}
	payee, err := r.getPayeeAccountTx(ctx, r.db, p.DoctorID)
	if err != nil {
		return nil, err
	}
	adjs, err := r.listAdjustmentsTx(ctx, r.db, payableID)
	if err != nil {
		return nil, err
	}
	return &PayableDetailResponse{
		Payable:      p,
		PayeeAccount: payee,
		Adjustments:  adjs,
	}, nil
}

func (r *sqlRepository) MatchLedger(ctx context.Context, payableID, actorID string) (*Payable, error) {
	p, err := r.getPayableByIDTx(ctx, r.db, payableID)
	if err != nil {
		return nil, err
	}
	if !p.ChargeVerified {
		return nil, NewError(INVALID_STATE, "cannot match ledger before booking charge is verified", http.StatusConflict)
	}
	if p.LedgerMatchedAt != nil {
		return p, nil
	}
	_, err = r.db.ExecContext(ctx, `
		UPDATE consultation_payables
		SET ledger_matched_at = CURRENT_TIMESTAMP,
		    matched_by_account_id = $2::uuid,
		    version = version + 1,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1::uuid
	`, payableID, actorID)
	if err != nil {
		return nil, err
	}
	return r.getPayableByIDTx(ctx, r.db, payableID)
}

func (r *sqlRepository) AddAdjustment(ctx context.Context, payableID, actorID string, amountMinor int64, reason, evidenceRef string) (*PayableDetailResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var payoutStatus string
	err = tx.QueryRowContext(ctx, `SELECT payout_status FROM consultation_payables WHERE id = $1::uuid FOR UPDATE`, payableID).Scan(&payoutStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(NOT_FOUND, "payable not found", http.StatusNotFound)
	}
	if err != nil {
		return nil, err
	}
	if payoutStatus == PayoutPaid {
		return nil, NewError(INVALID_STATE, "cannot adjust a payable that has already been paid", http.StatusConflict)
	}

	adjCode := shortCode(config.PayoutAdjustmentCodePrefix)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO ledger_adjustments (adjustment_code, payable_id, evidence_ref, amount_minor, reason, created_by_account_id)
		VALUES ($1, $2::uuid, $3, $4, $5, $6::uuid)
	`, adjCode, payableID, evidenceRef, amountMinor, reason, actorID)
	if err != nil {
		return nil, err
	}

	// Any adjustment invalidates a pending or approved proposal on an unpaid payable.
	_, err = tx.ExecContext(ctx, `
		UPDATE consultation_payables
		SET proposal_status = CASE WHEN proposal_status IN ('PENDING', 'APPROVED') THEN 'NONE' ELSE proposal_status END,
		    payout_snapshot = NULL,
		    reviewed_by_account_id = CASE WHEN proposal_status IN ('PENDING', 'APPROVED') THEN NULL ELSE reviewed_by_account_id END,
		    reviewed_at = CASE WHEN proposal_status IN ('PENDING', 'APPROVED') THEN NULL ELSE reviewed_at END,
		    review_reason = CASE WHEN proposal_status IN ('PENDING', 'APPROVED') THEN '' ELSE review_reason END,
		    version = version + 1,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1::uuid
	`, payableID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetPayableDetail(ctx, payableID)
}

func (r *sqlRepository) SetHold(ctx context.Context, payableID, actorID string, isOnHold bool, reason string) (*Payable, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var payoutStatus string
	err = tx.QueryRowContext(ctx, `SELECT payout_status FROM consultation_payables WHERE id = $1::uuid FOR UPDATE`, payableID).Scan(&payoutStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(NOT_FOUND, "payable not found", http.StatusNotFound)
	}
	if err != nil {
		return nil, err
	}
	if payoutStatus == PayoutPaid {
		return nil, NewError(INVALID_STATE, "cannot change hold status on a paid payable", http.StatusConflict)
	}

	if isOnHold {
		_, err = tx.ExecContext(ctx, `
			UPDATE consultation_payables
			SET is_on_hold = TRUE,
			    hold_reason = $2,
			    proposal_status = CASE WHEN proposal_status IN ('PENDING', 'APPROVED') THEN 'NONE' ELSE proposal_status END,
			    payout_snapshot = NULL,
			    version = version + 1,
			    updated_at = CURRENT_TIMESTAMP
			WHERE id = $1::uuid
		`, payableID, reason)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE consultation_payables
			SET is_on_hold = FALSE,
			    hold_reason = '',
			    version = version + 1,
			    updated_at = CURRENT_TIMESTAMP
			WHERE id = $1::uuid
		`, payableID)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.getPayableByIDTx(ctx, r.db, payableID)
}

func (r *sqlRepository) PlaceHoldByBookingID(ctx context.Context, bookingID, reason, actorID string) error {
	p, err := r.EnsurePayable(ctx, bookingID)
	if err != nil {
		return err
	}
	if p.PayoutStatus == PayoutPaid {
		return nil
	}
	_, err = r.SetHold(ctx, p.ID, actorID, true, reason)
	return err
}

func (r *sqlRepository) VerifyPayeeAccount(ctx context.Context, doctorID, actorID string, req VerifyPayeeRequest) (*DoctorPayoutAccount, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM doctors WHERE id = $1::uuid)`, doctorID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, NewError(NOT_FOUND, "doctor not found", http.StatusNotFound)
	}

	var a DoctorPayoutAccount
	err = tx.QueryRowContext(ctx, `
		INSERT INTO doctor_payout_accounts (
			doctor_id, account_holder_name, bank_name, account_last4, evidence_ref,
			verified_by_account_id, verified_at, version, updated_at
		) VALUES ($1::uuid, $2, $3, $4, $5, $6::uuid, CURRENT_TIMESTAMP, 1, CURRENT_TIMESTAMP)
		ON CONFLICT (doctor_id) DO UPDATE SET
			account_holder_name    = EXCLUDED.account_holder_name,
			bank_name              = EXCLUDED.bank_name,
			account_last4          = EXCLUDED.account_last4,
			evidence_ref           = EXCLUDED.evidence_ref,
			verified_by_account_id = EXCLUDED.verified_by_account_id,
			verified_at            = CURRENT_TIMESTAMP,
			version                = doctor_payout_accounts.version + 1,
			updated_at             = CURRENT_TIMESTAMP
		RETURNING doctor_id, account_holder_name, bank_name, account_last4, evidence_ref,
		          verified_by_account_id::text, verified_at, version, updated_at
	`, doctorID, req.AccountHolderName, req.BankName, req.AccountLast4, req.EvidenceRef, actorID).Scan(
		&a.DoctorID, &a.AccountHolderName, &a.BankName, &a.AccountLast4, &a.EvidenceRef,
		&a.VerifiedByAccountID, &a.VerifiedAt, &a.Version, &a.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	// Updating/re-verifying the payee account invalidates pending/approved proposals on unpaid payables.
	_, err = tx.ExecContext(ctx, `
		UPDATE consultation_payables cp
		SET proposal_status = 'NONE',
		    payout_snapshot = NULL,
		    reviewed_by_account_id = NULL,
		    reviewed_at = NULL,
		    review_reason = '',
		    version = cp.version + 1,
		    updated_at = CURRENT_TIMESTAMP
		FROM consultation_bookings cb
		WHERE cb.id = cp.booking_id
		  AND cb.doctor_id = $1::uuid
		  AND cp.payout_status <> 'PAID'
		  AND cp.proposal_status IN ('PENDING', 'APPROVED')
	`, doctorID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &a, nil
}

func (r *sqlRepository) ProposePayout(ctx context.Context, payableID, actorID string) (*Payable, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var lockedID string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM consultation_payables WHERE id = $1::uuid FOR UPDATE`, payableID).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, NewError(NOT_FOUND, "payable not found", http.StatusNotFound)
		}
		return nil, err
	}

	p, err := r.getPayableByIDTx(ctx, tx, lockedID)
	if err != nil {
		return nil, err
	}
	if p.PayoutStatus == PayoutPaid {
		return nil, NewError(INVALID_STATE, "payable has already been paid", http.StatusConflict)
	}
	if p.IsOnHold {
		return nil, NewError(PAYABLE_ON_HOLD, "cannot propose payout while payable is on hold", http.StatusConflict)
	}
	if p.LedgerMatchedAt == nil {
		return nil, NewError(INVALID_STATE, "ledger must be matched before proposing payout", http.StatusConflict)
	}
	if p.ServiceConfirmedAt == nil {
		return nil, NewError(INVALID_STATE, "consultation service must be confirmed before proposing payout", http.StatusConflict)
	}
	if p.NetPayableMinor <= 0 {
		return nil, NewError(INVALID_STATE, "net payable amount must be positive", http.StatusConflict)
	}
	payee, err := r.getPayeeAccountTx(ctx, tx, p.DoctorID)
	if err != nil {
		return nil, err
	}
	if payee == nil || payee.VerifiedAt == nil {
		return nil, NewError(PAYEE_NOT_VERIFIED, "doctor payout account must be verified before proposing payout", http.StatusConflict)
	}

	nextPropVer := p.ProposalVersion + 1
	snap := PayoutSnapshot{
		DoctorID:          payee.DoctorID,
		AccountHolderName: payee.AccountHolderName,
		BankName:          payee.BankName,
		AccountLast4:      payee.AccountLast4,
		PayeeVersion:      payee.Version,
		GrossMinor:        p.GrossMinor,
		PlatformFeeMinor:  p.PlatformFeeMinor,
		AdjustmentMinor:   p.AdjustmentMinor,
		NetPayableMinor:   p.NetPayableMinor,
		Currency:          p.Currency,
		ProposalVersion:   nextPropVer,
	}
	snapBytes, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE consultation_payables
		SET proposal_status = 'PENDING',
		    proposal_version = $2,
		    prepared_by_account_id = $3::uuid,
		    reviewed_by_account_id = NULL,
		    reviewed_at = NULL,
		    review_reason = '',
		    payout_snapshot = $4::jsonb,
		    version = version + 1,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1::uuid
	`, payableID, nextPropVer, actorID, snapBytes)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.getPayableByIDTx(ctx, r.db, payableID)
}

func (r *sqlRepository) ReviewProposal(ctx context.Context, payableID, reviewerID, decision, reason string) (*Payable, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var proposalStatus, payoutStatus string
	var preparedBy sql.NullString
	var isOnHold bool
	err = tx.QueryRowContext(ctx, `
		SELECT proposal_status, payout_status, prepared_by_account_id::text, is_on_hold
		FROM consultation_payables
		WHERE id = $1::uuid
		FOR UPDATE
	`, payableID).Scan(&proposalStatus, &payoutStatus, &preparedBy, &isOnHold)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(NOT_FOUND, "payable not found", http.StatusNotFound)
	}
	if err != nil {
		return nil, err
	}
	if payoutStatus == PayoutPaid {
		return nil, NewError(INVALID_STATE, "payable has already been paid", http.StatusConflict)
	}
	if isOnHold && decision == DecisionApproved {
		return nil, NewError(PAYABLE_ON_HOLD, "cannot approve payout while payable is on hold", http.StatusConflict)
	}
	if proposalStatus != ProposalPending {
		return nil, NewError(INVALID_STATE, "only PENDING proposals can be reviewed", http.StatusConflict)
	}
	if preparedBy.Valid && preparedBy.String == reviewerID {
		return nil, NewError(SEPARATION_OF_DUTIES_VIOLATION, "reviewer must be different from the finance preparer", http.StatusForbidden)
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE consultation_payables
		SET proposal_status = $2,
		    reviewed_by_account_id = $3::uuid,
		    reviewed_at = CURRENT_TIMESTAMP,
		    review_reason = $4,
		    version = version + 1,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1::uuid
	`, payableID, decision, reviewerID, reason)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.getPayableByIDTx(ctx, r.db, payableID)
}

func (r *sqlRepository) ExecutePayout(ctx context.Context, payableID, executorID string) (*Payable, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var proposalStatus, payoutStatus string
	var isOnHold bool
	var payoutRef sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT proposal_status, payout_status, is_on_hold, payout_reference
		FROM consultation_payables
		WHERE id = $1::uuid
		FOR UPDATE
	`, payableID).Scan(&proposalStatus, &payoutStatus, &isOnHold, &payoutRef)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(NOT_FOUND, "payable not found", http.StatusNotFound)
	}
	if err != nil {
		return nil, err
	}
	// Idempotent: already paid returns current row without creating duplicate payout.
	if payoutStatus == PayoutPaid {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return r.getPayableByIDTx(ctx, r.db, payableID)
	}
	if isOnHold {
		return nil, NewError(PAYABLE_ON_HOLD, "cannot execute payout while payable is on hold", http.StatusConflict)
	}
	if proposalStatus != ProposalApproved {
		return nil, NewError(INVALID_STATE, "only APPROVED proposals can be executed", http.StatusConflict)
	}

	ref := payoutRef.String
	if ref == "" {
		ref = shortCode(config.PayoutReferencePrefix)
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE consultation_payables
		SET payout_status = 'PAID',
		    payout_reference = $2,
		    executed_by_account_id = $3::uuid,
		    paid_at = CURRENT_TIMESTAMP,
		    version = version + 1,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1::uuid
	`, payableID, ref, executorID)
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.getPayableByIDTx(ctx, r.db, payableID)
}

func (r *sqlRepository) ListDoctorStatements(ctx context.Context, doctorAccountID string, limit int) (string, []Payable, error) {
	var doctorID string
	err := r.db.QueryRowContext(ctx, `SELECT id FROM doctors WHERE account_id = $1::uuid`, doctorAccountID).Scan(&doctorID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, NewError(FORBIDDEN, "account is not linked to a doctor profile", http.StatusForbidden)
	}
	if err != nil {
		return "", nil, err
	}

	rows, err := r.db.QueryContext(ctx, payableSelectSQL+` WHERE cb.doctor_id = $1::uuid ORDER BY cp.updated_at DESC LIMIT $2`, doctorID, limit)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()

	items := make([]Payable, 0)
	for rows.Next() {
		p, err := scanPayable(rows)
		if err != nil {
			return "", nil, err
		}
		items = append(items, *p)
	}
	return doctorID, items, rows.Err()
}

func (r *sqlRepository) GetOperationReceipt(ctx context.Context, actorID, operationID string) (*OperationReceipt, error) {
	var rec OperationReceipt
	err := r.db.QueryRowContext(ctx, `
		SELECT id, resource_scope, command_type, status, response_payload, created_at
		FROM operations
		WHERE actor_account_id = $1::uuid AND id = $2
	`, actorID, operationID).Scan(
		&rec.ID, &rec.ResourceScope, &rec.CommandType, &rec.Status, &rec.ResponsePayload, &rec.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, NewError(NOT_FOUND, "operation receipt not found", http.StatusNotFound)
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}
