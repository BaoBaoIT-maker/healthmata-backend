package family

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/middleware"
)

const (
	BucketFamilyRead  = "family-read"
	BucketFamilyWrite = "family-write"

	RouteProfileInvitations = "/profiles/:profileId/family/invitations"
	RouteFamilyOverview     = "/family/overview"
	RouteInvitationByCode   = "/family/invitations/:inviteCode"
	RouteInvitationAccept   = "/family/invitations/:invitationId/accept"
	RouteInvitationDecline  = "/family/invitations/:invitationId/decline"
	RouteInvitationActivate = "/family/invitations/:invitationId/activate"
	RouteInvitationCancel   = "/family/invitations/:invitationId/cancel"
	RouteGrantDetail        = "/family/grants/:grantId"
	RouteGrantReduce        = "/family/grants/:grantId/reduce"
	RouteGrantRevoke        = "/family/grants/:grantId/revoke"
	RouteGrantLeave         = "/family/grants/:grantId/leave"
)

// RegisterRoutes mounts all 11 Flow 05/07 family routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 05/07 family routes with user-scoped read/write rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	router.GET(RouteFamilyOverview, middleware.NonNilHandlers(authMW, readLimiter, h.GetOverview)...)
	router.POST(RouteProfileInvitations, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateInvitation)...)
	router.GET(RouteInvitationByCode, middleware.NonNilHandlers(authMW, readLimiter, h.GetInvitationByCode)...)
	router.POST(RouteInvitationAccept, middleware.NonNilHandlers(authMW, writeLimiter, h.AcceptInvitation)...)
	router.POST(RouteInvitationDecline, middleware.NonNilHandlers(authMW, writeLimiter, h.DeclineInvitation)...)
	router.POST(RouteInvitationActivate, middleware.NonNilHandlers(authMW, writeLimiter, h.ActivateInvitation)...)
	router.POST(RouteInvitationCancel, middleware.NonNilHandlers(authMW, writeLimiter, h.CancelInvitation)...)
	router.GET(RouteGrantDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetGrantDetail)...)
	router.PATCH(RouteGrantReduce, middleware.NonNilHandlers(authMW, writeLimiter, h.ReduceGrant)...)
	router.POST(RouteGrantRevoke, middleware.NonNilHandlers(authMW, writeLimiter, h.RevokeGrant)...)
	router.POST(RouteGrantLeave, middleware.NonNilHandlers(authMW, writeLimiter, h.LeaveGrant)...)
}

// InitModule wires the family repository, service, HTTP handler, and rate-limited routes.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc, author authz.ProfileAuthorizer, hooks ...GrantEndedTxHook) Service {
	repo := NewRepository(db, hooks...)
	svc := NewService(repo, author)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketFamilyRead,
		MaxRequests: sec.FamilyRead.MaxRequests,
		Window:      sec.FamilyRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketFamilyWrite,
		MaxRequests: sec.FamilyWrite.MaxRequests,
		Window:      sec.FamilyWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
	return svc
}
