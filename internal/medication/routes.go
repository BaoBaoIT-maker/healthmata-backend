package medication

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/internal/medication/handler"
	"healthmata/internal/medication/repository"
	"healthmata/internal/medication/service"
	"healthmata/pkg/middleware"
)

const (
	ProfilesRouteGroup         = "/profiles"
	MedicationSchedulesSubpath = "/:profileId/medication-schedules"
	ScheduleDetailSubpath      = "/:profileId/medication-schedules/:scheduleId"
	StopScheduleSubpath        = "/:profileId/medication-schedules/:scheduleId/stop"

	BucketMedicationRead  = "medication-read"
	BucketMedicationWrite = "medication-write"
)

// RegisterRoutes registers the medication routes onto the provided gin router without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *handler.MedicationHandler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters registers medication routes with dedicated read and write user-scoped rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *handler.MedicationHandler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	profiles := router.Group(ProfilesRouteGroup)
	{
		profiles.POST(MedicationSchedulesSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateSchedule)...)
		profiles.GET(MedicationSchedulesSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.ListSchedules)...)
		profiles.GET(ScheduleDetailSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.GetSchedule)...)
		profiles.PATCH(ScheduleDetailSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.UpdateSchedule)...)
		profiles.POST(StopScheduleSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.StopSchedule)...)
	}
}

// InitModule wires the repository, service, and handler layers using the provided DB pool, auth middleware, and rate limiters.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc) {
	repo := repository.NewMedicationRepository(db)
	svc := service.NewMedicationService(repo)
	h := handler.NewMedicationHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(handler.ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketMedicationRead,
		MaxRequests: sec.MedicationRead.MaxRequests,
		Window:      sec.MedicationRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketMedicationWrite,
		MaxRequests: sec.MedicationWrite.MaxRequests,
		Window:      sec.MedicationWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
}

// InitModuleWithService allows mounting routes with a custom MedicationService (for testing or mocks).
func InitModuleWithService(router gin.IRouter, svc service.MedicationService, authMW gin.HandlerFunc) {
	h := handler.NewMedicationHandler(svc)
	RegisterRoutes(router, h, authMW)
}
