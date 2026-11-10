package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const (
	HeaderAccessControlAllowOrigin      = "Access-Control-Allow-Origin"
	HeaderAccessControlAllowCredentials = "Access-Control-Allow-Credentials"
	HeaderAccessControlAllowHeaders     = "Access-Control-Allow-Headers"
	HeaderAccessControlAllowMethods     = "Access-Control-Allow-Methods"

	WildcardOrigin  = "*"
	CredentialsTrue = "true"
	AllowedHeaders  = "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, Accept, Origin, Cache-Control, X-Requested-With, X-Correlation-ID, Idempotency-Key"
	AllowedMethods  = "POST, GET, OPTIONS, PUT, PATCH, DELETE"
)

// CORS returns a middleware that handles Cross-Origin Resource Sharing.
// ponytail: Allow all origins (*) during development and testing phases.
// Upgrade path for production: restrict Access-Control-Allow-Origin to whitelisted domains from config.
func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Set(HeaderAccessControlAllowOrigin, WildcardOrigin)
		c.Writer.Header().Set(HeaderAccessControlAllowCredentials, CredentialsTrue)
		c.Writer.Header().Set(HeaderAccessControlAllowHeaders, AllowedHeaders)
		c.Writer.Header().Set(HeaderAccessControlAllowMethods, AllowedMethods)

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}
