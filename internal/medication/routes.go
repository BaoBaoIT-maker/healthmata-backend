package medication

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/medication/handler"
	"healthmata/internal/medication/repository"
	"healthmata/internal/medication/service"
)

const (
	ProfilesRouteGroup         = "/profiles"
	MedicationSchedulesSubpath = "/:profileId/medication-schedules"
	ScheduleDetailSubpath      = "/:profileId/medication-schedules/:scheduleId"
	StopScheduleSubpath        = "/:profileId/medication-schedules/:scheduleId/stop"
)

// RegisterRoutes registers the medication routes onto the provided gin router.
func RegisterRoutes(router gin.IRouter, h *handler.MedicationHandler, authMW gin.HandlerFunc) {
	profiles := router.Group(ProfilesRouteGroup)
	{
		if authMW != nil {
			profiles.POST(MedicationSchedulesSubpath, authMW, h.CreateSchedule)
			profiles.GET(MedicationSchedulesSubpath, authMW, h.ListSchedules)
			profiles.GET(ScheduleDetailSubpath, authMW, h.GetSchedule)
			profiles.PATCH(ScheduleDetailSubpath, authMW, h.UpdateSchedule)
			profiles.POST(StopScheduleSubpath, authMW, h.StopSchedule)
		} else {
			profiles.POST(MedicationSchedulesSubpath, h.CreateSchedule)
			profiles.GET(MedicationSchedulesSubpath, h.ListSchedules)
			profiles.GET(ScheduleDetailSubpath, h.GetSchedule)
			profiles.PATCH(ScheduleDetailSubpath, h.UpdateSchedule)
			profiles.POST(StopScheduleSubpath, h.StopSchedule)
		}
	}
}

// InitModule wires the repository, service, and handler layers using the provided DB pool and auth middleware.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc) {
	repo := repository.NewMedicationRepository(db)
	svc := service.NewMedicationService(repo)
	h := handler.NewMedicationHandler(svc)
	RegisterRoutes(router, h, authMW)
}

// InitModuleWithService allows mounting routes with a custom MedicationService (for testing or mocks).
func InitModuleWithService(router gin.IRouter, svc service.MedicationService, authMW gin.HandlerFunc) {
	h := handler.NewMedicationHandler(svc)
	RegisterRoutes(router, h, authMW)
}
