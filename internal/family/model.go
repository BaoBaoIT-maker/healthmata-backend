package family

import (
	"time"

	"healthmata/pkg/authz"
)

const (
	InvitationStatusPending   = "PENDING"
	InvitationStatusAccepted  = "ACCEPTED"
	InvitationStatusActivated = "ACTIVATED"
	InvitationStatusDeclined  = "DECLINED"
	InvitationStatusCanceled  = "CANCELED"
	InvitationStatusExpired   = "EXPIRED"

	GrantStatusActive  = authz.GrantStatusActive
	GrantStatusRevoked = "REVOKED"
	GrantStatusLeft    = "LEFT"

	GrantActionActivated = "ACTIVATED"
	GrantActionUpdated   = "UPDATED"
	GrantActionReduced   = "REDUCED"
	GrantActionRevoked   = "REVOKED"
	GrantActionLeft      = "LEFT"

	OperationScopeFamily = "FAMILY"
	OpStatusSucceeded    = "SUCCEEDED"

	CommandCreateInvitation   = "CREATE_FAMILY_INVITATION"
	CommandAcceptInvitation   = "ACCEPT_FAMILY_INVITATION"
	CommandDeclineInvitation  = "DECLINE_FAMILY_INVITATION"
	CommandActivateInvitation = "ACTIVATE_FAMILY_INVITATION"
	CommandCancelInvitation   = "CANCEL_FAMILY_INVITATION"
	CommandReduceGrant        = "REDUCE_FAMILY_GRANT"
	CommandRevokeGrant        = "REVOKE_FAMILY_GRANT"
	CommandLeaveGrant         = "LEAVE_FAMILY_GRANT"

	DirectionOutgoing = "OUTGOING"
	DirectionIncoming = "INCOMING"
)

// AccountIdentity holds minimal user identity fields needed for invitation binding and masked display.
type AccountIdentity struct {
	ID       string
	Email    string
	FullName string
}

// Invitation represents a row in family_invitations (2-step Flow 05 handshake).
type Invitation struct {
	ID                 string            `json:"invitation_id"`
	InviteCode         string            `json:"invite_code"`
	ProfileID          string            `json:"profile_id"`
	ProfileName        string            `json:"profile_name,omitempty"`
	InviterAccountID   string            `json:"inviter_account_id,omitempty"`
	InviterName        string            `json:"inviter_name,omitempty"`
	RecipientName      string            `json:"recipient_name"`
	RecipientEmail     string            `json:"recipient_email"`
	ClaimedByAccountID *string           `json:"claimed_by_account_id,omitempty"`
	ClaimedByName      string            `json:"claimed_by_name,omitempty"`
	ClaimedByEmail     string            `json:"-"`
	Scopes             authz.GrantScopes `json:"scopes"`
	Status             string            `json:"status"`
	Version            int               `json:"version"`
	ExpiresAt          time.Time         `json:"expires_at"`
	AcceptedAt         *time.Time        `json:"accepted_at,omitempty"`
	ResolvedAt         *time.Time        `json:"resolved_at,omitempty"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

// AccessGrant represents a unidirectional A -> B grant row in access_grants.
type AccessGrant struct {
	ID                 string            `json:"grant_id"`
	ProfileID          string            `json:"profile_id"`
	ProfileName        string            `json:"profile_name,omitempty"`
	OwnerAccountID     string            `json:"owner_account_id"`
	OwnerName          string            `json:"owner_name,omitempty"`
	GranteeAccountID   string            `json:"grantee_account_id"`
	GranteeName        string            `json:"grantee_name,omitempty"`
	GranteeEmail       string            `json:"grantee_email,omitempty"`
	SourceInvitationID *string           `json:"source_invitation_id,omitempty"`
	Scopes             authz.GrantScopes `json:"scopes"`
	Status             string            `json:"status"`
	Version            int               `json:"version"`
	ActivatedAt        time.Time         `json:"activated_at"`
	RevokedAt          *time.Time        `json:"revoked_at,omitempty"`
	RevokedByAccountID *string           `json:"revoked_by_account_id,omitempty"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

// GrantRevision represents an immutable audit row in access_grant_revisions.
type GrantRevision struct {
	ID             string             `json:"revision_id"`
	GrantID        string             `json:"grant_id"`
	Version        int                `json:"version"`
	Action         string             `json:"action"`
	ActorAccountID string             `json:"actor_account_id,omitempty"`
	PreviousScopes *authz.GrantScopes `json:"previous_scopes,omitempty"`
	NewScopes      authz.GrantScopes  `json:"new_scopes"`
	CreatedAt      time.Time          `json:"created_at"`
}
