package middleware

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/token"
	pkgmiddleware "healthmata/pkg/middleware"
	"healthmata/pkg/response"
)

const (
	HeaderAuthorization = "Authorization"
	BearerPrefix        = "Bearer "

	ContextKeyUserID = "userID"
	ContextKeyUser   = "user"
)

// RateLimitMiddleware protects an auth endpoint against brute-force attacks by client IP.
func RateLimitMiddleware(maxRequests int, window time.Duration) gin.HandlerFunc {
	return NewAuthRateLimiter("auth-default", maxRequests, window, 0, false)
}

// NewAuthRateLimiter builds a dedicated auth route bucket using the shared bounded-LRU rate limiter.
func NewAuthRateLimiter(bucketName string, maxRequests int, window time.Duration, maxEntries int, byUserID bool) gin.HandlerFunc {
	keyFn := pkgmiddleware.KeyByClientIP
	if byUserID {
		keyFn = pkgmiddleware.KeyByContextKeyOrIP(ContextKeyUserID)
	}
	return pkgmiddleware.RateLimit(pkgmiddleware.RateLimitPolicy{
		Name:         bucketName,
		MaxRequests:  maxRequests,
		Window:       window,
		MaxEntries:   maxEntries,
		KeyFunc:      keyFn,
		ErrorCode:    string(autherrors.RATE_LIMITED),
		ErrorMessage: autherrors.MsgFor(autherrors.RATE_LIMITED),
	})
}

// RequireAuth validates the JWT Bearer token on protected endpoints, re-verifies user status,
// and injects the authenticated user into gin.Context.
func RequireAuth(jwtSecret string, repo repository.AuthRepository) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader(HeaderAuthorization)
		if authHeader == "" || !strings.HasPrefix(authHeader, BearerPrefix) {
			response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
			c.Abort()
			return
		}

		rawToken := strings.TrimPrefix(authHeader, BearerPrefix)
		claims, err := token.VerifyAccessToken(jwtSecret, rawToken)
		if err != nil {
			if errors.Is(err, token.ErrTokenExpired) {
				response.Error(c, http.StatusUnauthorized, string(autherrors.SESSION_EXPIRED), autherrors.MsgFor(autherrors.SESSION_EXPIRED))
			} else {
				response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
			}
			c.Abort()
			return
		}

		// ponytail: per-request DB status check; ceiling: N+1 DB query at scale.
		// Upgrade path: short-lived status cache (TTL=60s) per user_id when traffic justifies it.
		user, err := repo.FindUserByID(c.Request.Context(), claims.Subject)
		if err != nil {
			response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
			c.Abort()
			return
		}

		if user.Status == model.UserStatusDisabled || user.Status == model.UserStatusDeleted {
			response.Error(c, http.StatusForbidden, string(autherrors.ACCOUNT_DISABLED), autherrors.MsgFor(autherrors.ACCOUNT_DISABLED))
			c.Abort()
			return
		}

		c.Set(ContextKeyUserID, user.ID)
		c.Set(ContextKeyUser, user)
		c.Next()
	}
}

// GetUserID retrieves the authenticated user's ID from gin.Context if present.
func GetUserID(c *gin.Context) (string, bool) {
	val, exists := c.Get(ContextKeyUserID)
	if !exists {
		return "", false
	}
	id, ok := val.(string)
	return id, ok
}
