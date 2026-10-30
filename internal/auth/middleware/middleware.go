package middleware

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/token"
	"healthmata/pkg/response"
)

const (
	HeaderRetryAfter    = "Retry-After"
	HeaderAuthorization = "Authorization"
	BearerPrefix        = "Bearer "

	ContextKeyUserID = "userID"
	ContextKeyUser   = "user"
)

type clientLimiter struct {
	mu        sync.Mutex
	count     int
	resetTime time.Time
}

// RateLimitMiddleware protects endpoints against brute-force attacks and enumeration.
// ponytail: in-memory sliding window rate limiter; ceiling: single-instance only.
// Upgrade path: replace store with Redis INCR+EXPIRE when multi-instance deployed (scope: AUTH-08).
func RateLimitMiddleware(maxRequests int, window time.Duration) gin.HandlerFunc {
	var clients sync.Map

	// Periodic cleanup of stale IP entries every 5 minutes to avoid memory leaks
	ticker := time.NewTicker(5 * time.Minute)
	go func() {
		for range ticker.C {
			now := time.Now()
			clients.Range(func(key, value any) bool {
				limiter, ok := value.(*clientLimiter)
				if ok {
					limiter.mu.Lock()
					expired := now.After(limiter.resetTime)
					limiter.mu.Unlock()
					if expired {
						clients.Delete(key)
					}
				}
				return true
			})
		}
	}()

	return func(c *gin.Context) {
		clientIP := c.ClientIP()
		if clientIP == "" {
			clientIP = "unknown"
		}

		val, _ := clients.LoadOrStore(clientIP, &clientLimiter{
			resetTime: time.Now().Add(window),
		})
		limiter := val.(*clientLimiter)

		limiter.mu.Lock()
		now := time.Now()
		if now.After(limiter.resetTime) {
			limiter.count = 0
			limiter.resetTime = now.Add(window)
		}

		limiter.count++
		currentCount := limiter.count
		remainingTime := time.Until(limiter.resetTime)
		limiter.mu.Unlock()

		if currentCount > maxRequests {
			retrySeconds := int(remainingTime.Seconds())
			if retrySeconds <= 0 {
				retrySeconds = 1
			}
			c.Header(HeaderRetryAfter, strconv.Itoa(retrySeconds))
			response.Error(c, http.StatusTooManyRequests, string(autherrors.RATE_LIMITED), autherrors.MsgFor(autherrors.RATE_LIMITED))
			c.Abort()
			return
		}

		c.Next()
	}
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
