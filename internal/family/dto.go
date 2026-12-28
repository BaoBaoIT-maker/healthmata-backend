package family

import (
	"strings"
	"time"

	"healthmata/pkg/authz"
)

// CreateInvitationRequest represents POST /profiles/:profileId/family/invitations (s07 -> s07-share).
type CreateInvitationRequest struct {
	RecipientName  string            `json:"recipient_name"`
	RecipientEmail string            `json:"recipient_email"`
	Scopes         authz.GrantScopes `json:"scopes"`
}

// VersionedActionRequest carries expected_version for optimistic concurrency checks on invite/grant mutations.
type VersionedActionRequest struct {
	ExpectedVersion int `json:"expected_version"`
}

// ReduceGrantRequest represents PATCH /family/grants/:grantId/reduce (s17-reduce + HM-POP-06).
type ReduceGrantRequest struct {
	ExpectedVersion int               `json:"expected_version"`
	Scopes          authz.GrantScopes `json:"scopes"`
}

// InvitationItem is the safe public/in-app view of an invitation with masked email for privacy.
type InvitationItem struct {
	InvitationID       string            `json:"invitation_id"`
	InviteCode         string            `json:"invite_code"`
	ProfileID          string            `json:"profile_id"`
	ProfileName        string            `json:"profile_name,omitempty"`
	InviterName        string            `json:"inviter_name,omitempty"`
	RecipientName      string            `json:"recipient_name"`
	RecipientEmailMask string            `json:"recipient_email_masked"`
	ClaimedByName      string            `json:"claimed_by_name,omitempty"`
	ClaimedByEmailMask string            `json:"claimed_by_email_masked,omitempty"`
	Direction          string            `json:"direction"`
	Scopes             authz.GrantScopes `json:"scopes"`
	Status             string            `json:"status"`
	Version            int               `json:"version"`
	ExpiresAt          time.Time         `json:"expires_at"`
	AcceptedAt         *time.Time        `json:"accepted_at,omitempty"`
	ResolvedAt         *time.Time        `json:"resolved_at,omitempty"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

// GrantItem is the safe view of an access grant for s06/s17.
type GrantItem struct {
	GrantID          string            `json:"grant_id"`
	ProfileID        string            `json:"profile_id"`
	ProfileName      string            `json:"profile_name,omitempty"`
	OwnerAccountID   string            `json:"owner_account_id"`
	OwnerName        string            `json:"owner_name,omitempty"`
	GranteeAccountID string            `json:"grantee_account_id"`
	GranteeName      string            `json:"grantee_name,omitempty"`
	GranteeEmailMask string            `json:"grantee_email_masked,omitempty"`
	Direction        string            `json:"direction"`
	Scopes           authz.GrantScopes `json:"scopes"`
	Status           string            `json:"status"`
	Version          int               `json:"version"`
	ActivatedAt      time.Time         `json:"activated_at"`
	RevokedAt        *time.Time        `json:"revoked_at,omitempty"`
	UpdatedAt        time.Time         `json:"updated_at"`
}

// OverviewResponse powers screen s06 (no health/medication payloads included).
type OverviewResponse struct {
	SharedByMe          []GrantItem      `json:"shared_by_me"`
	SharedWithMe        []GrantItem      `json:"shared_with_me"`
	SentInvitations     []InvitationItem `json:"sent_invitations"`
	ReceivedInvitations []InvitationItem `json:"received_invitations"`
}

// GrantDetailResponse powers screen s17 with full revision history.
type GrantDetailResponse struct {
	Grant     GrantItem       `json:"grant"`
	Revisions []GrantRevision `json:"revisions"`
}

// InvitationActionResponse returns the updated invitation alongside optional operation_id.
type InvitationActionResponse struct {
	OperationID string         `json:"operation_id,omitempty"`
	Invitation  InvitationItem `json:"invitation"`
	Grant       *GrantItem     `json:"grant,omitempty"`
}

// GrantActionResponse returns the updated grant alongside optional operation_id.
type GrantActionResponse struct {
	OperationID string    `json:"operation_id,omitempty"`
	Grant       GrantItem `json:"grant"`
}

// MaskEmail masks an email address for Prototype screens s06/s09 (e.g. "minh@example.com" -> "m***@example.com").
func MaskEmail(email string) string {
	trimmed := strings.TrimSpace(email)
	at := strings.IndexByte(trimmed, '@')
	if at <= 0 {
		if trimmed == "" {
			return ""
		}
		return "***"
	}
	local := trimmed[:at]
	domain := trimmed[at:]
	if len(local) == 1 {
		return local + "***" + domain
	}
	return local[:1] + "***" + domain
}

func toInvitationItem(inv Invitation, direction string) InvitationItem {
	return InvitationItem{
		InvitationID:       inv.ID,
		InviteCode:         inv.InviteCode,
		ProfileID:          inv.ProfileID,
		ProfileName:        inv.ProfileName,
		InviterName:        inv.InviterName,
		RecipientName:      inv.RecipientName,
		RecipientEmailMask: MaskEmail(inv.RecipientEmail),
		ClaimedByName:      inv.ClaimedByName,
		ClaimedByEmailMask: MaskEmail(inv.ClaimedByEmail),
		Direction:          direction,
		Scopes:             inv.Scopes,
		Status:             inv.Status,
		Version:            inv.Version,
		ExpiresAt:          inv.ExpiresAt.UTC(),
		AcceptedAt:         inv.AcceptedAt,
		ResolvedAt:         inv.ResolvedAt,
		CreatedAt:          inv.CreatedAt.UTC(),
		UpdatedAt:          inv.UpdatedAt.UTC(),
	}
}

func toGrantItem(g AccessGrant, direction string) GrantItem {
	return GrantItem{
		GrantID:          g.ID,
		ProfileID:        g.ProfileID,
		ProfileName:      g.ProfileName,
		OwnerAccountID:   g.OwnerAccountID,
		OwnerName:        g.OwnerName,
		GranteeAccountID: g.GranteeAccountID,
		GranteeName:      g.GranteeName,
		GranteeEmailMask: MaskEmail(g.GranteeEmail),
		Direction:        direction,
		Scopes:           g.Scopes,
		Status:           g.Status,
		Version:          g.Version,
		ActivatedAt:      g.ActivatedAt.UTC(),
		RevokedAt:        g.RevokedAt,
		UpdatedAt:        g.UpdatedAt.UTC(),
	}
}
