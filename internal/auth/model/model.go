package model

import "time"

// AuthIdentity is a placeholder entity for user authentication records.
// Fields are extended in later tasks (Register, Login, Social Login...).
type AuthIdentity struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
