package profile

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/middleware"
	"healthmata/pkg/response"
)

const (
	RouteProfiles      = "/profiles"
	BucketProfileRead  = "profile-read"
	BucketProfileWrite = "profile-write"

	ContextKeyUserID    = "userID"
	DefaultTimezone     = authz.DefaultProfileTimezone
	MaxDisplayNameRunes = 255

	MessageProfilesFound  = "PROFILES_FOUND"
	MessageProfileCreated = "PROFILE_CREATED"

	ErrCodeAuthRequired     = "AUTH_REQUIRED"
	ErrCodeValidationFailed = "VALIDATION_FAILED"
	ErrCodeInternalError    = "INTERNAL_ERROR"

	MsgAuthRequired      = "Authentication required to access profiles."
	MsgDisplayNameEmpty  = "display_name is required and must not exceed 255 characters."
	MsgInvalidTimezone   = "timezone must be a valid IANA timezone name."
	MsgInvalidJSON       = "Invalid JSON request body."
	MsgInternalError     = "An unexpected error occurred. Please try again."
)

var ErrNilDB = errors.New("database connection is not initialized")

const (
	AccessRoleOwner     = authz.AccessRoleOwner
	AccessRoleCaregiver = authz.AccessRoleCaregiver
)

// Profile represents a care-recipient profile owned by or actively shared with the authenticated account (s05).
type Profile struct {
	ID             string             `json:"profile_id"`
	OwnerAccountID string             `json:"owner_account_id"`
	DisplayName    string             `json:"display_name"`
	Timezone       string             `json:"timezone"`
	AccessRole     string             `json:"access_role,omitempty"`
	GrantID        string             `json:"grant_id,omitempty"`
	GrantVersion   int                `json:"grant_version,omitempty"`
	Scopes         *authz.GrantScopes `json:"scopes,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
}

// CreateProfileRequest represents the request payload for POST /profiles.
type CreateProfileRequest struct {
	DisplayName string `json:"display_name"`
	Timezone    string `json:"timezone,omitempty"`
}

// ListProfilesResponse represents the response payload for GET /profiles.
type ListProfilesResponse struct {
	Items []Profile `json:"items"`
}

// Repository defines persistence operations for care-recipient profiles.
type Repository interface {
	ListByOwner(ctx context.Context, ownerAccountID string) ([]Profile, error)
	CreateWithOnboarding(ctx context.Context, ownerAccountID, displayName, timezone string) (*Profile, error)
}

type pgRepository struct {
	db *sql.DB
}

// NewRepository constructs a PostgreSQL-backed profile Repository.
func NewRepository(db *sql.DB) Repository {
	return &pgRepository{db: db}
}

func (r *pgRepository) ListByOwner(ctx context.Context, ownerAccountID string) ([]Profile, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}

	// Single UNION ALL query returning owned profiles plus active shared profiles (s05).
	const query = `
		SELECT
			p.id, p.owner_account_id, p.display_name, p.timezone, p.created_at, p.updated_at,
			$2::text AS access_role, NULL::text AS grant_id, 0 AS grant_version,
			TRUE, TRUE, TRUE, TRUE, TRUE
		FROM profiles p
		WHERE p.owner_account_id = $1::uuid
		UNION ALL
		SELECT
			p.id, p.owner_account_id, p.display_name, p.timezone, p.created_at, p.updated_at,
			$3::text AS access_role, g.id::text AS grant_id, g.version AS grant_version,
			g.can_view_schedule, g.can_view_medicine, g.can_view_health, g.can_write, g.can_edit
		FROM access_grants g
		JOIN profiles p ON p.id = g.profile_id
		WHERE g.grantee_account_id = $1::uuid AND g.status = $4
		ORDER BY created_at ASC
	`
	rows, err := r.db.QueryContext(ctx, query, ownerAccountID, AccessRoleOwner, AccessRoleCaregiver, authz.GrantStatusActive)
	if err != nil {
		return nil, fmt.Errorf("list profiles failed: %w", err)
	}
	defer rows.Close()

	// Always allocate a non-nil slice so JSON serializes [] instead of null.
	items := make([]Profile, 0)
	for rows.Next() {
		var p Profile
		var grantID sql.NullString
		var grantVersion int
		var sc authz.GrantScopes
		if err := rows.Scan(
			&p.ID,
			&p.OwnerAccountID,
			&p.DisplayName,
			&p.Timezone,
			&p.CreatedAt,
			&p.UpdatedAt,
			&p.AccessRole,
			&grantID,
			&grantVersion,
			&sc.Schedule,
			&sc.Medicine,
			&sc.Health,
			&sc.Write,
			&sc.Edit,
		); err != nil {
			return nil, fmt.Errorf("scan profile failed: %w", err)
		}
		if p.AccessRole == AccessRoleCaregiver && grantID.Valid {
			p.GrantID = grantID.String
			p.GrantVersion = grantVersion
			p.Scopes = &sc
		}
		items = append(items, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate profiles failed: %w", err)
	}
	return items, nil
}

// CreateWithOnboarding inserts a new profile and marks the owner's onboarding flag complete atomically.
func (r *pgRepository) CreateWithOnboarding(ctx context.Context, ownerAccountID, displayName, timezone string) (*Profile, error) {
	if r.db == nil {
		return nil, ErrNilDB
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin profile tx failed: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	const insertProfileQ = `
		INSERT INTO profiles (owner_account_id, display_name, timezone, created_at, updated_at)
		VALUES ($1::uuid, $2, $3, NOW(), NOW())
		RETURNING id, owner_account_id, display_name, timezone, created_at, updated_at
	`
	var created Profile
	if err := tx.QueryRowContext(ctx, insertProfileQ, ownerAccountID, displayName, timezone).Scan(
		&created.ID,
		&created.OwnerAccountID,
		&created.DisplayName,
		&created.Timezone,
		&created.CreatedAt,
		&created.UpdatedAt,
	); err != nil {
		return nil, fmt.Errorf("insert profile failed: %w", err)
	}

	const completeOnboardingQ = `
		UPDATE users
		SET first_setup_completed = true, updated_at = NOW()
		WHERE id = $1::uuid AND first_setup_completed = false
	`
	if _, err := tx.ExecContext(ctx, completeOnboardingQ, ownerAccountID); err != nil {
		return nil, fmt.Errorf("update user onboarding failed: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit profile tx failed: %w", err)
	}
	return &created, nil
}

// Handler handles HTTP endpoints for care-recipient profiles.
type Handler struct {
	repo Repository
}

// NewHandler constructs a profile HTTP handler backed by the given Repository.
func NewHandler(repo Repository) *Handler {
	return &Handler{repo: repo}
}

// ListProfiles handles GET /profiles for the authenticated owner account.
func (h *Handler) ListProfiles(c *gin.Context) {
	actorID := c.GetString(ContextKeyUserID)
	if actorID == "" {
		response.Error(c, http.StatusUnauthorized, ErrCodeAuthRequired, MsgAuthRequired)
		return
	}

	items, err := h.repo.ListByOwner(c.Request.Context(), actorID)
	if err != nil {
		response.Error(c, http.StatusInternalServerError, ErrCodeInternalError, MsgInternalError)
		return
	}

	response.Success(c, http.StatusOK, MessageProfilesFound, ListProfilesResponse{Items: items})
}

// CreateProfile handles POST /profiles and completes s03 onboarding when applicable.
func (h *Handler) CreateProfile(c *gin.Context) {
	actorID := c.GetString(ContextKeyUserID)
	if actorID == "" {
		response.Error(c, http.StatusUnauthorized, ErrCodeAuthRequired, MsgAuthRequired)
		return
	}

	var req CreateProfileRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, ErrCodeValidationFailed, MsgInvalidJSON)
		return
	}

	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > MaxDisplayNameRunes {
		response.Error(c, http.StatusUnprocessableEntity, ErrCodeValidationFailed, MsgDisplayNameEmpty)
		return
	}

	timezone := strings.TrimSpace(req.Timezone)
	if timezone == "" {
		timezone = DefaultTimezone
	} else if _, err := time.LoadLocation(timezone); err != nil {
		response.Error(c, http.StatusUnprocessableEntity, ErrCodeValidationFailed, MsgInvalidTimezone)
		return
	}

	created, err := h.repo.CreateWithOnboarding(c.Request.Context(), actorID, displayName, timezone)
	if err != nil {
		response.Error(c, http.StatusInternalServerError, ErrCodeInternalError, MsgInternalError)
		return
	}

	response.Success(c, http.StatusCreated, MessageProfileCreated, created)
}

// RegisterRoutes mounts profile endpoints onto the router without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts profile endpoints with user-scoped read and write rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	router.GET(RouteProfiles, middleware.NonNilHandlers(authMW, readLimiter, h.ListProfiles)...)
	router.POST(RouteProfiles, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateProfile)...)
}

// InitModule wires the profile repository, handler, rate limiters, and routes onto router.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc) {
	repo := NewRepository(db)
	h := NewHandler(repo)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketProfileRead,
		MaxRequests: sec.ProfileRead.MaxRequests,
		Window:      sec.ProfileRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketProfileWrite,
		MaxRequests: sec.ProfileWrite.MaxRequests,
		Window:      sec.ProfileWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
}
