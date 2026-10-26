package otp

import "context"

// OTPProvider defines the contract for OTP generation, hashing, and verification.
type OTPProvider interface {
	Generate(ctx context.Context) (string, error)
	Hash(code string) (string, error)
	Verify(code string, hashed string) bool
}
