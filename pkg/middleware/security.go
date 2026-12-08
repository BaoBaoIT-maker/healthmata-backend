package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"healthmata/pkg/response"
)

const (
	HeaderXContentTypeOptions = "X-Content-Type-Options"
	HeaderXFrameOptions       = "X-Frame-Options"
	HeaderReferrerPolicy      = "Referrer-Policy"
	HeaderCacheControl        = "Cache-Control"
	HeaderContentSecurity     = "Content-Security-Policy"
	HeaderStrictTransport     = "Strict-Transport-Security"

	ValNoSniff      = "nosniff"
	ValFrameDeny    = "DENY"
	ValNoReferrer   = "no-referrer"
	ValNoStore      = "no-store"
	ValStrictJSONCP = "default-src 'none'; frame-ancestors 'none'"
	ValHSTS         = "max-age=31536000; includeSubDomains"

	ErrCodePayloadTooLarge = "PAYLOAD_TOO_LARGE"
	MsgPayloadTooLarge     = "Request payload exceeds the maximum allowed size."
)

// SecurityHeaders attaches defensive HTTP response headers for a JSON healthcare API.
// enableHSTS should only be true behind HTTPS (e.g. gin.ReleaseMode).
func SecurityHeaders(enableHSTS bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set(HeaderXContentTypeOptions, ValNoSniff)
		h.Set(HeaderXFrameOptions, ValFrameDeny)
		h.Set(HeaderReferrerPolicy, ValNoReferrer)
		h.Set(HeaderCacheControl, ValNoStore)
		h.Set(HeaderContentSecurity, ValStrictJSONCP)
		if enableHSTS {
			h.Set(HeaderStrictTransport, ValHSTS)
		}

		c.Next()
	}
}

// MaxBodySize rejects requests exceeding maxBytes upfront (413) and bounds streaming reads via http.MaxBytesReader.
func MaxBodySize(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if maxBytes <= 0 {
			c.Next()
			return
		}

		if c.Request.ContentLength > maxBytes {
			response.Error(c, http.StatusRequestEntityTooLarge, ErrCodePayloadTooLarge, MsgPayloadTooLarge)
			c.Abort()
			return
		}

		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		}

		c.Next()
	}
}

// NonNilHandlers filters out nil middleware entries while preserving handler execution order.
func NonNilHandlers(handlers ...gin.HandlerFunc) []gin.HandlerFunc {
	out := make([]gin.HandlerFunc, 0, len(handlers))
	for _, h := range handlers {
		if h != nil {
			out = append(out, h)
		}
	}
	return out
}
