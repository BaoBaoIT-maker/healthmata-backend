package middleware

import (
	"crypto/rand"
	"fmt"

	"github.com/gin-gonic/gin"
)

const (
	HeaderCorrelationID  = "X-Correlation-ID"
	HeaderRequestID      = "X-Request-ID"
	ContextCorrelationID = "correlation_id"
)

// CorrelationID ensures every incoming request has a unique correlation ID for end-to-end tracing.
// It reads from X-Correlation-ID (or X-Request-ID), generates a new UUID v4 if absent,
// sets it in the Gin context, and echoes it in the response header.
func CorrelationID() gin.HandlerFunc {
	return func(c *gin.Context) {
		corrID := c.GetHeader(HeaderCorrelationID)
		if corrID == "" {
			corrID = c.GetHeader(HeaderRequestID)
		}
		if corrID == "" {
			corrID = newUUIDv4()
		}

		c.Set(ContextCorrelationID, corrID)
		c.Writer.Header().Set(HeaderCorrelationID, corrID)

		c.Next()
	}
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40 // Version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
