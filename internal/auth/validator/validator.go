package validator

import (
	"errors"
	"net/mail"
	"unicode"
	"unicode/utf8"
)

const (
	// MinPasswordRunes and MaxPasswordBytes enforce modern strength while respecting bcrypt's 72-byte ceiling.
	MinPasswordRunes = 8
	MaxPasswordBytes = 72
	MaxEmailBytes    = 255
	MaxFullNameRunes = 255
)

var (
	ErrWeakPassword    = errors.New("password does not meet complexity requirements")
	ErrInvalidEmail    = errors.New("invalid email address")
	ErrFullNameTooLong = errors.New("full_name exceeds maximum length")
)

// ValidateEmail ensures normalizedEmail is a bare RFC email address without display names or angle brackets.
func ValidateEmail(normalizedEmail string) error {
	if normalizedEmail == "" || len(normalizedEmail) > MaxEmailBytes {
		return ErrInvalidEmail
	}
	addr, err := mail.ParseAddress(normalizedEmail)
	if err != nil || addr.Address != normalizedEmail {
		return ErrInvalidEmail
	}
	return nil
}

// ValidateFullName ensures optional full_name fits the VARCHAR(255) column constraint.
func ValidateFullName(trimmedName string) error {
	if utf8.RuneCountInString(trimmedName) > MaxFullNameRunes {
		return ErrFullNameTooLong
	}
	return nil
}

// ValidatePassword checks AUTH-02 strength rules: 8-72 chars with uppercase, lowercase, digit, and special character.
func ValidatePassword(password string) error {
	if utf8.RuneCountInString(password) < MinPasswordRunes || len(password) > MaxPasswordBytes {
		return ErrWeakPassword
	}

	var hasUpper, hasLower, hasDigit, hasSpecial bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			hasSpecial = true
		}
	}

	if !hasUpper || !hasLower || !hasDigit || !hasSpecial {
		return ErrWeakPassword
	}
	return nil
}
