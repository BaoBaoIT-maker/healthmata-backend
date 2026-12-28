package middleware

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	autherrors "healthmata/internal/auth/errors"
	"healthmata/internal/auth/model"
	"healthmata/internal/auth/repository"
	"healthmata/internal/auth/token"
	"healthmata/internal/config"
	pkgmiddleware "healthmata/pkg/middleware"
	"healthmata/pkg/response"
)

const (
	HeaderAuthorization = "Authorization"
	BearerPrefix        = "Bearer "

	ContextKeyUserID = "userID"
	ContextKeyUser   = "user"
)

type statusCacheEntry struct {
	user      *model.User
	expiresAt time.Time
}

// UserStatusCache is a bounded, thread-safe TTL cache for authenticated user status lookups.
// It eliminates redundant FindUserByID queries on every HTTP request while honoring short revocation latency.
// ponytail: in-memory per-instance cache; upgrade path is Redis pub/sub invalidation across horizontal replicas.
type UserStatusCache struct {
	mu         sync.RWMutex
	ttl        time.Duration
	maxEntries int
	nowFn      func() time.Time
	entries    map[string]statusCacheEntry
}

// NewUserStatusCache constructs a UserStatusCache with the given TTL and maximum entry count.
func NewUserStatusCache(ttl time.Duration, maxEntries int) *UserStatusCache {
	if ttl <= 0 {
		ttl = config.AuthStatusCacheTTL
	}
	if maxEntries <= 0 {
		maxEntries = config.AuthStatusCacheMaxEntries
	}
	return &UserStatusCache{
		ttl:        ttl,
		maxEntries: maxEntries,
		nowFn:      time.Now,
		entries:    make(map[string]statusCacheEntry),
	}
}

func (c *UserStatusCache) get(userID string) (*model.User, bool) {
	now := c.nowFn()
	c.mu.RLock()
	entry, ok := c.entries[userID]
	c.mu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		return nil, false
	}
	return entry.user, true
}

func (c *UserStatusCache) set(userID string, user *model.User) {
	if user == nil {
		return
	}
	now := c.nowFn()
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.entries) >= c.maxEntries {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
				continue
			}
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if len(c.entries) >= c.maxEntries && oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[userID] = statusCacheEntry{
		user:      user,
		expiresAt: now.Add(c.ttl),
	}
}

// Invalidate removes a user's cached status immediately (e.g. after disable/delete/logout-all).
func (c *UserStatusCache) Invalidate(userID string) {
	c.mu.Lock()
	delete(c.entries, userID)
	c.mu.Unlock()
}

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

// RequireAuth validates the JWT Bearer token on protected endpoints, re-verifies user status
// through a default bounded TTL cache, and injects the authenticated user into gin.Context.
func RequireAuth(jwtSecret string, repo repository.AuthRepository) gin.HandlerFunc {
	return RequireAuthWithCache(jwtSecret, repo, NewUserStatusCache(config.AuthStatusCacheTTL, config.AuthStatusCacheMaxEntries))
}

// RequireAuthWithCache validates the JWT Bearer token and verifies user status using the provided cache.
func RequireAuthWithCache(jwtSecret string, repo repository.AuthRepository, cache *UserStatusCache) gin.HandlerFunc {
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

		var user *model.User
		if cache != nil {
			if cached, ok := cache.get(claims.Subject); ok {
				user = cached
			}
		}
		if user == nil {
			var lookupErr error
			user, lookupErr = repo.FindUserByID(c.Request.Context(), claims.Subject)
			if lookupErr != nil {
				response.Error(c, http.StatusUnauthorized, string(autherrors.AUTH_UNAUTHORIZED), autherrors.MsgFor(autherrors.AUTH_UNAUTHORIZED))
				c.Abort()
				return
			}
			if cache != nil && user.Status == model.UserStatusActive && user.FirstSetupCompleted && user.EmailVerifiedAt != nil {
				cache.set(claims.Subject, user)
			}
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
