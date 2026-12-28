package family

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	pkgvalidator "healthmata/pkg/validator"
)

const maxInviteCodeAttempts = 3

// Service defines business operations for Flow 05 (invitations) and Flow 07 (reduce, revoke, leave grants).
type Service interface {
	GetOverview(ctx context.Context, actorID string) (*OverviewResponse, error)
	CreateInvitation(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateInvitationRequest) (*InvitationActionResponse, error)
	GetInvitationByCode(ctx context.Context, actorID, inviteCode string) (*InvitationItem, error)
	AcceptInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error)
	DeclineInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error)
	ActivateInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error)
	CancelInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error)
	GetGrantDetail(ctx context.Context, actorID, grantID string) (*GrantDetailResponse, error)
	ReduceGrant(ctx context.Context, actorID, grantID, idempotencyKey string, req ReduceGrantRequest) (*GrantActionResponse, error)
	RevokeGrant(ctx context.Context, actorID, grantID, idempotencyKey string, req VersionedActionRequest) (*GrantActionResponse, error)
	LeaveGrant(ctx context.Context, actorID, grantID, idempotencyKey string, req VersionedActionRequest) (*GrantActionResponse, error)
}

type serviceImpl struct {
	repo   Repository
	author authz.ProfileAuthorizer
	nowFn  func() time.Time
}

// NewService constructs a family Service backed by Repository and shared ProfileAuthorizer.
func NewService(repo Repository, author authz.ProfileAuthorizer) Service {
	return &serviceImpl{
		repo:   repo,
		author: author,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}
}

func mapAuthzError(err error) error {
	switch {
	case errors.Is(err, authz.ErrAuthRequired):
		return ErrAuthRequired
	case errors.Is(err, authz.ErrInvalidProfileID), errors.Is(err, authz.ErrProfileNotFound):
		return ErrNotFound
	case errors.Is(err, authz.ErrProfileForbidden):
		return ErrAccessDenied
	default:
		return err
	}
}

func validateID(raw, field string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if !id.IsValidUUID(trimmed) {
		return "", fmt.Errorf("%w: %s must be a valid UUID", ErrValidationFailed, field)
	}
	return trimmed, nil
}

func validateKey(key string) (string, error) {
	trimmed := strings.TrimSpace(key)
	if len(trimmed) > config.MaxIdempotencyKeyLength {
		return "", fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}
	return trimmed, nil
}

func validateVersionedInput(resourceID, idField, idempotencyKey string, expectedVersion int) (string, string, error) {
	validID, err := validateID(resourceID, idField)
	if err != nil {
		return "", "", err
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return "", "", err
	}
	if expectedVersion <= 0 {
		return "", "", fmt.Errorf("%w: expected_version must be a positive integer", ErrValidationFailed)
	}
	return validID, key, nil
}

func hashPayload(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func generateInviteCode() (string, error) {
	alphabet := config.FamilyInviteCodeAlphabet
	maxIdx := big.NewInt(int64(len(alphabet)))
	var sb strings.Builder
	sb.WriteString(config.FamilyInviteCodePrefix)
	for i := 0; i < config.FamilyInviteCodeLength; i++ {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", fmt.Errorf("generate invite code: %w", err)
		}
		sb.WriteByte(alphabet[n.Int64()])
	}
	return sb.String(), nil
}

func (s *serviceImpl) requireIdentity(ctx context.Context, actorID string) (*AccountIdentity, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	return s.repo.GetAccountIdentity(ctx, actorID)
}

func (s *serviceImpl) GetOverview(ctx context.Context, actorID string) (*OverviewResponse, error) {
	acc, err := s.requireIdentity(ctx, actorID)
	if err != nil {
		return nil, err
	}
	return s.repo.GetOverview(ctx, acc.ID, acc.Email, s.nowFn())
}

func (s *serviceImpl) CreateInvitation(ctx context.Context, actorID, profileID, idempotencyKey string, req CreateInvitationRequest) (*InvitationActionResponse, error) {
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	acc, err := s.requireIdentity(ctx, actorID)
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(req.RecipientName)
	if name == "" || utf8.RuneCountInString(name) > config.FamilyMaxRecipientNameRunes || pkgvalidator.HasControlChars(name) {
		return nil, fmt.Errorf("%w: recipient_name is required, must not exceed %d characters, and must not contain control characters", ErrValidationFailed, config.FamilyMaxRecipientNameRunes)
	}
	email, err := pkgvalidator.ValidateEmail(req.RecipientEmail)
	if err != nil {
		return nil, fmt.Errorf("%w: recipient_email must be a valid bare email address", ErrValidationFailed)
	}
	if acc.Email != "" && email == pkgvalidator.NormalizeEmail(acc.Email) {
		return nil, fmt.Errorf("%w: recipient_email cannot match your own account", ErrValidationFailed)
	}
	if err := req.Scopes.Validate(); err != nil {
		return nil, fmt.Errorf("%w: scopes invalid: %v", ErrValidationFailed, err)
	}

	payloadHash := hashPayload(struct {
		ProfileID string                  `json:"profile_id"`
		Req       CreateInvitationRequest `json:"req"`
	}{
		ProfileID: access.ProfileID,
		Req: CreateInvitationRequest{
			RecipientName:  name,
			RecipientEmail: email,
			Scopes:         req.Scopes,
		},
	})

	nowUTC := s.nowFn()
	var lastErr error
	for attempt := 0; attempt < maxInviteCodeAttempts; attempt++ {
		code, err := generateInviteCode()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInternalError, err)
		}
		inv := Invitation{
			ID:               id.NewUUID(),
			InviteCode:       code,
			ProfileID:        access.ProfileID,
			InviterAccountID: actorID,
			InviterName:      acc.FullName,
			RecipientName:    name,
			RecipientEmail:   email,
			Scopes:           req.Scopes,
			ExpiresAt:        nowUTC.Add(config.FamilyInviteTTL),
			CreatedAt:        nowUTC,
			UpdatedAt:        nowUTC,
		}
		resp, err := s.repo.CreateInvitationTx(ctx, inv, key, payloadHash)
		if errors.Is(err, errInviteCodeCollision) {
			lastErr = err
			continue
		}
		return resp, err
	}
	return nil, fmt.Errorf("%w: failed to allocate unique invite_code: %v", ErrInternalError, lastErr)
}

func (s *serviceImpl) GetInvitationByCode(ctx context.Context, actorID, inviteCode string) (*InvitationItem, error) {
	acc, err := s.requireIdentity(ctx, actorID)
	if err != nil {
		return nil, err
	}
	code := strings.ToUpper(strings.TrimSpace(inviteCode))
	if code == "" {
		return nil, fmt.Errorf("%w: invite_code is required", ErrValidationFailed)
	}
	inv, err := s.repo.GetInvitationByCode(ctx, code)
	if err != nil {
		return nil, err
	}

	var dir string
	switch {
	case inv.InviterAccountID == acc.ID:
		dir = DirectionOutgoing
	case acc.Email != "" && pkgvalidator.NormalizeEmail(acc.Email) == inv.RecipientEmail:
		dir = DirectionIncoming
	default:
		// Do not leak inviter/recipient metadata to unauthorized third parties (HM-FLOW-05).
		return nil, ErrAccessDenied
	}

	if inv.Status == InvitationStatusPending && !s.nowFn().Before(inv.ExpiresAt) {
		return nil, ErrInvitationExpired
	}
	item := toInvitationItem(*inv, dir)
	return &item, nil
}

func (s *serviceImpl) AcceptInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error) {
	acc, err := s.requireIdentity(ctx, actorID)
	if err != nil {
		return nil, err
	}
	invID, key, err := validateVersionedInput(invitationID, "invitationId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		Action string `json:"action"`
		InvID  string `json:"invitation_id"`
		Ver    int    `json:"expected_version"`
	}{CommandAcceptInvitation, invID, req.ExpectedVersion})

	return s.repo.AcceptInvitationTx(ctx, acc.ID, acc.Email, invID, req.ExpectedVersion, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) DeclineInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error) {
	acc, err := s.requireIdentity(ctx, actorID)
	if err != nil {
		return nil, err
	}
	invID, key, err := validateVersionedInput(invitationID, "invitationId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		Action string `json:"action"`
		InvID  string `json:"invitation_id"`
		Ver    int    `json:"expected_version"`
	}{CommandDeclineInvitation, invID, req.ExpectedVersion})

	return s.repo.DeclineInvitationTx(ctx, acc.ID, acc.Email, invID, req.ExpectedVersion, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) ActivateInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	invID, key, err := validateVersionedInput(invitationID, "invitationId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		Action string `json:"action"`
		InvID  string `json:"invitation_id"`
		Ver    int    `json:"expected_version"`
	}{CommandActivateInvitation, invID, req.ExpectedVersion})

	return s.repo.ActivateInvitationTx(ctx, actorID, invID, req.ExpectedVersion, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) CancelInvitation(ctx context.Context, actorID, invitationID, idempotencyKey string, req VersionedActionRequest) (*InvitationActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	invID, key, err := validateVersionedInput(invitationID, "invitationId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		Action string `json:"action"`
		InvID  string `json:"invitation_id"`
		Ver    int    `json:"expected_version"`
	}{CommandCancelInvitation, invID, req.ExpectedVersion})

	return s.repo.CancelInvitationTx(ctx, actorID, invID, req.ExpectedVersion, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) GetGrantDetail(ctx context.Context, actorID, grantID string) (*GrantDetailResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	gID, err := validateID(grantID, "grantId")
	if err != nil {
		return nil, err
	}
	g, revs, err := s.repo.GetGrantDetail(ctx, gID)
	if err != nil {
		return nil, err
	}
	var dir string
	switch actorID {
	case g.OwnerAccountID:
		dir = DirectionOutgoing
	case g.GranteeAccountID:
		dir = DirectionIncoming
	default:
		return nil, ErrAccessDenied
	}
	return &GrantDetailResponse{
		Grant:     toGrantItem(*g, dir),
		Revisions: revs,
	}, nil
}

func (s *serviceImpl) ReduceGrant(ctx context.Context, actorID, grantID, idempotencyKey string, req ReduceGrantRequest) (*GrantActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	gID, key, err := validateVersionedInput(grantID, "grantId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		Action  string            `json:"action"`
		GrantID string            `json:"grant_id"`
		Ver     int               `json:"expected_version"`
		Scopes  authz.GrantScopes `json:"scopes"`
	}{CommandReduceGrant, gID, req.ExpectedVersion, req.Scopes})

	return s.repo.ReduceGrantTx(ctx, actorID, gID, req.ExpectedVersion, req.Scopes, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) RevokeGrant(ctx context.Context, actorID, grantID, idempotencyKey string, req VersionedActionRequest) (*GrantActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	gID, key, err := validateVersionedInput(grantID, "grantId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		Action  string `json:"action"`
		GrantID string `json:"grant_id"`
		Ver     int    `json:"expected_version"`
	}{CommandRevokeGrant, gID, req.ExpectedVersion})

	return s.repo.RevokeGrantTx(ctx, actorID, gID, req.ExpectedVersion, key, payloadHash, s.nowFn())
}

func (s *serviceImpl) LeaveGrant(ctx context.Context, actorID, grantID, idempotencyKey string, req VersionedActionRequest) (*GrantActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	gID, key, err := validateVersionedInput(grantID, "grantId", idempotencyKey, req.ExpectedVersion)
	if err != nil {
		return nil, err
	}
	payloadHash := hashPayload(struct {
		Action  string `json:"action"`
		GrantID string `json:"grant_id"`
		Ver     int    `json:"expected_version"`
	}{CommandLeaveGrant, gID, req.ExpectedVersion})

	return s.repo.LeaveGrantTx(ctx, actorID, gID, req.ExpectedVersion, key, payloadHash, s.nowFn())
}
