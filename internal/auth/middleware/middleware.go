package middleware

import (
	"github.com/gin-gonic/gin"

	"healthmata/internal/auth/dto"
	autherrors "healthmata/internal/auth/errors"
)

const MessageUnauthorized = "UNAUTHORIZED"

// RequireAuth is a placeholder JWT guard. It fails closed: every request is rejected
// until real token verification is implemented, so it can never silently let traffic through.
func RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		dto.SendError(c, autherrors.AUTH_UNAUTHORIZED, MessageUnauthorized)
		c.Abort()
	}
}
