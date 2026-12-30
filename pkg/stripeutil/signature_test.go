package stripeutil

import (
	"errors"
	"testing"
	"time"
)

func TestVerifySignature(t *testing.T) {
	secret := "whsec_test_secret"
	payload := []byte(`{"id":"evt_123","type":"payment_intent.succeeded"}`)
	now := time.Unix(1700000000, 0).UTC()

	t.Run("valid signature within tolerance", func(t *testing.T) {
		hdr := SignPayload(payload, secret, now.Add(-2*time.Minute))
		if err := VerifySignature(payload, hdr, secret, now, DefaultWebhookTolerance); err != nil {
			t.Fatalf("expected valid signature, got %v", err)
		}
	})

	t.Run("multiple v1 entries succeeds if any matches", func(t *testing.T) {
		hdr := "t=1700000000,v1=deadbeef," + SignPayload(payload, secret, now)[len("t=1700000000,"):]
		if err := VerifySignature(payload, hdr, secret, now, DefaultWebhookTolerance); err != nil {
			t.Fatalf("expected valid signature with rotated v1, got %v", err)
		}
	})

	t.Run("rejects wrong secret or tampered body", func(t *testing.T) {
		hdr := SignPayload(payload, secret, now)
		if err := VerifySignature(payload, hdr, "whsec_wrong", now, DefaultWebhookTolerance); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature, got %v", err)
		}
		if err := VerifySignature([]byte(`{"tampered":true}`), hdr, secret, now, DefaultWebhookTolerance); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature for tampered body, got %v", err)
		}
	})

	t.Run("rejects expired timestamp older than 5 minutes", func(t *testing.T) {
		hdr := SignPayload(payload, secret, now.Add(-DefaultWebhookTolerance-time.Second))
		if err := VerifySignature(payload, hdr, secret, now, DefaultWebhookTolerance); !errors.Is(err, ErrTimestampExpired) {
			t.Fatalf("expected ErrTimestampExpired, got %v", err)
		}
	})

	t.Run("rejects future timestamp beyond 5 minutes", func(t *testing.T) {
		hdr := SignPayload(payload, secret, now.Add(DefaultWebhookTolerance+time.Second))
		if err := VerifySignature(payload, hdr, secret, now, DefaultWebhookTolerance); !errors.Is(err, ErrTimestampExpired) {
			t.Fatalf("expected ErrTimestampExpired, got %v", err)
		}
	})

	t.Run("rejects missing header or secret", func(t *testing.T) {
		if err := VerifySignature(payload, "", secret, now, DefaultWebhookTolerance); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature, got %v", err)
		}
		hdr := SignPayload(payload, secret, now)
		if err := VerifySignature(payload, hdr, "", now, DefaultWebhookTolerance); !errors.Is(err, ErrInvalidSignature) {
			t.Fatalf("expected ErrInvalidSignature, got %v", err)
		}
	})
}
