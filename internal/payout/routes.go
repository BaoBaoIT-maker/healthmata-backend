package payout

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/middleware"
)

const (
	BucketPayoutRead  = "payout-read"
	BucketPayoutWrite = "payout-write"

	RouteEnsurePayable     = "/ops/payouts/payables/ensure"
	RoutePayables          = "/ops/payouts/payables"
	RoutePayableDetail     = "/ops/payouts/payables/:payableId"
	RoutePayableMatch      = "/ops/payouts/payables/:payableId/match"
	RoutePayableAdjustment = "/ops/payouts/payables/:payableId/adjustments"
	RoutePayableHold       = "/ops/payouts/payables/:payableId/hold"
	RoutePayablePropose    = "/ops/payouts/payables/:payableId/propose"
	RoutePayableReview     = "/ops/payouts/payables/:payableId/review"
	RoutePayableExecute    = "/ops/payouts/payables/:payableId/execute"
	RoutePayableCheck      = "/ops/payouts/payables/:payableId/check"
	RouteVerifyPayee       = "/ops/payouts/doctors/:doctorId/payee-account"
	RouteDoctorStatements  = "/doctor/statements"
	RouteOperationReceipt  = "/operations/:operationId"
)

// RegisterRoutes mounts Flow 18 and Flow 09 routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil)
}

// RegisterRoutesWithLimiters mounts Flow 18 and Flow 09 routes with dedicated rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter gin.HandlerFunc) {
	router.POST(RouteEnsurePayable, middleware.NonNilHandlers(authMW, writeLimiter, h.EnsurePayable)...)
	router.GET(RoutePayables, middleware.NonNilHandlers(authMW, readLimiter, h.ListPayables)...)
	router.GET(RoutePayableDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetPayableDetail)...)
	router.POST(RoutePayableMatch, middleware.NonNilHandlers(authMW, writeLimiter, h.MatchLedger)...)
	router.POST(RoutePayableAdjustment, middleware.NonNilHandlers(authMW, writeLimiter, h.AddAdjustment)...)
	router.POST(RoutePayableHold, middleware.NonNilHandlers(authMW, writeLimiter, h.SetHold)...)
	router.PUT(RouteVerifyPayee, middleware.NonNilHandlers(authMW, writeLimiter, h.VerifyPayeeAccount)...)
	router.POST(RoutePayablePropose, middleware.NonNilHandlers(authMW, writeLimiter, h.ProposePayout)...)
	router.POST(RoutePayableReview, middleware.NonNilHandlers(authMW, writeLimiter, h.ReviewProposal)...)
	router.POST(RoutePayableExecute, middleware.NonNilHandlers(authMW, writeLimiter, h.ExecutePayout)...)
	router.GET(RoutePayableCheck, middleware.NonNilHandlers(authMW, readLimiter, h.CheckPayoutStatus)...)
	router.GET(RouteDoctorStatements, middleware.NonNilHandlers(authMW, readLimiter, h.ListDoctorStatements)...)
	router.GET(RouteOperationReceipt, middleware.NonNilHandlers(authMW, readLimiter, h.GetOperationReceipt)...)
}

// InitModule wires Flow 18 and Flow 09 repository, service, and HTTP routes.
func InitModule(router gin.IRouter, db *sql.DB, authMW gin.HandlerFunc) Service {
	repo := NewRepository(db)
	svc := NewService(repo)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketPayoutRead,
		MaxRequests: sec.PayoutRead.MaxRequests,
		Window:      sec.PayoutRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketPayoutWrite,
		MaxRequests: sec.PayoutWrite.MaxRequests,
		Window:      sec.PayoutWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter)
	return svc
}
