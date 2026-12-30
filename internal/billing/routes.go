package billing

import (
	"database/sql"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/middleware"
)

const (
	BucketBillingRead    = "billing-read"
	BucketBillingWrite   = "billing-write"
	BucketBillingWebhook = "billing-webhook"

	RouteBillingOffers          = "/billing/offers"
	RouteBillingEntitlement     = "/billing/entitlement"
	RouteBillingSandboxCheckout = "/billing/sandbox/checkout-token"
	RouteBillingVerifyPurchase  = "/billing/purchases/verify"
	RouteBillingCancelRenewal   = "/billing/subscriptions/cancel-renewal"
	RouteBillingRestorePurchase = "/billing/purchases/restore"
	RouteBillingTransactions    = "/billing/transactions"
	RouteBillingWebhook         = "/billing/webhooks/:channel"
	RouteBillingOpsReconcile    = "/billing/ops/reconcile"
	RouteBillingOpsTransactions = "/billing/ops/transactions"
)

// RegisterRoutes mounts Flow 13 billing routes without rate limiters (unit-test friendly).
func RegisterRoutes(router gin.IRouter, h *Handler, authMW gin.HandlerFunc, enableSandbox bool) {
	RegisterRoutesWithLimiters(router, h, authMW, nil, nil, nil, enableSandbox)
}

// RegisterRoutesWithLimiters mounts Flow 13 billing routes with dedicated rate limiters.
func RegisterRoutesWithLimiters(router gin.IRouter, h *Handler, authMW, readLimiter, writeLimiter, webhookLimiter gin.HandlerFunc, enableSandbox bool) {
	router.GET(RouteBillingOffers, middleware.NonNilHandlers(authMW, readLimiter, h.ListOffers)...)
	router.GET(RouteBillingEntitlement, middleware.NonNilHandlers(authMW, readLimiter, h.GetEntitlement)...)
	if enableSandbox {
		router.POST(RouteBillingSandboxCheckout, middleware.NonNilHandlers(authMW, writeLimiter, h.IssueSandboxCheckoutToken)...)
	}
	router.POST(RouteBillingVerifyPurchase, middleware.NonNilHandlers(authMW, writeLimiter, h.VerifyPurchase)...)
	router.POST(RouteBillingCancelRenewal, middleware.NonNilHandlers(authMW, writeLimiter, h.CancelRenewal)...)
	router.POST(RouteBillingRestorePurchase, middleware.NonNilHandlers(authMW, writeLimiter, h.RestorePurchase)...)
	router.GET(RouteBillingTransactions, middleware.NonNilHandlers(authMW, readLimiter, h.ListTransactions)...)
	router.GET(RouteBillingOpsTransactions, middleware.NonNilHandlers(authMW, readLimiter, h.ListOpsTransactions)...)
	router.POST(RouteBillingOpsReconcile, middleware.NonNilHandlers(authMW, writeLimiter, h.ReconcileSubscription)...)
	// Public store webhook endpoint guarded by IP rate limit and adapter signature verification.
	router.POST(RouteBillingWebhook, middleware.NonNilHandlers(webhookLimiter, h.HandleWebhook)...)
}

// InitModule wires Flow 13 repository, channel verifiers, service, and HTTP routes.
func InitModule(router gin.IRouter, db *sql.DB, cfg config.Config, authMW gin.HandlerFunc, author authz.ProfileAuthorizer) Service {
	repo := NewRepository(db)

	var sandbox *SandboxSimulatorVerifier
	adapters := []BillingVerifier{
		NewStripeBillingVerifier(cfg.Payment),
		NewAppleAppStoreVerifier(cfg.Billing),
		NewGooglePlayVerifier(cfg.Billing),
	}
	if cfg.Billing.EnableSandboxSimulator {
		sandbox = NewSandboxSimulatorVerifier(DeriveSandboxSecret(cfg.Billing.SandboxSecret, cfg.JWTSecret))
		adapters = append(adapters, sandbox)
	}
	registry := NewVerifierRegistry(adapters...)

	svc := NewService(repo, author, registry, sandbox)
	h := NewHandler(svc)

	sec := config.DefaultSecurityPolicy()
	keyByUser := middleware.KeyByContextKeyOrIP(ContextKeyUserID)
	readLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketBillingRead,
		MaxRequests: sec.BillingRead.MaxRequests,
		Window:      sec.BillingRead.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	writeLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketBillingWrite,
		MaxRequests: sec.BillingWrite.MaxRequests,
		Window:      sec.BillingWrite.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     keyByUser,
	})
	webhookLimiter := middleware.RateLimit(middleware.RateLimitPolicy{
		Name:        BucketBillingWebhook,
		MaxRequests: sec.BillingWebhook.MaxRequests,
		Window:      sec.BillingWebhook.Window,
		MaxEntries:  sec.RateLimitMaxEntries,
		KeyFunc:     middleware.KeyByClientIP,
	})

	RegisterRoutesWithLimiters(router, h, authMW, readLimiter, writeLimiter, webhookLimiter, cfg.Billing.EnableSandboxSimulator)
	return svc
}
