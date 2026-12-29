package privacy

import (
	"context"
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/middleware"
)

const (
	BucketPrivacyRead         = "privacy-read"
	BucketPrivacyWrite        = "privacy-write"
	BucketPrivacyStatusLookup = "privacy-status-lookup"

	RoutePrivacyExports        = "/privacy/exports"
	RoutePrivacyExportDetail   = "/privacy/exports/:exportId"
	RoutePrivacyExportDownload = "/privacy/exports/:exportId/download"
	RoutePrivacyDeletionImpact = "/privacy/deletion-impact"
	RoutePrivacyDeletionCreate = "/privacy/deletion-requests"
	RoutePrivacyDeletionStatus = "/privacy/deletion-requests/status"
)

// RegisterRoutes mounts Flow 10 routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 10 routes with appropriate user/IP rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter, statusLimiter gin.HandlerFunc) {
	router.POST(RoutePrivacyExports, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateExport)...)
	router.GET(RoutePrivacyExports, middleware.NonNilHandlers(authMW, readLimiter, h.ListExports)...)
	router.GET(RoutePrivacyExportDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetExportDetail)...)
	router.GET(RoutePrivacyExportDownload, middleware.NonNilHandlers(authMW, readLimiter, h.DownloadExport)...)
	router.GET(RoutePrivacyDeletionImpact, middleware.NonNilHandlers(authMW, readLimiter, h.GetDeletionImpact)...)
	router.POST(RoutePrivacyDeletionCreate, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateDeletionRequest)...)
	// Public post-lockout tracking endpoint guarded by IP rate limit + constant-time SHA-256 token verification.
	router.POST(RoutePrivacyDeletionStatus, middleware.NonNilHandlers(statusLimiter, h.LookupDeletionStatus)...)
}

// InitModule wires Flow 10 repository, bounded worker, service, HTTP handler, and rate-limited routes.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc, author authz.ProfileAuthorizer, invalidator StatusInvalidator, hooks ...AccountLockedTxHook) *BoundedWorker {
	repo := NewRepository(db, hooks...)
	worker := NewBoundedWorker(repo, config.PrivacyWorkerConcurrency)
	svc := NewService(repo, author, worker, invalidator)
	h := NewHandler(svc)

	if db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), config.PrivacyStartupRecoveryTimeout)
		worker.RecoverStaleJobs(ctx)
		cancel()
	}

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketPrivacyRead,
		MaxRequests: sec.PrivacyRead.MaxRequests,
		Window:      sec.PrivacyRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketPrivacyWrite,
		MaxRequests: sec.PrivacyWrite.MaxRequests,
		Window:      sec.PrivacyWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	statusLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketPrivacyStatusLookup,
		MaxRequests: sec.PrivacyStatusLookup.MaxRequests,
		Window:      sec.PrivacyStatusLookup.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     middleware.KeyByClientIP,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter, statusLimiter)
	return worker
}
