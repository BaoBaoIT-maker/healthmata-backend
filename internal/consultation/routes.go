package consultation

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/middleware"
)

const (
	BucketConsultationRead  = "consultation-read"
	BucketConsultationWrite = "consultation-write"
	BucketPaymentWebhook    = "payment-webhook"

	RouteDoctors              = "/doctors"
	RouteDoctorDetail         = "/doctors/:doctorId"
	RouteDoctorSlots          = "/doctors/:doctorId/slots"
	RouteBookingHolds         = "/bookings/holds"
	RouteBookings             = "/bookings"
	RouteBookingDetail        = "/bookings/:bookingId"
	RouteBookingCheckout      = "/bookings/:bookingId/checkout"
	RouteBookingSandboxPay    = "/bookings/:bookingId/sandbox/pay"
	RouteBookingChangePreview = "/bookings/:bookingId/change-preview"
	RouteBookingReschedule    = "/bookings/:bookingId/reschedule"
	RouteBookingCancel        = "/bookings/:bookingId/cancel"
	RouteBookingRefund        = "/bookings/:bookingId/refund"
	RouteBookingRefundRequest = "/bookings/:bookingId/refund/request"
	RouteStripeWebhook        = "/payments/webhooks/stripe"
)

// RegisterRoutes mounts Flow 14 & 15 routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc, enableSandbox bool) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil, nil, enableSandbox)
}

// RegisterRoutesWithLimiters mounts Flow 14 & 15 routes with dedicated rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter, webhookLimiter gin.HandlerFunc, enableSandbox bool) {
	router.GET(RouteDoctors, middleware.NonNilHandlers(authMW, readLimiter, h.ListDoctors)...)
	router.GET(RouteDoctorDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetDoctorDetail)...)
	router.GET(RouteDoctorSlots, middleware.NonNilHandlers(authMW, readLimiter, h.GetDoctorSlots)...)

	router.POST(RouteBookingHolds, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateHold)...)
	router.GET(RouteBookings, middleware.NonNilHandlers(authMW, readLimiter, h.ListBookings)...)
	router.GET(RouteBookingDetail, middleware.NonNilHandlers(authMW, readLimiter, h.GetBookingDetail)...)
	router.POST(RouteBookingCheckout, middleware.NonNilHandlers(authMW, writeLimiter, h.CreateCheckout)...)
	if enableSandbox {
		router.POST(RouteBookingSandboxPay, middleware.NonNilHandlers(authMW, writeLimiter, h.SandboxPay)...)
	}

	router.GET(RouteBookingChangePreview, middleware.NonNilHandlers(authMW, readLimiter, h.GetChangePreview)...)
	router.POST(RouteBookingReschedule, middleware.NonNilHandlers(authMW, writeLimiter, h.RescheduleBooking)...)
	router.POST(RouteBookingCancel, middleware.NonNilHandlers(authMW, writeLimiter, h.CancelBooking)...)
	router.GET(RouteBookingRefund, middleware.NonNilHandlers(authMW, readLimiter, h.GetRefund)...)
	router.POST(RouteBookingRefundRequest, middleware.NonNilHandlers(authMW, writeLimiter, h.RequestRefund)...)

	// Public Stripe webhook guarded by IP rate limit and HMAC Stripe-Signature check.
	router.POST(RouteStripeWebhook, middleware.NonNilHandlers(webhookLimiter, h.HandleStripeWebhook)...)
}

// InitModule wires Flow 14 & 15 repository, payment gateway (Stripe or Sandbox), service, and HTTP routes.
func InitModule(router gin.IRouter, db *sql.DB, cfg config.Config, authMW gin.HandlerFunc, author authz.ProfileAuthorizer) Service {
	repo := NewRepository(db)
	gateway := NewPaymentGateway(cfg.Payment)
	svc := NewService(repo, author, gateway)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketConsultationRead,
		MaxRequests: sec.ConsultationRead.MaxRequests,
		Window:      sec.ConsultationRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketConsultationWrite,
		MaxRequests: sec.ConsultationWrite.MaxRequests,
		Window:      sec.ConsultationWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	webhookLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketPaymentWebhook,
		MaxRequests: sec.PaymentWebhook.MaxRequests,
		Window:      sec.PaymentWebhook.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     middleware.KeyByClientIP,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter, webhookLimiter, gateway.IsSandbox())
	return svc
}
