package health

import (
	"database/sql"
	"strings"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/internal/health/catalog"
	"healthmata/pkg/authz"
	"healthmata/pkg/gemini"
	"healthmata/pkg/middleware"
)

const (
	ProfilesRouteGroup     = "/profiles"
	CheckinsSubpath           = "/:profileId/check-ins"
	CheckinDetailSubpath      = "/:profileId/check-ins/:sessionId"
	CheckinAnswersSubpath     = "/:profileId/check-ins/:sessionId/answers"
	CheckinAnswersBatchSubpath = "/:profileId/check-ins/:sessionId/answers/batch"
	CheckinSubmitSubpath      = "/:profileId/check-ins/:sessionId/submit"
	HealthRecordsSubpath   = "/:profileId/health-records"
	HealthRecordDetailPath = "/:profileId/health-records/:recordId"
	AnalysisSubpath        = "/:profileId/analysis"

	BucketHealthRead  = "health-read"
	BucketHealthWrite = "health-write"
)

// RegisterRoutes mounts Flow 04 health routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 04 health routes with dedicated user-scoped read/write rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	profiles := router.Group(ProfilesRouteGroup)
	{
		profiles.POST(CheckinsSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateCheckinSession)...)
		profiles.GET(CheckinDetailSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.GetCheckinSession)...)
		profiles.POST(CheckinAnswersSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.SubmitAnswer)...)
		profiles.POST(CheckinAnswersBatchSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.SubmitAnswersBatch)...)
		profiles.POST(CheckinSubmitSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.SubmitCheckin)...)

		profiles.POST(HealthRecordsSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateMeasurement)...)
		profiles.GET(HealthRecordsSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.ListHealthRecords)...)
		profiles.GET(HealthRecordDetailPath, middleware.NonNilHandlers(authMW, readLimiter, h.GetHealthRecordDetail)...)
		profiles.PATCH(HealthRecordDetailPath, middleware.NonNilHandlers(authMW, writeLimiter, h.AmendMeasurement)...)

		profiles.GET(AnalysisSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.GetAnalysis)...)
	}
}

// InitModule wires the Flow 04 health repository, configured question selector (GEMINI or RULE), service, and HTTP handlers.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc, author authz.ProfileAuthorizer, geminiClient gemini.Client, aiProvider string) (Service, Repository) {
	repo := NewRepository(db)
	var selector catalog.QuestionSelector
	if strings.EqualFold(strings.TrimSpace(aiProvider), config.AIProviderRule) {
		selector = catalog.NewRuleBasedQuestionSelector()
	} else {
		selector = catalog.NewHybridAdaptiveQuestionSelector(geminiClient)
	}
	svc := NewService(repo, author, selector)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketHealthRead,
		MaxRequests: sec.HealthRead.MaxRequests,
		Window:      sec.HealthRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketHealthWrite,
		MaxRequests: sec.HealthWrite.MaxRequests,
		Window:      sec.HealthWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
	return svc, repo
}
