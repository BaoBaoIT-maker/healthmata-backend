package stripeutil

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DefaultWebhookTolerance matches Stripe's recommended 5-minute replay-attack window.
const DefaultWebhookTolerance = 5 * time.Minute

var (
	// ErrInvalidSignature indicates a missing, malformed, or mismatched Stripe-Signature header.
	ErrInvalidSignature = errors.New("invalid stripe webhook signature")
	// ErrTimestampExpired indicates the webhook timestamp fell outside the allowed tolerance window.
	ErrTimestampExpired = errors.New("stripe webhook timestamp outside tolerance")
)

// SignPayload builds a Stripe-Signature header ("t=<unix>,v1=<hex>") for deterministic tests.
func SignPayload(payload []byte, secret string, ts time.Time) string {
	tStr := strconv.FormatInt(ts.UTC().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(tStr))
	mac.Write([]byte("."))
	mac.Write(payload)
	return fmt.Sprintf("t=%s,v1=%s", tStr, hex.EncodeToString(mac.Sum(nil)))
}

// VerifySignature validates a Stripe-Signature header using HMAC-SHA256 and enforces a replay-attack window.
// When tolerance <= 0, DefaultWebhookTolerance is used.
func VerifySignature(payload []byte, sigHeader, secret string, now time.Time, tolerance time.Duration) error {
	header := strings.TrimSpace(sigHeader)
	sec := strings.TrimSpace(secret)
	if header == "" || sec == "" {
		return ErrInvalidSignature
	}
	if tolerance <= 0 {
		tolerance = DefaultWebhookTolerance
	}

	var (
		tsStr string
		v1s   []string
	)
	for _, part := range strings.Split(header, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			tsStr = strings.TrimSpace(kv[1])
		case "v1":
			if sig := strings.ToLower(strings.TrimSpace(kv[1])); sig != "" {
				v1s = append(v1s, sig)
			}
		}
	}
	if tsStr == "" || len(v1s) == 0 {
		return ErrInvalidSignature
	}
	tsUnix, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return ErrInvalidSignature
	}

	diff := now.UTC().Unix() - tsUnix
	if diff < 0 {
		diff = -diff
	}
	if diff > int64(tolerance.Seconds()) {
		return ErrTimestampExpired
	}

	mac := hmac.New(sha256.New, []byte(sec))
	mac.Write([]byte(tsStr))
	mac.Write([]byte("."))
	mac.Write(payload)
	expected := []byte(hex.EncodeToString(mac.Sum(nil)))

	for _, candidate := range v1s {
		if hmac.Equal([]byte(candidate), expected) {
			return nil
		}
	}
	return ErrInvalidSignature
}
