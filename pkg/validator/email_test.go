package validator

import (
	"strings"
	"testing"
)

func TestValidateEmail(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"minh@gmail.com", "minh@gmail.com"},
		{"  Minh.Nguyen+care@FPT.edu.vn  ", "minh.nguyen+care@fpt.edu.vn"},
		{"a@b.io", "a@b.io"},
		{"user_1-2@sub.company.co.uk", "user_1-2@sub.company.co.uk"},
	}
	for _, tc := range valid {
		got, err := ValidateEmail(tc.in)
		if err != nil {
			t.Errorf("ValidateEmail(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("ValidateEmail(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"Minh <minh@example.com>",
		"<minh@example.com>",
		"minh@localhost",
		"minh@",
		"@example.com",
		"minh@.com",
		"minh@example.com.",
		"minh@example..com",
		"minh@example.c",
		"minh nguyen@example.com",
		"minh\n@example.com",
		strings.Repeat("a", MaxEmailLocalBytes+1) + "@example.com",
		strings.Repeat("a", 50) + "@" + strings.Repeat("b", 205) + ".com",
	}
	for _, in := range invalid {
		if got, err := ValidateEmail(in); err == nil {
			t.Errorf("ValidateEmail(%q) = %q, want error", in, got)
		}
	}
}

func TestHasControlChars(t *testing.T) {
	if HasControlChars("Nguyen Van Minh") {
		t.Fatal("expected clean Vietnamese name to pass")
	}
	for _, s := range []string{"a\nb", "a\rb", "a\tb", "a\x00b", "a\x7fb"} {
		if !HasControlChars(s) {
			t.Errorf("expected control char detected in %q", s)
		}
	}
}
