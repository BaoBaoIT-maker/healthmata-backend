package authz

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"healthmata/pkg/id"
)

const (
	DefaultProfileTimezone = "Asia/Ho_Chi_Minh"

	// AccessRoleOwner and AccessRoleCaregiver denote how an actor accesses a profile (s05).
	AccessRoleOwner     = "OWNER"
	AccessRoleCaregiver = "CAREGIVER"

	// GrantStatusActive identifies active caregiver access grants enforced by AuthorizeProfileScope.
	GrantStatusActive = "ACTIVE"
)

// Scope represents the fine-grained permission required to execute an operation on a profile.
type Scope string

const (
	ScopeOwnerOnly     Scope = "OWNER_ONLY"
	ScopeAnyRead       Scope = "ANY_READ"
	ScopeViewSchedule  Scope = "VIEW_SCHEDULE"
	ScopeViewMedicine  Scope = "VIEW_MEDICINE"
	ScopeViewHealth    Scope = "VIEW_HEALTH"
	ScopeWriteMedicine Scope = "WRITE_MEDICINE"
	ScopeEditMedicine  Scope = "EDIT_MEDICINE"
	ScopeWriteHealth   Scope = "WRITE_HEALTH"
	ScopeEditHealth    Scope = "EDIT_HEALTH"
)

var (
	// ErrInvalidProfileID indicates a malformed profile identifier.
	ErrInvalidProfileID = errors.New("invalid profile id")
	// ErrAuthRequired indicates the actor account ID is missing.
	ErrAuthRequired = errors.New("authentication required")
	// ErrProfileNotFound indicates the target profile does not exist.
	ErrProfileNotFound = errors.New("profile not found")
	// ErrProfileForbidden indicates the actor lacks access permission for the profile or required scope.
	ErrProfileForbidden = errors.New("access denied for profile")
	// ErrInvalidScopes indicates an invalid combination of grant scopes.
	ErrInvalidScopes = errors.New("invalid grant scopes")
)

// GrantScopes holds the 5 Prototype Flow 05–07 permission flags for a single direction A -> B.
type GrantScopes struct {
	Schedule bool `json:"schedule"`
	Medicine bool `json:"medicine"`
	Health   bool `json:"health"`
	Write    bool `json:"write"`
	Edit     bool `json:"edit"`
}

// AllScopes returns a GrantScopes value with all 5 permissions enabled (used for profile owners).
func AllScopes() GrantScopes {
	return GrantScopes{
		Schedule: true,
		Medicine: true,
		Health:   true,
		Write:    true,
		Edit:     true,
	}
}

// HasAnyRead reports whether at least one read domain scope is granted.
func (s GrantScopes) HasAnyRead() bool {
	return s.Schedule || s.Medicine || s.Health
}

// Validate enforces Prototype scope invariants: at least one read scope must be enabled,
// and write/edit require at least medicine or health read access.
func (s GrantScopes) Validate() error {
	if !s.HasAnyRead() {
		return fmt.Errorf("%w: at least one of schedule, medicine, or health must be enabled", ErrInvalidScopes)
	}
	if (s.Write || s.Edit) && !s.Medicine && !s.Health {
		return fmt.Errorf("%w: write and edit require medicine or health read scope", ErrInvalidScopes)
	}
	return nil
}

// IsSubsetOf reports whether every enabled flag in s is also enabled in parent.
func (s GrantScopes) IsSubsetOf(parent GrantScopes) bool {
	if s.Schedule && !parent.Schedule {
		return false
	}
	if s.Medicine && !parent.Medicine {
		return false
	}
	if s.Health && !parent.Health {
		return false
	}
	if s.Write && !parent.Write {
		return false
	}
	if s.Edit && !parent.Edit {
		return false
	}
	return true
}

// Satisfies reports whether this grant scope set permits the requested operation scope.
func (s GrantScopes) Satisfies(required Scope) bool {
	switch required {
	case ScopeOwnerOnly:
		return false
	case ScopeAnyRead:
		return s.HasAnyRead()
	case ScopeViewSchedule:
		return s.Schedule
	case ScopeViewMedicine:
		return s.Medicine
	case ScopeViewHealth:
		return s.Health
	case ScopeWriteMedicine:
		return s.Medicine && s.Write
	case ScopeEditMedicine:
		return s.Medicine && s.Edit
	case ScopeWriteHealth:
		return s.Health && s.Write
	case ScopeEditHealth:
		return s.Health && s.Edit
	default:
		return false
	}
}

// ProfileAccess carries resolved ownership, grant metadata, scopes, and timezone for an authorized profile.
type ProfileAccess struct {
	ProfileID      string
	OwnerAccountID string
	Timezone       string
	IsOwner        bool
	GrantID        string
	GrantVersion   int
	Scopes         GrantScopes
}

// ProfileAuthorizer checks whether an actor account can access a given profile and scope.
type ProfileAuthorizer interface {
	AuthorizeProfile(ctx context.Context, actorAccountID, profileID string) (*ProfileAccess, error)
	AuthorizeProfileScope(ctx context.Context, actorAccountID, profileID string, required Scope) (*ProfileAccess, error)
}

// SQLProfileAuthorizer validates profile ownership and active caregiver access_grants in one SQL round-trip.
type SQLProfileAuthorizer struct {
	db *sql.DB
}

// NewSQLProfileAuthorizer constructs a PostgreSQL-backed ProfileAuthorizer.
func NewSQLProfileAuthorizer(db *sql.DB) *SQLProfileAuthorizer {
	return &SQLProfileAuthorizer{db: db}
}

// AuthorizeProfile enforces owner-only access (backward-compatible default).
func (a *SQLProfileAuthorizer) AuthorizeProfile(ctx context.Context, actorAccountID, profileID string) (*ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorAccountID, profileID, ScopeOwnerOnly)
}

// AuthorizeProfileScope verifies actor authentication, profile existence, and either ownership or an
// active access_grant satisfying requiredScope in a single LEFT JOIN query backed by uq_access_grants_active.
func (a *SQLProfileAuthorizer) AuthorizeProfileScope(ctx context.Context, actorAccountID, profileID string, required Scope) (*ProfileAccess, error) {
	if strings.TrimSpace(actorAccountID) == "" {
		return nil, ErrAuthRequired
	}
	trimmedProfileID := strings.TrimSpace(profileID)
	if !id.IsValidUUID(trimmedProfileID) {
		return nil, fmt.Errorf("%w: profileId must be a valid UUID", ErrInvalidProfileID)
	}

	const query = `
		SELECT
			p.id,
			p.owner_account_id,
			p.timezone,
			g.id,
			g.version,
			COALESCE(g.can_view_schedule, FALSE),
			COALESCE(g.can_view_medicine, FALSE),
			COALESCE(g.can_view_health, FALSE),
			COALESCE(g.can_write, FALSE),
			COALESCE(g.can_edit, FALSE)
		FROM profiles p
		LEFT JOIN access_grants g
			ON g.profile_id = p.id
			AND g.grantee_account_id = $2::uuid
			AND g.status = $3
		WHERE p.id = $1::uuid
	`
	var (
		access       ProfileAccess
		grantID      sql.NullString
		grantVersion sql.NullInt64
	)
	err := a.db.QueryRowContext(ctx, query, trimmedProfileID, actorAccountID, GrantStatusActive).Scan(
		&access.ProfileID,
		&access.OwnerAccountID,
		&access.Timezone,
		&grantID,
		&grantVersion,
		&access.Scopes.Schedule,
		&access.Scopes.Medicine,
		&access.Scopes.Health,
		&access.Scopes.Write,
		&access.Scopes.Edit,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProfileNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("authorize profile query: %w", err)
	}

	if strings.TrimSpace(access.Timezone) == "" {
		access.Timezone = DefaultProfileTimezone
	}

	if access.OwnerAccountID == actorAccountID {
		access.IsOwner = true
		access.Scopes = AllScopes()
		return &access, nil
	}

	if !grantID.Valid || !access.Scopes.Satisfies(required) {
		return nil, ErrProfileForbidden
	}

	access.IsOwner = false
	access.GrantID = grantID.String
	access.GrantVersion = int(grantVersion.Int64)
	return &access, nil
}
