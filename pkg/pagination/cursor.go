package pagination

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"healthmata/pkg/id"
)

const cursorSeparator = "|"

var ErrInvalidCursor = errors.New("invalid cursor")

// EncodeTimeUUIDCursor encodes a UTC timestamp and UUID into an opaque URL-safe keyset cursor.
func EncodeTimeUUIDCursor(t time.Time, uuidVal string) string {
	raw := fmt.Sprintf("%s%s%s", t.UTC().Format(time.RFC3339Nano), cursorSeparator, uuidVal)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeTimeUUIDCursor decodes an opaque keyset cursor back into a UTC timestamp and UUID.
func DecodeTimeUUIDCursor(cursor string) (*time.Time, string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return nil, "", fmt.Errorf("%w: malformed encoding", ErrInvalidCursor)
	}
	parts := strings.SplitN(string(decoded), cursorSeparator, 2)
	if len(parts) != 2 || !id.IsValidUUID(parts[1]) {
		return nil, "", fmt.Errorf("%w: invalid identifier", ErrInvalidCursor)
	}
	parsedTime, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return nil, "", fmt.Errorf("%w: invalid timestamp", ErrInvalidCursor)
	}
	t := parsedTime.UTC()
	return &t, parts[1], nil
}
