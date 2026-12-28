package pagination

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

func TestTimeUUIDCursor_RoundTrip(t *testing.T) {
	origTime := time.Date(2026, 12, 28, 7, 15, 30, 123456789, time.FixedZone("ICT", 7*3600))
	origID := "123e4567-e89b-42d3-a456-426614174000"

	encoded := EncodeTimeUUIDCursor(origTime, origID)
	gotTime, gotID, err := DecodeTimeUUIDCursor(encoded)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !gotTime.Equal(origTime.UTC()) {
		t.Fatalf("time mismatch: got %v, want %v", gotTime, origTime.UTC())
	}
	if gotID != origID {
		t.Fatalf("id mismatch: got %q, want %q", gotID, origID)
	}
}

func TestDecodeTimeUUIDCursor_InvalidInputs(t *testing.T) {
	cases := []struct {
		name   string
		cursor string
	}{
		{"malformed base64", "%%%not-base64%%%"},
		{"missing separator", base64.RawURLEncoding.EncodeToString([]byte("no-pipe-here"))},
		{"bad timestamp", base64.RawURLEncoding.EncodeToString([]byte("not-a-time|123e4567-e89b-42d3-a456-426614174000"))},
		{"non-uuid id", base64.RawURLEncoding.EncodeToString([]byte("2026-12-28T00:00:00Z|not-a-uuid"))},
		{"empty string", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := DecodeTimeUUIDCursor(tc.cursor); !errors.Is(err, ErrInvalidCursor) {
				t.Fatalf("expected ErrInvalidCursor for %q, got %v", tc.name, err)
			}
		})
	}
}
