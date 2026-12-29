package family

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
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
)

const (
	pgUniqueViolation          = "23505"
	constraintUniqueInviteCode = "uq_family_invitations_code"
)

// Repository defines persistence operations for Flow 05 and Flow 07.
// Mutation methods return the canonical action response so idempotency replays
// faithfully echo the original receipt even if the underlying row changed later.
type Repository interface {
	GetAccountIdentity(ctx context.Context, accountID string) (*AccountIdentity, error)
	GetOverview(ctx context.Context, actorID, actorEmail string, nowUTC time.Time) (*OverviewResponse, error)
	CreateInvitationTx(ctx context.Context, inv Invitation, idempotencyKey, payloadHash string) (*InvitationActionResponse, error)
	GetInvitationByCode(ctx context.Context, inviteCode string) (*Invitation, error)
	AcceptInvitationTx(ctx context.Context, actorID, actorEmail, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error)
	DeclineInvitationTx(ctx context.Context, actorID, actorEmail, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error)
	ActivateInvitationTx(ctx context.Context, ownerID, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error)
	CancelInvitationTx(ctx context.Context, ownerID, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error)
	GetGrantDetail(ctx context.Context, grantID string) (*AccessGrant, []GrantRevision, error)
	ReduceGrantTx(ctx context.Context, ownerID, grantID string, expectedVersion int, nextScopes authz.GrantScopes, idempotencyKey, payloadHash string, nowUTC time.Time) (*GrantActionResponse, error)
	RevokeGrantTx(ctx context.Context, ownerID, grantID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*GrantActionResponse, error)
	LeaveGrantTx(ctx context.Context, granteeID, grantID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*GrantActionResponse, error)
}

// GrantEndedTxHook runs inside the same SQL transaction as RevokeGrantTx/LeaveGrantTx
// so dependent modules (e.g. Flow 11 care tasks) react atomically without coupling family to their schema.
type GrantEndedTxHook func(ctx context.Context, tx *sql.Tx, profileID, granteeAccountID, actorAccountID string, nowUTC time.Time) error

type pgRepository struct {
	db              *sql.DB
	grantEndedHooks []GrantEndedTxHook
}

// NewRepository constructs a PostgreSQL-backed family Repository.
func NewRepository(db *sql.DB, hooks ...GrantEndedTxHook) Repository {
	return &pgRepository{db: db, grantEndedHooks: hooks}
}

func isInviteCodeCollision(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation && pgErr.ConstraintName == constraintUniqueInviteCode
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
		return nil, false, fmt.Errorf("lookup family operation: %w", err)
	}
	if existingHash != payloadHash {
		return nil, true, ErrOperationKeyReused
	}
	return raw, true, nil
}

func decodeCachedInviteResp(raw []byte) (*InvitationActionResponse, bool) {
	var cached InvitationActionResponse
	if err := json.Unmarshal(raw, &cached); err != nil || cached.Invitation.InvitationID == "" {
		return nil, false
	}
	return &cached, true
}

func decodeCachedGrantResp(raw []byte) (*GrantActionResponse, bool) {
	var cached GrantActionResponse
	if err := json.Unmarshal(raw, &cached); err != nil || cached.Grant.GrantID == "" {
		return nil, false
	}
	return &cached, true
}

func saveOpTx(ctx context.Context, tx *sql.Tx, actorID, profileID, opID, cmdType, payloadHash string, resp any) error {
	if strings.TrimSpace(opID) == "" {
		return nil
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal family operation: %w", err)
	}
	var profileArg any
	if strings.TrimSpace(profileID) != "" {
		profileArg = profileID
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operations (id, actor_account_id, profile_id, resource_scope, command_type, payload_hash, status, response_payload)
		VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8)
		ON CONFLICT (actor_account_id, id) DO NOTHING
	`, opID, actorID, profileArg, OperationScopeFamily, cmdType, payloadHash, OpStatusSucceeded, b); err != nil {
		return fmt.Errorf("save family operation: %w", err)
	}
	return nil
}

func insertGrantRevisionTx(ctx context.Context, tx *sql.Tx, grantID string, version int, action, actorID string, prev *authz.GrantScopes, next authz.GrantScopes, nowUTC time.Time) error {
	var prevRaw any
	if prev != nil {
		b, _ := json.Marshal(prev)
		prevRaw = b
	}
	nextRaw, _ := json.Marshal(next)
	_, err := tx.ExecContext(ctx, `
		INSERT INTO access_grant_revisions (id, grant_id, version, action, actor_account_id, previous_scopes, new_scopes, created_at)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5::uuid, $6, $7, $8)
	`, id.NewUUID(), grantID, version, action, actorID, prevRaw, nextRaw, nowUTC)
	if err != nil {
		return fmt.Errorf("insert access_grant_revision: %w", err)
	}
	return nil
}

func (r *pgRepository) GetAccountIdentity(ctx context.Context, accountID string) (*AccountIdentity, error) {
	var acc AccountIdentity
	err := r.db.QueryRowContext(ctx, `
		SELECT id, COALESCE(LOWER(email), ''), COALESCE(full_name, '')
		FROM users
		WHERE id = $1::uuid
	`, accountID).Scan(&acc.ID, &acc.Email, &acc.FullName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrAuthRequired
	}
	if err != nil {
		return nil, fmt.Errorf("get account identity: %w", err)
	}
	return &acc, nil
}

func (r *pgRepository) GetOverview(ctx context.Context, actorID, actorEmail string, nowUTC time.Time) (*OverviewResponse, error) {
	out := &OverviewResponse{
		SharedByMe:          make([]GrantItem, 0),
		SharedWithMe:        make([]GrantItem, 0),
		SentInvitations:     make([]InvitationItem, 0),
		ReceivedInvitations: make([]InvitationItem, 0),
	}

	const grantQ = `
		SELECT
			g.id, g.profile_id, p.display_name, g.owner_account_id, COALESCE(uo.full_name, ''),
			g.grantee_account_id, COALESCE(ug.full_name, ''), COALESCE(ug.email, ''),
			g.can_view_schedule, g.can_view_medicine, g.can_view_health, g.can_write, g.can_edit,
			g.status, g.version, g.activated_at, g.revoked_at, g.updated_at
		FROM access_grants g
		JOIN profiles p ON p.id = g.profile_id
		LEFT JOIN users uo ON uo.id = g.owner_account_id
		LEFT JOIN users ug ON ug.id = g.grantee_account_id
		WHERE g.status = $2 AND (g.owner_account_id = $1::uuid OR g.grantee_account_id = $1::uuid)
		ORDER BY g.activated_at DESC
	`
	gRows, err := r.db.QueryContext(ctx, grantQ, actorID, GrantStatusActive)
	if err != nil {
		return nil, fmt.Errorf("list overview grants: %w", err)
	}
	defer gRows.Close()
	for gRows.Next() {
		var g AccessGrant
		if err := gRows.Scan(
			&g.ID, &g.ProfileID, &g.ProfileName, &g.OwnerAccountID, &g.OwnerName,
			&g.GranteeAccountID, &g.GranteeName, &g.GranteeEmail,
			&g.Scopes.Schedule, &g.Scopes.Medicine, &g.Scopes.Health, &g.Scopes.Write, &g.Scopes.Edit,
			&g.Status, &g.Version, &g.ActivatedAt, &g.RevokedAt, &g.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan overview grant: %w", err)
		}
		if g.OwnerAccountID == actorID {
			out.SharedByMe = append(out.SharedByMe, toGrantItem(g, DirectionOutgoing))
		} else {
			out.SharedWithMe = append(out.SharedWithMe, toGrantItem(g, DirectionIncoming))
		}
	}
	if err := gRows.Err(); err != nil {
		return nil, err
	}

	const invQ = `
		SELECT
			i.id, i.invite_code, i.profile_id, p.display_name, COALESCE(i.inviter_account_id::text, ''),
			COALESCE(ui.full_name, ''), i.recipient_name, i.recipient_email,
			COALESCE(uc.full_name, ''), COALESCE(uc.email, ''),
			i.can_view_schedule, i.can_view_medicine, i.can_view_health, i.can_write, i.can_edit,
			i.status, i.version, i.expires_at, i.accepted_at, i.resolved_at, i.created_at, i.updated_at
		FROM family_invitations i
		JOIN profiles p ON p.id = i.profile_id
		LEFT JOIN users ui ON ui.id = i.inviter_account_id
		LEFT JOIN users uc ON uc.id = i.claimed_by_account_id
		WHERE i.status IN ($3, $4)
			AND i.expires_at > $5
			AND (i.inviter_account_id = $1::uuid OR ($2 <> '' AND i.recipient_email = $2))
		ORDER BY i.created_at DESC
	`
	iRows, err := r.db.QueryContext(ctx, invQ, actorID, strings.ToLower(strings.TrimSpace(actorEmail)), InvitationStatusPending, InvitationStatusAccepted, nowUTC)
	if err != nil {
		return nil, fmt.Errorf("list overview invitations: %w", err)
	}
	defer iRows.Close()
	for iRows.Next() {
		var inv Invitation
		if err := iRows.Scan(
			&inv.ID, &inv.InviteCode, &inv.ProfileID, &inv.ProfileName, &inv.InviterAccountID,
			&inv.InviterName, &inv.RecipientName, &inv.RecipientEmail,
			&inv.ClaimedByName, &inv.ClaimedByEmail,
			&inv.Scopes.Schedule, &inv.Scopes.Medicine, &inv.Scopes.Health, &inv.Scopes.Write, &inv.Scopes.Edit,
			&inv.Status, &inv.Version, &inv.ExpiresAt, &inv.AcceptedAt, &inv.ResolvedAt, &inv.CreatedAt, &inv.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan overview invitation: %w", err)
		}
		if inv.InviterAccountID == actorID {
			out.SentInvitations = append(out.SentInvitations, toInvitationItem(inv, DirectionOutgoing))
		} else {
			out.ReceivedInvitations = append(out.ReceivedInvitations, toInvitationItem(inv, DirectionIncoming))
		}
	}
	return out, iRows.Err()
}

func (r *pgRepository) CreateInvitationTx(ctx context.Context, inv Invitation, idempotencyKey, payloadHash string) (*InvitationActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin create invite tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Lock profile row to serialize pending-limit checks and idempotency replays.
	var lockedProfile string
	if err := tx.QueryRowContext(ctx, `SELECT id FROM profiles WHERE id = $1::uuid FOR UPDATE`, inv.ProfileID).Scan(&lockedProfile); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock profile: %w", err)
	}

	if raw, hit, err := checkOpTx(ctx, tx, inv.InviterAccountID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}

	// Supersede any existing open invite for the same (profile, recipient_email) without affecting active grants.
	if _, err := tx.ExecContext(ctx, `
		UPDATE family_invitations
		SET status = $4, resolved_at = $3, version = version + 1, updated_at = $3
		WHERE profile_id = $1::uuid AND recipient_email = $2 AND status IN ($5, $6)
	`, inv.ProfileID, inv.RecipientEmail, inv.CreatedAt, InvitationStatusCanceled, InvitationStatusPending, InvitationStatusAccepted); err != nil {
		return nil, fmt.Errorf("supersede pending invite: %w", err)
	}

	var openCount int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM family_invitations
		WHERE profile_id = $1::uuid AND status IN ($2, $3) AND expires_at > $4
	`, inv.ProfileID, InvitationStatusPending, InvitationStatusAccepted, inv.CreatedAt).Scan(&openCount); err != nil {
		return nil, fmt.Errorf("count open invites: %w", err)
	}
	if openCount >= config.FamilyMaxPendingInvitesPerProfile {
		return nil, fmt.Errorf("%w: maximum open invitations (%d) reached for profile", ErrValidationFailed, config.FamilyMaxPendingInvitesPerProfile)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO family_invitations (
			id, invite_code, profile_id, inviter_account_id, recipient_name, recipient_email,
			can_view_schedule, can_view_medicine, can_view_health, can_write, can_edit,
			status, version, expires_at, created_at, updated_at
		) VALUES (
			$1::uuid, $2, $3::uuid, $4::uuid, $5, $6,
			$7, $8, $9, $10, $11,
			$12, 1, $13, $14, $14
		)
	`,
		inv.ID, inv.InviteCode, inv.ProfileID, inv.InviterAccountID, inv.RecipientName, inv.RecipientEmail,
		inv.Scopes.Schedule, inv.Scopes.Medicine, inv.Scopes.Health, inv.Scopes.Write, inv.Scopes.Edit,
		InvitationStatusPending, inv.ExpiresAt, inv.CreatedAt,
	); err != nil {
		if isInviteCodeCollision(err) {
			return nil, errInviteCodeCollision
		}
		return nil, fmt.Errorf("insert family_invitation: %w", err)
	}

	inv.Status = InvitationStatusPending
	inv.Version = 1
	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{
		OperationID: opID,
		Invitation:  toInvitationItem(inv, DirectionOutgoing),
	}
	if err := saveOpTx(ctx, tx, inv.InviterAccountID, inv.ProfileID, opID, CommandCreateInvitation, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) GetInvitationByCode(ctx context.Context, inviteCode string) (*Invitation, error) {
	const q = `
		SELECT
			i.id, i.invite_code, i.profile_id, p.display_name, COALESCE(i.inviter_account_id::text, ''),
			COALESCE(ui.full_name, ''), i.recipient_name, i.recipient_email,
			COALESCE(uc.full_name, ''), COALESCE(uc.email, ''),
			i.can_view_schedule, i.can_view_medicine, i.can_view_health, i.can_write, i.can_edit,
			i.status, i.version, i.expires_at, i.accepted_at, i.resolved_at, i.created_at, i.updated_at
		FROM family_invitations i
		JOIN profiles p ON p.id = i.profile_id
		LEFT JOIN users ui ON ui.id = i.inviter_account_id
		LEFT JOIN users uc ON uc.id = i.claimed_by_account_id
		WHERE i.invite_code = $1
	`
	var inv Invitation
	err := r.db.QueryRowContext(ctx, q, strings.ToUpper(strings.TrimSpace(inviteCode))).Scan(
		&inv.ID, &inv.InviteCode, &inv.ProfileID, &inv.ProfileName, &inv.InviterAccountID,
		&inv.InviterName, &inv.RecipientName, &inv.RecipientEmail,
		&inv.ClaimedByName, &inv.ClaimedByEmail,
		&inv.Scopes.Schedule, &inv.Scopes.Medicine, &inv.Scopes.Health, &inv.Scopes.Write, &inv.Scopes.Edit,
		&inv.Status, &inv.Version, &inv.ExpiresAt, &inv.AcceptedAt, &inv.ResolvedAt, &inv.CreatedAt, &inv.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get invitation by code: %w", err)
	}
	return &inv, nil
}

func lockInvitationTx(ctx context.Context, tx *sql.Tx, invitationID string) (*Invitation, error) {
	var inv Invitation
	var claimed sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT
			i.id, i.invite_code, i.profile_id, p.display_name, COALESCE(i.inviter_account_id::text, ''),
			i.recipient_name, i.recipient_email, i.claimed_by_account_id::text,
			COALESCE(uc.full_name, ''), COALESCE(uc.email, ''),
			i.can_view_schedule, i.can_view_medicine, i.can_view_health, i.can_write, i.can_edit,
			i.status, i.version, i.expires_at, i.accepted_at, i.resolved_at, i.created_at, i.updated_at
		FROM family_invitations i
		JOIN profiles p ON p.id = i.profile_id
		LEFT JOIN users uc ON uc.id = i.claimed_by_account_id
		WHERE i.id = $1::uuid
		FOR UPDATE OF i
	`, invitationID).Scan(
		&inv.ID, &inv.InviteCode, &inv.ProfileID, &inv.ProfileName, &inv.InviterAccountID,
		&inv.RecipientName, &inv.RecipientEmail, &claimed,
		&inv.ClaimedByName, &inv.ClaimedByEmail,
		&inv.Scopes.Schedule, &inv.Scopes.Medicine, &inv.Scopes.Health, &inv.Scopes.Write, &inv.Scopes.Edit,
		&inv.Status, &inv.Version, &inv.ExpiresAt, &inv.AcceptedAt, &inv.ResolvedAt, &inv.CreatedAt, &inv.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock invitation: %w", err)
	}
	if claimed.Valid {
		v := claimed.String
		inv.ClaimedByAccountID = &v
	}
	return &inv, nil
}

func (r *pgRepository) AcceptInvitationTx(ctx context.Context, actorID, actorEmail, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	inv, err := lockInvitationTx(ctx, tx, invitationID)
	if err != nil {
		return nil, err
	}
	normalizedActorEmail := strings.ToLower(strings.TrimSpace(actorEmail))
	if inv.RecipientEmail != normalizedActorEmail {
		return nil, ErrAccessDenied
	}

	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}

	if inv.Status != InvitationStatusPending {
		return nil, fmt.Errorf("%w: invitation is %s", ErrResourceStateConflict, inv.Status)
	}
	if !nowUTC.Before(inv.ExpiresAt) {
		_, _ = tx.ExecContext(ctx, `UPDATE family_invitations SET status = $3, resolved_at = $2, updated_at = $2 WHERE id = $1::uuid`, inv.ID, nowUTC, InvitationStatusExpired)
		_ = tx.Commit()
		return nil, ErrInvitationExpired
	}
	if inv.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	var claimantName string
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(full_name, '') FROM users WHERE id = $1::uuid`, actorID).Scan(&claimantName)

	inv.Status = InvitationStatusAccepted
	inv.Version++
	inv.AcceptedAt = &nowUTC
	inv.UpdatedAt = nowUTC
	claimed := actorID
	inv.ClaimedByAccountID = &claimed
	inv.ClaimedByName = claimantName
	inv.ClaimedByEmail = normalizedActorEmail

	if _, err := tx.ExecContext(ctx, `
		UPDATE family_invitations
		SET status = $5, claimed_by_account_id = $2::uuid, accepted_at = $3, version = $4, updated_at = $3
		WHERE id = $1::uuid
	`, inv.ID, actorID, nowUTC, inv.Version, InvitationStatusAccepted); err != nil {
		return nil, fmt.Errorf("accept invitation: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{
		OperationID: opID,
		Invitation:  toInvitationItem(*inv, DirectionIncoming),
	}
	if err := saveOpTx(ctx, tx, actorID, inv.ProfileID, opID, CommandAcceptInvitation, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) DeclineInvitationTx(ctx context.Context, actorID, actorEmail, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	inv, err := lockInvitationTx(ctx, tx, invitationID)
	if err != nil {
		return nil, err
	}
	if inv.RecipientEmail != strings.ToLower(strings.TrimSpace(actorEmail)) {
		return nil, ErrAccessDenied
	}

	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}

	if inv.Status != InvitationStatusPending && inv.Status != InvitationStatusAccepted {
		return nil, fmt.Errorf("%w: invitation is %s", ErrResourceStateConflict, inv.Status)
	}
	if inv.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	inv.Status = InvitationStatusDeclined
	inv.Version++
	inv.ResolvedAt = &nowUTC
	inv.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE family_invitations
		SET status = $4, resolved_at = $2, version = $3, updated_at = $2
		WHERE id = $1::uuid
	`, inv.ID, nowUTC, inv.Version, InvitationStatusDeclined); err != nil {
		return nil, fmt.Errorf("decline invitation: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{
		OperationID: opID,
		Invitation:  toInvitationItem(*inv, DirectionIncoming),
	}
	if err := saveOpTx(ctx, tx, actorID, inv.ProfileID, opID, CommandDeclineInvitation, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) ActivateInvitationTx(ctx context.Context, ownerID, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	inv, err := lockInvitationTx(ctx, tx, invitationID)
	if err != nil {
		return nil, err
	}

	var profileOwner string
	if err := tx.QueryRowContext(ctx, `SELECT owner_account_id FROM profiles WHERE id = $1::uuid FOR UPDATE`, inv.ProfileID).Scan(&profileOwner); err != nil {
		return nil, fmt.Errorf("lock profile for activate: %w", err)
	}
	if profileOwner != ownerID {
		return nil, ErrAccessDenied
	}

	if raw, hit, err := checkOpTx(ctx, tx, ownerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}

	if inv.Status != InvitationStatusAccepted || inv.ClaimedByAccountID == nil {
		return nil, fmt.Errorf("%w: invitation must be ACCEPTED before activation", ErrResourceStateConflict)
	}
	if !nowUTC.Before(inv.ExpiresAt) {
		_, _ = tx.ExecContext(ctx, `UPDATE family_invitations SET status = $3, resolved_at = $2, updated_at = $2 WHERE id = $1::uuid`, inv.ID, nowUTC, InvitationStatusExpired)
		_ = tx.Commit()
		return nil, ErrInvitationExpired
	}
	if inv.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	granteeID := *inv.ClaimedByAccountID
	if granteeID == ownerID {
		return nil, ErrValidationFailed
	}

	// Update existing active grant in place (no duplicate active grant for same A -> B) or insert a new one.
	var (
		grant     AccessGrant
		prevScope *authz.GrantScopes
		action    string
	)
	var existingID string
	var existingVer int
	var exSc authz.GrantScopes
	err = tx.QueryRowContext(ctx, `
		SELECT id, version, can_view_schedule, can_view_medicine, can_view_health, can_write, can_edit
		FROM access_grants
		WHERE profile_id = $1::uuid AND grantee_account_id = $2::uuid AND status = $3
		FOR UPDATE
	`, inv.ProfileID, granteeID, GrantStatusActive).Scan(&existingID, &existingVer, &exSc.Schedule, &exSc.Medicine, &exSc.Health, &exSc.Write, &exSc.Edit)
	if err == nil {
		prevCopy := exSc
		prevScope = &prevCopy
		action = GrantActionUpdated
		grant = AccessGrant{
			ID:                 existingID,
			ProfileID:          inv.ProfileID,
			ProfileName:        inv.ProfileName,
			OwnerAccountID:     ownerID,
			GranteeAccountID:   granteeID,
			GranteeName:        inv.ClaimedByName,
			GranteeEmail:       inv.ClaimedByEmail,
			SourceInvitationID: &inv.ID,
			Scopes:             inv.Scopes,
			Status:             GrantStatusActive,
			Version:            existingVer + 1,
			ActivatedAt:        nowUTC,
			UpdatedAt:          nowUTC,
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE access_grants
			SET source_invitation_id = $2::uuid,
				can_view_schedule = $3, can_view_medicine = $4, can_view_health = $5,
				can_write = $6, can_edit = $7,
				version = $8, updated_at = $9
			WHERE id = $1::uuid
		`, grant.ID, inv.ID, grant.Scopes.Schedule, grant.Scopes.Medicine, grant.Scopes.Health, grant.Scopes.Write, grant.Scopes.Edit, grant.Version, nowUTC); err != nil {
			return nil, fmt.Errorf("update active grant: %w", err)
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		action = GrantActionActivated
		grant = AccessGrant{
			ID:                 id.NewUUID(),
			ProfileID:          inv.ProfileID,
			ProfileName:        inv.ProfileName,
			OwnerAccountID:     ownerID,
			GranteeAccountID:   granteeID,
			GranteeName:        inv.ClaimedByName,
			GranteeEmail:       inv.ClaimedByEmail,
			SourceInvitationID: &inv.ID,
			Scopes:             inv.Scopes,
			Status:             GrantStatusActive,
			Version:            1,
			ActivatedAt:        nowUTC,
			UpdatedAt:          nowUTC,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO access_grants (
				id, profile_id, owner_account_id, grantee_account_id, source_invitation_id,
				can_view_schedule, can_view_medicine, can_view_health, can_write, can_edit,
				status, version, activated_at, updated_at
			) VALUES (
				$1::uuid, $2::uuid, $3::uuid, $4::uuid, $5::uuid,
				$6, $7, $8, $9, $10,
				$11, 1, $12, $12
			)
		`, grant.ID, grant.ProfileID, grant.OwnerAccountID, grant.GranteeAccountID, inv.ID,
			grant.Scopes.Schedule, grant.Scopes.Medicine, grant.Scopes.Health, grant.Scopes.Write, grant.Scopes.Edit, GrantStatusActive, nowUTC); err != nil {
			return nil, fmt.Errorf("insert access_grant: %w", err)
		}
	} else {
		return nil, fmt.Errorf("check active grant: %w", err)
	}

	if err := insertGrantRevisionTx(ctx, tx, grant.ID, grant.Version, action, ownerID, prevScope, grant.Scopes, nowUTC); err != nil {
		return nil, err
	}

	inv.Status = InvitationStatusActivated
	inv.Version++
	inv.ResolvedAt = &nowUTC
	inv.UpdatedAt = nowUTC
	if _, err := tx.ExecContext(ctx, `
		UPDATE family_invitations
		SET status = $4, resolved_at = $2, version = $3, updated_at = $2
		WHERE id = $1::uuid
	`, inv.ID, nowUTC, inv.Version, InvitationStatusActivated); err != nil {
		return nil, fmt.Errorf("mark invitation activated: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	gi := toGrantItem(grant, DirectionOutgoing)
	resp := &InvitationActionResponse{
		OperationID: opID,
		Invitation:  toInvitationItem(*inv, DirectionOutgoing),
		Grant:       &gi,
	}
	if err := saveOpTx(ctx, tx, ownerID, inv.ProfileID, opID, CommandActivateInvitation, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) CancelInvitationTx(ctx context.Context, ownerID, invitationID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*InvitationActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	inv, err := lockInvitationTx(ctx, tx, invitationID)
	if err != nil {
		return nil, err
	}

	var profileOwner string
	if err := tx.QueryRowContext(ctx, `SELECT owner_account_id FROM profiles WHERE id = $1::uuid`, inv.ProfileID).Scan(&profileOwner); err != nil {
		return nil, err
	}
	if profileOwner != ownerID {
		return nil, ErrAccessDenied
	}

	if raw, hit, err := checkOpTx(ctx, tx, ownerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}

	if inv.Status != InvitationStatusPending && inv.Status != InvitationStatusAccepted {
		return nil, fmt.Errorf("%w: invitation is %s and cannot be canceled", ErrResourceStateConflict, inv.Status)
	}
	if inv.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	inv.Status = InvitationStatusCanceled
	inv.Version++
	inv.ResolvedAt = &nowUTC
	inv.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE family_invitations
		SET status = $4, resolved_at = $2, version = $3, updated_at = $2
		WHERE id = $1::uuid
	`, inv.ID, nowUTC, inv.Version, InvitationStatusCanceled); err != nil {
		return nil, fmt.Errorf("cancel invitation: %w", err)
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{
		OperationID: opID,
		Invitation:  toInvitationItem(*inv, DirectionOutgoing),
	}
	if err := saveOpTx(ctx, tx, ownerID, inv.ProfileID, opID, CommandCancelInvitation, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func lockGrantTx(ctx context.Context, tx *sql.Tx, grantID string) (*AccessGrant, error) {
	var g AccessGrant
	var revokedBy sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT
			g.id, g.profile_id, p.display_name, g.owner_account_id, g.grantee_account_id,
			g.can_view_schedule, g.can_view_medicine, g.can_view_health, g.can_write, g.can_edit,
			g.status, g.version, g.activated_at, g.revoked_at, g.revoked_by_account_id::text, g.updated_at
		FROM access_grants g
		JOIN profiles p ON p.id = g.profile_id
		WHERE g.id = $1::uuid
		FOR UPDATE OF g
	`, grantID).Scan(
		&g.ID, &g.ProfileID, &g.ProfileName, &g.OwnerAccountID, &g.GranteeAccountID,
		&g.Scopes.Schedule, &g.Scopes.Medicine, &g.Scopes.Health, &g.Scopes.Write, &g.Scopes.Edit,
		&g.Status, &g.Version, &g.ActivatedAt, &g.RevokedAt, &revokedBy, &g.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock grant: %w", err)
	}
	if revokedBy.Valid {
		v := revokedBy.String
		g.RevokedByAccountID = &v
	}
	return &g, nil
}

func (r *pgRepository) GetGrantDetail(ctx context.Context, grantID string) (*AccessGrant, []GrantRevision, error) {
	var g AccessGrant
	err := r.db.QueryRowContext(ctx, `
		SELECT
			g.id, g.profile_id, p.display_name, g.owner_account_id, COALESCE(uo.full_name, ''),
			g.grantee_account_id, COALESCE(ug.full_name, ''), COALESCE(ug.email, ''),
			g.can_view_schedule, g.can_view_medicine, g.can_view_health, g.can_write, g.can_edit,
			g.status, g.version, g.activated_at, g.revoked_at, g.updated_at
		FROM access_grants g
		JOIN profiles p ON p.id = g.profile_id
		LEFT JOIN users uo ON uo.id = g.owner_account_id
		LEFT JOIN users ug ON ug.id = g.grantee_account_id
		WHERE g.id = $1::uuid
	`, grantID).Scan(
		&g.ID, &g.ProfileID, &g.ProfileName, &g.OwnerAccountID, &g.OwnerName,
		&g.GranteeAccountID, &g.GranteeName, &g.GranteeEmail,
		&g.Scopes.Schedule, &g.Scopes.Medicine, &g.Scopes.Health, &g.Scopes.Write, &g.Scopes.Edit,
		&g.Status, &g.Version, &g.ActivatedAt, &g.RevokedAt, &g.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("get grant detail: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT id, grant_id, version, action, COALESCE(actor_account_id::text, ''), COALESCE(previous_scopes::text, ''), new_scopes::text, created_at
		FROM access_grant_revisions
		WHERE grant_id = $1::uuid
		ORDER BY version DESC
	`, grantID)
	if err != nil {
		return nil, nil, fmt.Errorf("list grant revisions: %w", err)
	}
	defer rows.Close()

	revs := make([]GrantRevision, 0)
	for rows.Next() {
		var rev GrantRevision
		var prevRaw, nextRaw string
		if err := rows.Scan(&rev.ID, &rev.GrantID, &rev.Version, &rev.Action, &rev.ActorAccountID, &prevRaw, &nextRaw, &rev.CreatedAt); err != nil {
			return nil, nil, fmt.Errorf("scan grant revision: %w", err)
		}
		if prevRaw != "" {
			var ps authz.GrantScopes
			if json.Unmarshal([]byte(prevRaw), &ps) == nil {
				rev.PreviousScopes = &ps
			}
		}
		_ = json.Unmarshal([]byte(nextRaw), &rev.NewScopes)
		revs = append(revs, rev)
	}
	return &g, revs, rows.Err()
}

func (r *pgRepository) ReduceGrantTx(ctx context.Context, ownerID, grantID string, expectedVersion int, nextScopes authz.GrantScopes, idempotencyKey, payloadHash string, nowUTC time.Time) (*GrantActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	g, err := lockGrantTx(ctx, tx, grantID)
	if err != nil {
		return nil, err
	}
	if g.OwnerAccountID != ownerID {
		return nil, ErrAccessDenied
	}

	if raw, hit, err := checkOpTx(ctx, tx, ownerID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedGrantResp(raw); ok {
			return cached, nil
		}
	}

	if g.Status != GrantStatusActive {
		return nil, fmt.Errorf("%w: grant is %s", ErrResourceStateConflict, g.Status)
	}
	if g.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if !nextScopes.IsSubsetOf(g.Scopes) {
		return nil, fmt.Errorf("%w: reducing scopes cannot enable new permissions; send a new invitation to grant more access", ErrValidationFailed)
	}
	if err := nextScopes.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidationFailed, err)
	}

	prev := g.Scopes
	g.Scopes = nextScopes
	g.Version++
	g.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE access_grants
		SET can_view_schedule = $2, can_view_medicine = $3, can_view_health = $4, can_write = $5, can_edit = $6,
			version = $7, updated_at = $8
		WHERE id = $1::uuid
	`, g.ID, nextScopes.Schedule, nextScopes.Medicine, nextScopes.Health, nextScopes.Write, nextScopes.Edit, g.Version, nowUTC); err != nil {
		return nil, fmt.Errorf("reduce grant: %w", err)
	}
	if err := insertGrantRevisionTx(ctx, tx, g.ID, g.Version, GrantActionReduced, ownerID, &prev, nextScopes, nowUTC); err != nil {
		return nil, err
	}

	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &GrantActionResponse{
		OperationID: opID,
		Grant:       toGrantItem(*g, DirectionOutgoing),
	}
	if err := saveOpTx(ctx, tx, ownerID, g.ProfileID, opID, CommandReduceGrant, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) endGrantTx(ctx context.Context, actorID, grantID, targetStatus, action, cmdType string, requireOwner bool, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*GrantActionResponse, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	g, err := lockGrantTx(ctx, tx, grantID)
	if err != nil {
		return nil, err
	}
	if requireOwner && g.OwnerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if !requireOwner && g.GranteeAccountID != actorID {
		return nil, ErrAccessDenied
	}

	if raw, hit, err := checkOpTx(ctx, tx, actorID, idempotencyKey, payloadHash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedGrantResp(raw); ok {
			return cached, nil
		}
	}

	if g.Status != GrantStatusActive {
		return nil, fmt.Errorf("%w: grant is already %s", ErrResourceStateConflict, g.Status)
	}
	if g.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	prev := g.Scopes
	g.Scopes = authz.GrantScopes{}
	g.Status = targetStatus
	g.Version++
	g.RevokedAt = &nowUTC
	g.RevokedByAccountID = &actorID
	g.UpdatedAt = nowUTC

	if _, err := tx.ExecContext(ctx, `
		UPDATE access_grants
		SET status = $2, revoked_at = $3, revoked_by_account_id = $4::uuid, version = $5, updated_at = $3
		WHERE id = $1::uuid
	`, g.ID, targetStatus, nowUTC, actorID, g.Version); err != nil {
		return nil, fmt.Errorf("end grant (%s): %w", targetStatus, err)
	}
	if err := insertGrantRevisionTx(ctx, tx, g.ID, g.Version, action, actorID, &prev, g.Scopes, nowUTC); err != nil {
		return nil, err
	}
	for _, hook := range r.grantEndedHooks {
		if hook == nil {
			continue
		}
		if err := hook(ctx, tx, g.ProfileID, g.GranteeAccountID, actorID, nowUTC); err != nil {
			return nil, fmt.Errorf("grant ended hook: %w", err)
		}
	}

	dir := DirectionOutgoing
	if !requireOwner {
		dir = DirectionIncoming
	}
	opID := strings.TrimSpace(idempotencyKey)
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &GrantActionResponse{
		OperationID: opID,
		Grant:       toGrantItem(*g, dir),
	}
	if err := saveOpTx(ctx, tx, actorID, g.ProfileID, opID, cmdType, payloadHash, resp); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return resp, nil
}

func (r *pgRepository) RevokeGrantTx(ctx context.Context, ownerID, grantID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*GrantActionResponse, error) {
	return r.endGrantTx(ctx, ownerID, grantID, GrantStatusRevoked, GrantActionRevoked, CommandRevokeGrant, true, expectedVersion, idempotencyKey, payloadHash, nowUTC)
}

func (r *pgRepository) LeaveGrantTx(ctx context.Context, granteeID, grantID string, expectedVersion int, idempotencyKey, payloadHash string, nowUTC time.Time) (*GrantActionResponse, error) {
	return r.endGrantTx(ctx, granteeID, grantID, GrantStatusLeft, GrantActionLeft, CommandLeaveGrant, false, expectedVersion, idempotencyKey, payloadHash, nowUTC)
}
