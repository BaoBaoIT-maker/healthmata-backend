package middleware

import (
	"github.com/gin-gonic/gin"

	autherrors "healthmata/internal/auth/errors"
	"healthmata/pkg/response"
)

const MessageUnauthorized = "UNAUTHORIZED"

// RequireAuth is a placeholder JWT guard. It fails closed: every request is rejected
// until real token verification is implemented, so it can never silently let traffic through.
func RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		code := autherrors.AUTH_UNAUTHORIZED
		response.Error(c, code.HTTPStatus(), string(code), MessageUnauthorized)
		c.Abort()
	}
}
