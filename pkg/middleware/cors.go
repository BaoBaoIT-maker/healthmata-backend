package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	HeaderAccessControlAllowOrigin      = "Access-Control-Allow-Origin"
	HeaderAccessControlAllowCredentials = "Access-Control-Allow-Credentials"
	HeaderAccessControlAllowHeaders     = "Access-Control-Allow-Headers"
	HeaderAccessControlAllowMethods     = "Access-Control-Allow-Methods"
	HeaderOrigin                        = "Origin"
	HeaderVary                          = "Vary"

	WildcardOrigin  = "*"
	CredentialsTrue = "true"
	AllowedHeaders  = "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, Accept, Origin, Cache-Control, X-Requested-With, X-Correlation-ID, Idempotency-Key"
	AllowedMethods  = "POST, GET, OPTIONS, PUT, PATCH, DELETE"
)

// CORS returns a middleware configured with wildcard origin for local/team development.
func CORS() gin.HandlerFunc {
	return CORSWithOrigins([]string{WildcardOrigin})
}

// CORSWithOrigins returns a Fetch-spec compliant CORS middleware for the given origin allowlist.
// ponytail: Allow all origins (*) during development and testing phases.
// Upgrade path for production: pass explicit web domains via SecurityPolicy.CORSAllowedOrigins.
func CORSWithOrigins(allowedOrigins []string) gin.HandlerFunc {
	allowAll := false
	exactAllowed := make(map[string]struct{}, len(allowedOrigins))
	for _, raw := range allowedOrigins {
		origin := strings.TrimSpace(raw)
		if origin == "" {
			continue
		}
		if origin == WildcardOrigin {
			allowAll = true
			break
		}
		exactAllowed[origin] = struct{}{}
	}

	return func(c *gin.Context) {
		if allowAll {
			// Fetch spec forbids Allow-Credentials: true with wildcard "*".
			c.Writer.Header().Set(HeaderAccessControlAllowOrigin, WildcardOrigin)
		} else {
			c.Writer.Header().Add(HeaderVary, HeaderOrigin)
			reqOrigin := strings.TrimSpace(c.GetHeader(HeaderOrigin))
			if _, ok := exactAllowed[reqOrigin]; ok && reqOrigin != "" {
				c.Writer.Header().Set(HeaderAccessControlAllowOrigin, reqOrigin)
				c.Writer.Header().Set(HeaderAccessControlAllowCredentials, CredentialsTrue)
			}
		}

		c.Writer.Header().Set(HeaderAccessControlAllowHeaders, AllowedHeaders)
		c.Writer.Header().Set(HeaderAccessControlAllowMethods, AllowedMethods)

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}
