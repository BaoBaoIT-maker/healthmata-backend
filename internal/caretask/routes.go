package caretask

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/middleware"
)

const (
	BucketCareTaskRead  = "caretask-read"
	BucketCareTaskWrite = "caretask-write"

	RouteCareTasks          = "/care-tasks"
	RouteCareTaskPrefs      = "/care-tasks/reminder-preferences"
	RouteProfileCareTasks   = "/profiles/:profileId/care-tasks"
	RouteProfileCareBoard   = "/profiles/:profileId/care-tasks/board"
	RouteCareTaskDetail     = "/care-tasks/:taskId"
	RouteCareTaskAccept     = "/care-tasks/:taskId/accept"
	RouteCareTaskDecline    = "/care-tasks/:taskId/decline"
	RouteCareTaskReassign   = "/care-tasks/:taskId/reassign"
	RouteCareTaskComplete   = "/care-tasks/:taskId/complete"
	RouteCareTaskCancel     = "/care-tasks/:taskId/cancel"
	RouteCareTaskHandoffs   = "/care-tasks/:taskId/handoffs"
	RouteHandoffAccept      = "/care-tasks/:taskId/handoffs/:handoffId/accept"
	RouteHandoffDecline     = "/care-tasks/:taskId/handoffs/:handoffId/decline"
	RouteHandoffCancel      = "/care-tasks/:taskId/handoffs/:handoffId/cancel"
)

// RegisterRoutes mounts Flow 11 routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 11 routes with user-scoped read/write rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	router.GET(RouteCareTasks, middleware.NonNilHandlers(authMW, readLimiter, h.ListTasks)...)
	router.GET(RouteCareTaskPrefs, middleware.NonNilHandlers(authMW, readLimiter, h.GetReminderPreferences)...)
	router.PUT(RouteCareTaskPrefs, middleware.NonNilHandlers(authMW, writeLimiter, h.UpdateReminderPreferences)...)
	router.POST(RouteProfileCareTasks, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateTask)...)
	router.GET(RouteProfileCareBoard, middleware.NonNilHandlers(authMW, readLimiter, h.GetBoard)...)
	router.GET(RouteCareTaskDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetTaskDetail)...)
	router.PATCH(RouteCareTaskDetail, middleware.NonNilHandlers(authMW, writeLimiter, h.UpdateTask)...)
	router.POST(RouteCareTaskAccept, middleware.NonNilHandlers(authMW, writeLimiter, h.AcceptTask)...)
	router.POST(RouteCareTaskDecline, middleware.NonNilHandlers(authMW, writeLimiter, h.DeclineTask)...)
	router.POST(RouteCareTaskReassign, middleware.NonNilHandlers(authMW, writeLimiter, h.ReassignTask)...)
	router.POST(RouteCareTaskComplete, middleware.NonNilHandlers(authMW, writeLimiter, h.CompleteTask)...)
	router.POST(RouteCareTaskCancel, middleware.NonNilHandlers(authMW, writeLimiter, h.CancelTask)...)
	router.POST(RouteCareTaskHandoffs, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateHandoff)...)
	router.POST(RouteHandoffAccept, middleware.NonNilHandlers(authMW, writeLimiter, h.AcceptHandoff)...)
	router.POST(RouteHandoffDecline, middleware.NonNilHandlers(authMW, writeLimiter, h.DeclineHandoff)...)
	router.POST(RouteHandoffCancel, middleware.NonNilHandlers(authMW, writeLimiter, h.CancelHandoff)...)
}

// InitModule wires Flow 11 repository, service, HTTP handler, and rate-limited routes.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc, author authz.ProfileAuthorizer) Service {
	repo := NewRepository(db)
	svc := NewService(repo, author)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketCareTaskRead,
		MaxRequests: sec.CareTaskRead.MaxRequests,
		Window:      sec.CareTaskRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketCareTaskWrite,
		MaxRequests: sec.CareTaskWrite.MaxRequests,
		Window:      sec.CareTaskWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
	return svc
}
