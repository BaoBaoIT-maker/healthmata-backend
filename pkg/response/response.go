package response

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	DefaultMessageSuccess = "SUCCESS"
	ContextCorrelationID  = "correlation_id"
	HeaderCorrelationID   = "X-Correlation-ID"
)

var knownValidationFields = []string{
	"reported_taken_at",
	"medication_name",
	"expected_version",
	"start_date",
	"end_date",
	"local_time",
	"timezone",
	"metric_type",
	"value_primary",
	"value_secondary",
	"recorded_for_at",
	"period_days",
	"unit",
	"reason",
	"note",
	"limit",
	"date",
	"cursor",
	"recipient_email",
	"recipient_name",
	"invite_code",
	"scopes",
	"title",
	"due_at",
	"invited_assignee_account_id",
	"to_account_id",
	"quiet_hours_start",
	"quiet_hours_end",
	"from_date",
	"to_date",
	"format",
	"scope",
	"profile_id",
	"password",
	"confirm_phrase",
	"tracking_code",
	"tracking_token",
	"offer_code",
	"offer_version",
	"channel",
	"receipt",
	"external_subscription_id",
	"external_tx_id",
	"subscription_id",
	"target_status",
	"beneficiary_profile_id",
	"template",
	"doctor_id",
	"patient_profile_id",
	"slot_start_at",
	"new_slot_start_at",
	"confirm_patient",
	"booking_id",
	"outcome",
}

// ExtractValidationFields scans a validation error message for canonical API field names
// so frontend forms can attach inline error messages without losing user input.
func ExtractValidationFields(code, errMsg string) map[string]string {
	if errMsg == "" {
		return nil
	}
	lower := strings.ToLower(errMsg)
	var fields map[string]string
	for _, f := range knownValidationFields {
		if strings.Contains(lower, f) {
			if fields == nil {
				fields = make(map[string]string, 2)
			}
			fields[f] = code
		}
	}
	return fields
}

// SuccessResponse defines the standard JSON envelope for successful API responses across all modules.
type SuccessResponse struct {
	Success bool   `json:"success"`
	Data    any    `json:"data"`
	Message string `json:"message"`
}

// ErrorDetail holds the normalized error code, message, correlation request_id, and optional field errors.
type ErrorDetail struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	RequestID string            `json:"request_id,omitempty"`
	Fields    map[string]string `json:"fields,omitempty"`
}

// ErrorResponse defines the standard JSON envelope for failed API responses across all modules.
type ErrorResponse struct {
	Success bool        `json:"success"`
	Error   ErrorDetail `json:"error"`
}

func resolveRequestID(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if reqID := c.GetString(ContextCorrelationID); reqID != "" {
		return reqID
	}
	if c.Request == nil {
		return ""
	}
	return c.GetHeader(HeaderCorrelationID)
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

// Error writes a standardized error JSON response to the Gin context, attaching request_id when present.
func Error(c *gin.Context, httpStatus int, code string, message string) {
	c.JSON(httpStatus, ErrorResponse{
		Success: false,
		Error: ErrorDetail{
			Code:      code,
			Message:   message,
			RequestID: resolveRequestID(c),
		},
	})
}

// ValidationError writes a standardized 422 error envelope with optional per-field error codes for frontend forms.
func ValidationError(c *gin.Context, code string, message string, fields map[string]string) {
	var cleanFields map[string]string
	if len(fields) > 0 {
		cleanFields = fields
	}
	c.JSON(http.StatusUnprocessableEntity, ErrorResponse{
		Success: false,
		Error: ErrorDetail{
			Code:      code,
			Message:   message,
			RequestID: resolveRequestID(c),
			Fields:    cleanFields,
		},
	})
}
