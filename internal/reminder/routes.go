package reminder

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/middleware"
)

const (
	ProfilesRouteGroup  = "/profiles"
	PreferenceSubpath   = "/:profileId/reminder-preferences"
	DevicesRouteGroup   = "/devices"
	DeviceDetailSubpath = "/:deviceId"

	BucketReminderRead  = "reminder-read"
	BucketReminderWrite = "reminder-write"
)

// RegisterRoutes mounts Flow 08 routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 08 routes with dedicated user-scoped read/write rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	profiles := router.Group(ProfilesRouteGroup)
	{
		profiles.GET(PreferenceSubpath, middleware.NonNilHandlers(authMW, readLimiter, h.GetPreference)...)
		profiles.PUT(PreferenceSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.UpdatePreference)...)
	}

	devices := router.Group(DevicesRouteGroup)
	{
		devices.PUT(DeviceDetailSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.UpsertDevice)...)
		devices.DELETE(DeviceDetailSubpath, middleware.NonNilHandlers(authMW, writeLimiter, h.RevokeDevice)...)
	}
}

// InitModule wires the Flow 08 repository, service, and HTTP handlers.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc, author authz.ProfileAuthorizer) {
	repo := NewRepository(db)
	svc := NewService(repo, author)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketReminderRead,
		MaxRequests: sec.ReminderRead.MaxRequests,
		Window:      sec.ReminderRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketReminderWrite,
		MaxRequests: sec.ReminderWrite.MaxRequests,
		Window:      sec.ReminderWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
}
