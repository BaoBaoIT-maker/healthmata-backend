package middleware

import (
	"container/list"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

const (
	HeaderRetryAfter        = "Retry-After"
	DefaultRateErrorCode    = "RATE_LIMITED"
	DefaultRateErrorMessage = "Too many requests. Please wait before trying again."
	FallbackClientKey       = "unknown"
	DefaultMaxBucketsCap    = 20000
	UserKeyPrefix           = "uid:"
	IPKeyPrefix             = "ip:"
)

// RateLimitPolicy defines a bounded in-memory rate-limit bucket configuration.
type RateLimitPolicy struct {
	Name         string
	MaxRequests  int
	Window       time.Duration
	MaxEntries   int
	KeyFunc      func(*gin.Context) string
	ErrorCode    string
	ErrorMessage string
}

type rateEntry struct {
	key       string
	count     int
	resetTime time.Time
}

type lruRateStore struct {
	mu         sync.Mutex
	maxEntries int
	window     time.Duration
	entries    map[string]*list.Element
	order      *list.List
}

func newLRURateStore(maxEntries int, window time.Duration) *lruRateStore {
	if maxEntries <= 0 {
		maxEntries = DefaultMaxBucketsCap
	}
	return &lruRateStore{
		maxEntries: maxEntries,
		window:     window,
		entries:    make(map[string]*list.Element),
		order:      list.New(),
	}
}

func (s *lruRateStore) allow(key string, maxRequests int, now time.Time) (allowed bool, retryAfter time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if elem, exists := s.entries[key]; exists {
		entry := elem.Value.(*rateEntry)
		s.order.MoveToFront(elem)

		if !now.Before(entry.resetTime) {
			entry.count = 0
			entry.resetTime = now.Add(s.window)
		}

		entry.count++
		if entry.count > maxRequests {
			return false, entry.resetTime.Sub(now)
		}
		return true, 0
	}

	// Evict least-recently-used key in O(1) when bounded capacity is reached.
	if len(s.entries) >= s.maxEntries {
		if oldest := s.order.Back(); oldest != nil {
			oldEntry := oldest.Value.(*rateEntry)
			delete(s.entries, oldEntry.key)
			s.order.Remove(oldest)
		}
	}

	entry := &rateEntry{
		key:       key,
		count:     1,
		resetTime: now.Add(s.window),
	}
	elem := s.order.PushFront(entry)
	s.entries[key] = elem

	return entry.count <= maxRequests, 0
}

// KeyByClientIP extracts the normalized client IP as the rate-limit key.
func KeyByClientIP(c *gin.Context) string {
	ip := c.ClientIP()
	if ip == "" {
		return IPKeyPrefix + FallbackClientKey
	}
	return IPKeyPrefix + ip
}

// KeyByContextKeyOrIP extracts an authenticated identity key (e.g. userID) from gin.Context,
// falling back to client IP if absent. Prevents blocking shared NAT/CGNAT users on protected endpoints.
func KeyByContextKeyOrIP(contextKey string) func(*gin.Context) string {
	return func(c *gin.Context) string {
		if id := c.GetString(contextKey); id != "" {
			return UserKeyPrefix + id
		}
		return KeyByClientIP(c)
	}
}

// RateLimit enforces a per-bucket bounded-memory fixed-window rate limit using O(1) LRU eviction.
// ponytail: single-instance in-memory LRU fixed-window store; ceiling: state resets on restart and is not shared across replicas.
// Upgrade path: replace lruRateStore with Redis INCR+EXPIRE when horizontally scaling multiple instances.
func RateLimit(policy RateLimitPolicy) gin.HandlerFunc {
	if policy.MaxRequests <= 0 || policy.Window <= 0 {
		return func(c *gin.Context) { c.Next() }
	}

	keyFn := policy.KeyFunc
	if keyFn == nil {
		keyFn = KeyByClientIP
	}
	errCode := policy.ErrorCode
	if errCode == "" {
		errCode = DefaultRateErrorCode
	}
	errMsg := policy.ErrorMessage
	if errMsg == "" {
		errMsg = DefaultRateErrorMessage
	}

	store := newLRURateStore(policy.MaxEntries, policy.Window)

	return func(c *gin.Context) {
		key := policy.Name + ":" + keyFn(c)
		allowed, remaining := store.allow(key, policy.MaxRequests, time.Now())
		if !allowed {
			retrySeconds := int(math.Ceil(remaining.Seconds()))
			if retrySeconds <= 0 {
				retrySeconds = 1
			}
			c.Header(HeaderRetryAfter, strconv.Itoa(retrySeconds))
			response.Error(c, http.StatusTooManyRequests, errCode, errMsg)
			c.Abort()
			return
		}

		c.Next()
	}
}
