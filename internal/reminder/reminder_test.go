package reminder

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
)

type stubAuthorizer struct {
	ownerID string
}

func (a *stubAuthorizer) AuthorizeProfile(ctx context.Context, actorAccountID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeOwnerOnly)
}

func (a *stubAuthorizer) AuthorizeProfileScope(_ context.Context, actorAccountID, profileID string, _ authz.Scope) (*authz.ProfileAccess, error) {
	if actorAccountID == "" {
		return nil, authz.ErrAuthRequired
	}
	if !id.IsValidUUID(profileID) {
		return nil, authz.ErrInvalidProfileID
	}
	if actorAccountID != a.ownerID {
		return nil, authz.ErrProfileForbidden
	}
	return &authz.ProfileAccess{
		ProfileID:      profileID,
		OwnerAccountID: a.ownerID,
		Timezone:       "Asia/Ho_Chi_Minh",
		IsOwner:        true,
		Scopes:         authz.AllScopes(),
	}, nil
}

type memReminderRepo struct {
	mu      sync.Mutex
	prefs   map[string]ReminderPreference
	devices map[string]DeviceRegistration
}

func newMemReminderRepo() *memReminderRepo {
	return &memReminderRepo{
		prefs:   map[string]ReminderPreference{},
		devices: map[string]DeviceRegistration{},
	}
}

func (r *memReminderRepo) GetPreference(_ context.Context, accountID, profileID string) (*ReminderPreference, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.prefs[accountID+"|"+profileID]
	if !ok {
		return nil, nil
	}
	return &p, nil
}

func (r *memReminderRepo) UpsertPreferenceTx(_ context.Context, pref ReminderPreference, expectedVersion int, nowUTC time.Time) (*ReminderPreference, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := pref.AccountID + "|" + pref.ProfileID
	cur, ok := r.prefs[k]
	if !ok {
		if expectedVersion != 0 {
			return nil, ErrVersionConflict
		}
		pref.Version = 1
		pref.IsDefault = false
		pref.UpdatedAt = &nowUTC
		r.prefs[k] = pref
		return &pref, nil
	}
	if cur.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	pref.Version = cur.Version + 1
	pref.IsDefault = false
	pref.UpdatedAt = &nowUTC
	r.prefs[k] = pref
	return &pref, nil
}

func (r *memReminderRepo) UpsertDevice(_ context.Context, dev DeviceRegistration, pushToken *string, nowUTC time.Time) (*DeviceRegistration, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := dev.AccountID + "|" + dev.DeviceID
	existing, ok := r.devices[k]
	id := id.NewUUID()
	hasToken := existing.HasPushToken
	if ok {
		id = existing.ID
	}
	if pushToken != nil && *pushToken != "" {
		hasToken = true
	}
	dev.ID = id
	dev.HasPushToken = hasToken
	dev.LastSeenAt = nowUTC
	dev.RevokedAt = nil
	r.devices[k] = dev
	return &dev, nil
}

func (r *memReminderRepo) RevokeDevice(_ context.Context, accountID, deviceID string, nowUTC time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := accountID + "|" + deviceID
	dev, ok := r.devices[k]
	if ok && dev.RevokedAt == nil {
		dev.RevokedAt = &nowUTC
		dev.NotificationsEnabled = false
		r.devices[k] = dev
	}
	return nil
}

func TestReminderPreferencesAndOptimisticLocking(t *testing.T) {
	actorID := id.NewUUID()
	profileID := id.NewUUID()
	repo := newMemReminderRepo()
	svc := NewService(repo, &stubAuthorizer{ownerID: actorID})
	ctx := context.Background()

	defPref, err := svc.GetPreference(ctx, actorID, profileID)
	if err != nil {
		t.Fatalf("get default preference failed: %v", err)
	}
	if !defPref.IsDefault || defPref.Version != 0 || defPref.LeadTimeMinutes != config.DefaultReminderLeadTimeMinutes {
		t.Fatalf("unexpected default preference: %+v", defPref)
	}

	enabled := true
	lead := 15
	snooze := 5
	start := "22:30"
	end := "06:30"

	// Invalid quiet hour only half set
	if _, err := svc.UpdatePreference(ctx, actorID, profileID, UpdatePreferenceRequest{
		Enabled: &enabled, LeadTimeMinutes: &lead, SnoozeMinutes: &snooze, QuietHoursStart: &start, ExpectedVersion: 0,
	}); err == nil {
		t.Fatal("expected error when quiet_hours_end is missing")
	}

	updated, err := svc.UpdatePreference(ctx, actorID, profileID, UpdatePreferenceRequest{
		Enabled: &enabled, LeadTimeMinutes: &lead, SnoozeMinutes: &snooze,
		QuietHoursStart: &start, QuietHoursEnd: &end, Channels: []string{"LOCAL", "PUSH"}, ExpectedVersion: 0,
	})
	if err != nil {
		t.Fatalf("upsert preference failed: %v", err)
	}
	if updated.Version != 1 || updated.IsDefault || updated.LeadTimeMinutes != 15 {
		t.Fatalf("unexpected updated preference: %+v", updated)
	}

	// Stale version conflict
	if _, err := svc.UpdatePreference(ctx, actorID, profileID, UpdatePreferenceRequest{
		Enabled: &enabled, LeadTimeMinutes: &lead, SnoozeMinutes: &snooze, ExpectedVersion: 0,
	}); err == nil {
		t.Fatal("expected version conflict on stale expected_version=0")
	}
}

func TestDeviceRegistrationAndRevocationHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	actorID := id.NewUUID()
	repo := newMemReminderRepo()
	svc := NewService(repo, &stubAuthorizer{ownerID: actorID})
	router := gin.New()
	api := router.Group("/api/v1")
	authMW := func(c *gin.Context) {
		c.Set(ContextKeyUserID, actorID)
		c.Next()
	}
	RegisterRoutes(api, NewHandler(svc), authMW)

	body, _ := json.Marshal(map[string]any{
		"platform":              "ANDROID",
		"push_token":            "fcm-token-123",
		"locale":                "en",
		"timezone":              "Asia/Ho_Chi_Minh",
		"notifications_enabled": true,
	})
	req, _ := http.NewRequest(http.MethodPut, "/api/v1/devices/pixel-9-pro", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from PUT /devices, got %d: %s", rec.Code, rec.Body.String())
	}

	delReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("/api/v1/devices/%s", "pixel-9-pro"), nil)
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from DELETE /devices, got %d: %s", delRec.Code, delRec.Body.String())
	}
}
