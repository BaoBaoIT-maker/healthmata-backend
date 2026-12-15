package authz

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"healthmata/pkg/id"
)

const DefaultProfileTimezone = "Asia/Ho_Chi_Minh"

var (
	// ErrInvalidProfileID indicates a malformed profile identifier.
	ErrInvalidProfileID = errors.New("invalid profile id")
	// ErrAuthRequired indicates the actor account ID is missing.
	ErrAuthRequired = errors.New("authentication required")
	// ErrProfileNotFound indicates the target profile does not exist.
	ErrProfileNotFound = errors.New("profile not found")
	// ErrProfileForbidden indicates the actor lacks access permission for the profile.
	ErrProfileForbidden = errors.New("access denied for profile")
)

// ProfileAccess carries resolved ownership and timezone metadata for an authorized profile.
type ProfileAccess struct {
	ProfileID      string
	OwnerAccountID string
	Timezone       string
}

// ProfileAuthorizer checks whether an actor account can access a given profile.
type ProfileAuthorizer interface {
	AuthorizeProfile(ctx context.Context, actorAccountID, profileID string) (*ProfileAccess, error)
}

// SQLProfileAuthorizer validates profile existence and ownership against PostgreSQL.
type SQLProfileAuthorizer struct {
	db *sql.DB
}

// NewSQLProfileAuthorizer constructs a PostgreSQL-backed ProfileAuthorizer.
func NewSQLProfileAuthorizer(db *sql.DB) *SQLProfileAuthorizer {
	return &SQLProfileAuthorizer{db: db}
}

// AuthorizeProfile verifies actor authentication, profile existence, and ownership.
// ponytail: owner-only check in Phase 2; upgrade path is checking access_grants here when Flow 05 Caregiver lands.
func (a *SQLProfileAuthorizer) AuthorizeProfile(ctx context.Context, actorAccountID, profileID string) (*ProfileAccess, error) {
	if strings.TrimSpace(actorAccountID) == "" {
		return nil, ErrAuthRequired
	}
	trimmedProfileID := strings.TrimSpace(profileID)
	if !id.IsValidUUID(trimmedProfileID) {
		return nil, fmt.Errorf("%w: profileId must be a valid UUID", ErrInvalidProfileID)
	}

	const query = `
		SELECT id, owner_account_id, timezone
		FROM profiles
		WHERE id = $1
	`
	var access ProfileAccess
	err := a.db.QueryRowContext(ctx, query, trimmedProfileID).Scan(
		&access.ProfileID,
		&access.OwnerAccountID,
		&access.Timezone,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProfileNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("authorize profile query: %w", err)
	}

	if access.OwnerAccountID != actorAccountID {
		return nil, ErrProfileForbidden
	}

	if strings.TrimSpace(access.Timezone) == "" {
		access.Timezone = DefaultProfileTimezone
	}
	return &access, nil
}
