package response

import (
	"github.com/gin-gonic/gin"
)

const (
	DefaultMessageSuccess = "SUCCESS"
)

// SuccessResponse defines the standard JSON envelope for successful API responses across all modules.
type SuccessResponse struct {
	Success bool   `json:"success"`
	Data    any    `json:"data"`
	Message string `json:"message"`
}

// ErrorDetail holds the normalized error code and human-readable message for failed requests.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse defines the standard JSON envelope for failed API responses across all modules.
type ErrorResponse struct {
	Success bool        `json:"success"`
	Error   ErrorDetail `json:"error"`
}

// Success writes a standardized success JSON response to the Gin context.
func Success(c *gin.Context, httpStatus int, message string, data any) {
	if message == "" {
		message = DefaultMessageSuccess
	}
	if data == nil {
		data = map[string]any{}
	}
	c.JSON(httpStatus, SuccessResponse{
		Success: true,
		Data:    data,
		Message: message,
	})
}

// Error writes a standardized error JSON response to the Gin context.
func Error(c *gin.Context, httpStatus int, code string, message string) {
	c.JSON(httpStatus, ErrorResponse{
		Success: false,
		Error: ErrorDetail{
			Code:    code,
			Message: message,
		},
	})
}
