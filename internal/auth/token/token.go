package token

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInvalidToken = errors.New("invalid token")
	ErrTokenExpired = errors.New("token expired")
)

const (
	ExpectedAlgorithm = "HS256"
	ExpectedTokenType = "JWT"
	TokenIssuer       = "healmata"
)

// Header represents a standard JWT header.
type Header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

// Claims represents the standard and custom claims contained in a HealthMata JWT.
type Claims struct {
	Subject   string `json:"sub"`
	Email     string `json:"email"`
	Status    string `json:"status"`
	Issuer    string `json:"iss"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// IssueAccessToken creates a signed HS256 JWT access token using the Go standard library.
func IssueAccessToken(secret, userID, email, status string, expiry time.Duration) (string, error) {
	if strings.TrimSpace(secret) == "" || strings.TrimSpace(userID) == "" {
		return "", ErrInvalidToken
	}

	header := Header{
		Alg: ExpectedAlgorithm,
		Typ: ExpectedTokenType,
	}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	headerB64 := base64.RawURLEncoding.EncodeToString(headerJSON)

	now := time.Now().UTC()
	claims := Claims{
		Subject:   userID,
		Email:     email,
		Status:    status,
		Issuer:    TokenIssuer,
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(expiry).Unix(),
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(claimsJSON)

	signingInput := headerB64 + "." + payloadB64
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	signature := mac.Sum(nil)
	sigB64 := base64.RawURLEncoding.EncodeToString(signature)

	return signingInput + "." + sigB64, nil
}

// VerifyAccessToken verifies an HS256 JWT's signature, algorithm, and expiration.
// Fail-closed against "alg: none" and algorithm confusion attacks.
func VerifyAccessToken(secret, tokenStr string) (*Claims, error) {
	if strings.TrimSpace(secret) == "" || strings.TrimSpace(tokenStr) == "" {
		return nil, ErrInvalidToken
	}

	parts := strings.Split(tokenStr, ".")
	if len(parts) != 3 {
		return nil, ErrInvalidToken
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalidToken
	}

	var header Header
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, ErrInvalidToken
	}

	// Strictly enforce HS256 — reject "none", "RS256", or any alternative algorithm
	if header.Alg != ExpectedAlgorithm || header.Typ != ExpectedTokenType {
		return nil, ErrInvalidToken
	}

	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	expectedSig := mac.Sum(nil)

	actualSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, ErrInvalidToken
	}

	// Constant-time signature comparison to defeat timing attacks
	if !hmac.Equal(expectedSig, actualSig) {
		return nil, ErrInvalidToken
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}

	var claims Claims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, ErrInvalidToken
	}

	if claims.ExpiresAt < time.Now().UTC().Unix() {
		return nil, ErrTokenExpired
	}

	if strings.TrimSpace(claims.Subject) == "" {
		return nil, ErrInvalidToken
	}

	return &claims, nil
}

// GenerateRefreshToken generates a cryptographically secure random refresh token and returns
// both the raw token (sent to client) and its SHA-256 hash (stored in database).
func GenerateRefreshToken() (string, string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", "", err
	}
	rawToken := hex.EncodeToString(bytes)
	tokenHash := HashRefreshToken(rawToken)
	return rawToken, tokenHash, nil
}

// HashRefreshToken calculates the SHA-256 hash of a raw refresh token.
func HashRefreshToken(rawToken string) string {
	hash := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(hash[:])
}

// NewUUID generates an RFC 4122 Version 4 UUID using standard crypto/rand.
func NewUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant RFC 4122
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
