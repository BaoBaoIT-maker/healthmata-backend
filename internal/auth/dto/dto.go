package dto

const (
	MessageSuccess  = "SUCCESS"
	MessageHealthOK = "AUTH_HEALTH_OK"
	StatusOK        = "ok"
)

// HealthResponse represents the payload returned by GET /auth/health.
type HealthResponse struct {
	Status string `json:"status"`
}

// PlaceholderRequest is a placeholder DTO for upcoming auth requests.
type PlaceholderRequest struct{}

// PlaceholderResponse is a placeholder DTO for upcoming auth responses.
type PlaceholderResponse struct{}
