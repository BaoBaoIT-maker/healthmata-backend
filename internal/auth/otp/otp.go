package otp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"math/big"
	"strings"
)

const (
	DefaultOTPLength = 6
	decimalBase      = 10
)

// OTPProvider defines the contract for OTP generation, hashing, and verification.
type OTPProvider interface {
	Generate(ctx context.Context) (string, error)
	Hash(code string) (string, error)
	Verify(code string, hashed string) bool
}

type defaultOTPProvider struct {
	length int
}

// NewDefaultOTPProvider constructs a cryptographically random numeric OTP provider backed by SHA-256 hashing.
func NewDefaultOTPProvider(length int) OTPProvider {
	if length <= 0 {
		length = DefaultOTPLength
	}
	return &defaultOTPProvider{length: length}
}

func (p *defaultOTPProvider) Generate(_ context.Context) (string, error) {
	buf := make([]byte, p.length)
	max := big.NewInt(decimalBase)
	for i := 0; i < p.length; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		buf[i] = '0' + byte(n.Int64())
	}
	return string(buf), nil
}

func (p *defaultOTPProvider) Hash(code string) (string, error) {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:]), nil
}

func (p *defaultOTPProvider) Verify(code string, hashed string) bool {
	if strings.TrimSpace(code) == "" || hashed == "" {
		return false
	}
	candidate, _ := p.Hash(code)
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(hashed)) == 1
}
