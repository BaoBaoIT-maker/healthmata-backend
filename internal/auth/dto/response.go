package dto

import (
	"github.com/gin-gonic/gin"

	autherrors "healthmata/internal/auth/errors"
)

// SuccessResponse defines the standard JSON envelope for successful API responses.
type SuccessResponse struct {
	Success bool   `json:"success"`
	Data    any    `json:"data"`
	Message string `json:"message"`
}

// ErrorDetail holds the error code and human-readable message for failed requests.
type ErrorDetail struct {
	Code    autherrors.ErrorCode `json:"code"`
	Message string               `json:"message"`
}

// ErrorResponse defines the standard JSON envelope for failed API responses.
type ErrorResponse struct {
	Success bool        `json:"success"`
	Error   ErrorDetail `json:"error"`
}

// SendSuccess writes a standardized success JSON response to the Gin context.
func SendSuccess(c *gin.Context, httpStatus int, message string, data any) {
	if message == "" {
		message = MessageSuccess
	}
	if data == nil {
		data = map[string]any{}
	}
	c.JSON(httpStatus, SuccessResponse{Success: true, Data: data, Message: message})
}

// SendError writes a standardized error JSON response using the HTTP status mapped from code.
func SendError(c *gin.Context, code autherrors.ErrorCode, message string) {
	c.JSON(code.HTTPStatus(), ErrorResponse{
		Success: false,
		Error:   ErrorDetail{Code: code, Message: message},
	})
}
