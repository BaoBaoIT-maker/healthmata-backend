package consultation

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"healthmata/internal/config"
)

// JoinTokenInput carries server-verified identity & room details for minting a short-lived room token.
type JoinTokenInput struct {
	RoomName    string
	Identity    string
	DisplayName string
	Role        string // PATIENT or DOCTOR
	NowUTC      time.Time
	TTL         time.Duration
}

// JoinTokenOutput is returned to the client to connect to the LiveKit Edge SFU or Sandbox simulator.
type JoinTokenOutput struct {
	Channel   string
	WSURL     string
	Token     string
	ExpiresAt time.Time
}

// RoomProvider abstracts 1-to-1 consultation video room token minting (Sandbox or LiveKit).
type RoomProvider interface {
	Channel() string
	IsSandbox() bool
	MintJoinToken(in JoinTokenInput) (*JoinTokenOutput, error)
}

// signHS256JWT mints a standard RFC 7519 HS256 JWT using pure Go stdlib (zero external dependencies).
func signHS256JWT(claims map[string]any, secret string) (string, error) {
	hdrJSON := []byte(`{"alg":"HS256","typ":"JWT"}`)
	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal room token claims: %w", err)
	}
	headerEnc := base64.RawURLEncoding.EncodeToString(hdrJSON)
	payloadEnc := base64.RawURLEncoding.EncodeToString(payloadJSON)
	signingInput := headerEnc + "." + payloadEnc

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	sigEnc := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sigEnc, nil
}

// buildLiveKitClaims constructs the official LiveKit AccessToken claims payload.
func buildLiveKitClaims(apiKey string, in JoinTokenInput, expiresAt time.Time) map[string]any {
	return map[string]any{
		"iss":  apiKey,
		"sub":  in.Identity,
		"name": in.DisplayName,
		"nbf":  in.NowUTC.UTC().Unix(),
		"exp":  expiresAt.UTC().Unix(),
		"metadata": fmt.Sprintf(`{"role":"%s"}`, in.Role),
		"video": map[string]any{
			"roomJoin":       true,
			"room":           in.RoomName,
			"canPublish":     true,
			"canSubscribe":   true,
			"canPublishData": true,
		},
	}
}

// SandboxRoomProvider mints synthetic room tokens for dev/QA when CONSULTATION_ROOM_PROVIDER=SANDBOX.
type SandboxRoomProvider struct {
	secret string
}

// DeriveSandboxRoomSecret derives a dedicated HMAC key from JWT_SECRET (no hard-coded secret).
func DeriveSandboxRoomSecret(jwtSecret string) string {
	mac := hmac.New(sha256.New, []byte(jwtSecret))
	mac.Write([]byte(SandboxRoomHMACDomain))
	return hex.EncodeToString(mac.Sum(nil))
}

// NewSandboxRoomProvider constructs the sandbox room provider using a key derived from jwtSecret.
func NewSandboxRoomProvider(jwtSecret string) *SandboxRoomProvider {
	return &SandboxRoomProvider{secret: DeriveSandboxRoomSecret(jwtSecret)}
}

func (p *SandboxRoomProvider) Channel() string { return config.DefaultRoomProvider }
func (p *SandboxRoomProvider) IsSandbox() bool { return true }

func (p *SandboxRoomProvider) MintJoinToken(in JoinTokenInput) (*JoinTokenOutput, error) {
	ttl := in.TTL
	if ttl <= 0 {
		ttl = config.ConsultationJoinTokenTTL
	}
	exp := in.NowUTC.UTC().Add(ttl)
	tok, err := signHS256JWT(buildLiveKitClaims(SandboxRoomAPIKey, in, exp), p.secret)
	if err != nil {
		return nil, err
	}
	return &JoinTokenOutput{
		Channel:   config.DefaultRoomProvider,
		WSURL:     config.ConsultationSandboxRoomURLBase + in.RoomName,
		Token:     tok,
		ExpiresAt: exp,
	}, nil
}

// LiveKitRoomProvider mints real LiveKit HS256 JWT tokens in-memory (<1ms, zero external HTTP calls).
type LiveKitRoomProvider struct {
	wsURL     string
	apiKey    string
	apiSecret string
}

// NewLiveKitRoomProvider constructs a LiveKitRoomProvider from config.RoomConfig.
func NewLiveKitRoomProvider(cfg config.RoomConfig) *LiveKitRoomProvider {
	return &LiveKitRoomProvider{
		wsURL:     strings.TrimRight(strings.TrimSpace(cfg.LiveKitURL), "/"),
		apiKey:    strings.TrimSpace(cfg.LiveKitAPIKey),
		apiSecret: strings.TrimSpace(cfg.LiveKitAPISecret),
	}
}

func (p *LiveKitRoomProvider) Channel() string { return config.RoomProviderLiveKit }
func (p *LiveKitRoomProvider) IsSandbox() bool { return false }

func (p *LiveKitRoomProvider) MintJoinToken(in JoinTokenInput) (*JoinTokenOutput, error) {
	if p.wsURL == "" || p.apiKey == "" || p.apiSecret == "" {
		return nil, ErrRoomUnconfigured
	}
	ttl := in.TTL
	if ttl <= 0 {
		ttl = config.ConsultationJoinTokenTTL
	}
	exp := in.NowUTC.UTC().Add(ttl)
	tok, err := signHS256JWT(buildLiveKitClaims(p.apiKey, in, exp), p.apiSecret)
	if err != nil {
		return nil, err
	}
	return &JoinTokenOutput{
		Channel:   config.RoomProviderLiveKit,
		WSURL:     p.wsURL,
		Token:     tok,
		ExpiresAt: exp,
	}, nil
}

// NewRoomProvider selects LiveKit or Sandbox based on config.RoomConfig.
func NewRoomProvider(cfg config.RoomConfig, jwtSecret string) RoomProvider {
	if strings.EqualFold(cfg.Provider, config.RoomProviderLiveKit) {
		return NewLiveKitRoomProvider(cfg)
	}
	return NewSandboxRoomProvider(jwtSecret)
}
