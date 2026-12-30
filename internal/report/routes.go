package report

import (
	"context"
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/internal/health"
	"healthmata/pkg/authz"
	"healthmata/pkg/gemini"
	"healthmata/pkg/middleware"
)

const (
	ProfilesRouteGroup  = "/profiles"
	ReportsSubpath      = "/:profileId/reports"
	ReportDetailSubpath = "/:profileId/reports/:reportId"
	ReportRetrySubpath  = "/:profileId/reports/:reportId/retry"
	ReportFileSubpath   = "/:profileId/reports/:reportId/file"

	BucketReportRead  = "report-read"
	BucketReportWrite = "report-write"
)

// RegisterRoutes mounts Flow 12 report routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 12 report routes with dedicated user-scoped read/write rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	profiles := router.Group(ProfilesRouteGroup)
	{
		profiles.POST(ReportsSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateReport)...)
		profiles.GET(ReportsSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.ListReports)...)
		profiles.GET(ReportDetailSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.GetReportDetail)...)
		profiles.POST(ReportRetrySubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.RetryReport)...)
		profiles.GET(ReportFileSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.DownloadReportFile)...)
	}
}

// InitModule wires Flow 12 report repository, readers, Gemini narrative generator, bounded worker, and HTTP handlers.
func InitModule(
	router gin.IRouter,
	db *sql.DB,
	authMW gin.HandlerFunc,
	author authz.ProfileAuthorizer,
	healthSvc health.Service,
	healthRepo health.Repository,
	geminiClient gemini.Client,
	aiProvider string,
	entitlement ...EntitlementChecker,
) *BoundedWorker {
	repo := NewRepository(db)
	healthRdr := NewSQLHealthSnapshotReader(healthSvc, healthRepo)
	medRdr := NewSQLMedicationSnapshotReader(db)

	geminiGen := NewGeminiNarrativeGenerator(geminiClient)
	fallback := NewTemplateFallbackGenerator()
	validator := NewOutputValidator()
	worker := NewBoundedWorker(repo, geminiGen, fallback, validator, aiProvider, config.ReportWorkerMaxConcurrency)

	svc := NewService(repo, author, healthRdr, medRdr, worker, worker)
	if len(entitlement) > 0 && entitlement[0] != nil {
		if impl, ok := svc.(*serviceImpl); ok {
			impl.entitlement = entitlement[0]
		}
	}
	h := NewHandler(svc)

	if db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), config.ReportStartupRecoveryTimeout)
		worker.RecoverStaleJobs(ctx)
		cancel()
	}

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketReportRead,
		MaxRequests: sec.ReportRead.MaxRequests,
		Window:      sec.ReportRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketReportWrite,
		MaxRequests: sec.ReportWrite.MaxRequests,
		Window:      sec.ReportWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
	return worker
}
