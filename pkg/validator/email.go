package validator

import (
	"errors"
	"net/mail"
	"strings"
)

const (
	// MaxEmailBytes aligns with RFC 5321 / PostgreSQL VARCHAR(255) column limits.
	MaxEmailBytes = 255
	// MaxEmailLocalBytes aligns with RFC 5321 local-part ceiling (before '@').
	MaxEmailLocalBytes = 64
	// MinDomainTLDBytes requires a real TLD segment (e.g. ".vn", ".com", ".io").
	MinDomainTLDBytes = 2
)

var (
	// ErrInvalidEmail indicates the supplied string is not a valid bare email address.
	ErrInvalidEmail = errors.New("invalid email address")
)

// NormalizeEmail trims surrounding whitespace and lowercases an email address for canonical matching.
func NormalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// HasControlChars reports whether s contains ASCII control characters (including CR, LF, NUL, DEL).
func HasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// ValidateEmail normalizes and validates a bare email address suitable for persistence and matching.
// Rejects RFC 5322 display names ("Name <a@b.com>"), control/whitespace chars, domainless hosts
// ("user@localhost"), malformed dot sequences, and oversized addresses.
func ValidateEmail(raw string) (string, error) {
	normalized := NormalizeEmail(raw)
	if normalized == "" || len(normalized) > MaxEmailBytes {
		return "", ErrInvalidEmail
	}
	for i := 0; i < len(normalized); i++ {
		if normalized[i] <= 0x20 || normalized[i] == 0x7f {
			return "", ErrInvalidEmail
		}
	}
	addr, err := mail.ParseAddress(normalized)
	if err != nil || addr.Address != normalized {
		return "", ErrInvalidEmail
	}
	at := strings.LastIndexByte(normalized, '@')
	if at <= 0 || at >= len(normalized)-1 {
		return "", ErrInvalidEmail
	}
	local := normalized[:at]
	domain := normalized[at+1:]
	if len(local) > MaxEmailLocalBytes {
		return "", ErrInvalidEmail
	}
	if !strings.ContainsRune(domain, '.') || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", ErrInvalidEmail
	}
	lastDot := strings.LastIndexByte(domain, '.')
	if len(domain)-lastDot-1 < MinDomainTLDBytes {
		return "", ErrInvalidEmail
	}
	return normalized, nil
}
