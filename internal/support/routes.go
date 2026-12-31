package support

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/middleware"
)

const (
	BucketSupportRead  = "support-read"
	BucketSupportWrite = "support-write"

	RouteCases          = "/support/cases"
	RouteCaseDetail     = "/support/cases/:caseId"
	RouteCaseSupplement = "/support/cases/:caseId/supplements"
	RouteCaseAppeal     = "/support/cases/:caseId/appeal"

	RouteOpsCases      = "/ops/support/cases"
	RouteOpsCaseDetail = "/ops/support/cases/:caseId"
	RouteOpsCaseRoute  = "/ops/support/cases/:caseId/route"
	RouteOpsCaseDecide = "/ops/support/cases/:caseId/decide"
)

// RegisterRoutes mounts Flow 17 routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 17 routes with dedicated rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	router.POST(RouteCases, middleware.NonNilHandlers(authMW, writeLimiter, h.SubmitCase)...)
	router.GET(RouteCases, middleware.NonNilHandlers(authMW, readLimiter, h.ListMyCases)...)
	router.GET(RouteCaseDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetMyCaseDetail)...)
	router.POST(RouteCaseSupplement, middleware.NonNilHandlers(authMW, writeLimiter, h.AddSupplement)...)
	router.POST(RouteCaseAppeal, middleware.NonNilHandlers(authMW, writeLimiter, h.AppealCase)...)

	router.GET(RouteOpsCases, middleware.NonNilHandlers(authMW, readLimiter, h.ListOpsCases)...)
	router.GET(RouteOpsCaseDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetOpsCaseDetail)...)
	router.POST(RouteOpsCaseRoute, middleware.NonNilHandlers(authMW, writeLimiter, h.RouteCase)...)
	router.POST(RouteOpsCaseDecide, middleware.NonNilHandlers(authMW, writeLimiter, h.DecideCase)...)
}

// InitModule wires Flow 17 repository, service, and HTTP routes.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc, payableHolder PayableHolder) Service {
	repo := NewRepository(db)
	svc := NewService(repo, payableHolder)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketSupportRead,
		MaxRequests: sec.SupportRead.MaxRequests,
		Window:      sec.SupportRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketSupportWrite,
		MaxRequests: sec.SupportWrite.MaxRequests,
		Window:      sec.SupportWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
	return svc
}
