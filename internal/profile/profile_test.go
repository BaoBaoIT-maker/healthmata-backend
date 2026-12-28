package profile_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/internal/profile"
	"healthmata/pkg/authz"
	"healthmata/pkg/response"
)

type mockProfileRepo struct {
	mu          sync.RWMutex
	profiles    []profile.Profile
	sharedWith  map[string][]profile.Profile
	onboarded   map[string]bool
	seq         int
}

func newMockProfileRepo() *mockProfileRepo {
	return &mockProfileRepo{
		profiles:   make([]profile.Profile, 0),
		sharedWith: make(map[string][]profile.Profile),
		onboarded:  make(map[string]bool),
	}
}

func (m *mockProfileRepo) ListByOwner(_ context.Context, ownerAccountID string) ([]profile.Profile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	items := make([]profile.Profile, 0)
	for _, p := range m.profiles {
		if p.OwnerAccountID == ownerAccountID {
			cp := p
			cp.AccessRole = profile.AccessRoleOwner
			items = append(items, cp)
		}
	}
	items = append(items, m.sharedWith[ownerAccountID]...)
	return items, nil
}

func (m *mockProfileRepo) CreateWithOnboarding(_ context.Context, ownerAccountID, displayName, timezone string) (*profile.Profile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.seq++
	now := time.Now().UTC()
	created := profile.Profile{
		ID:             fmt.Sprintf("00000000-0000-0000-0000-%012d", m.seq),
		OwnerAccountID: ownerAccountID,
		DisplayName:    displayName,
		Timezone:       timezone,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	m.profiles = append(m.profiles, created)
	m.onboarded[ownerAccountID] = true
	return &created, nil
}

func setupProfileRouter(repo profile.Repository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	authMW := func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User-ID"); uid != "" {
			c.Set(profile.ContextKeyUserID, uid)
		}
		c.Next()
	}
	profile.RegisterRoutes(r, profile.NewHandler(repo), authMW)
	return r
}

func TestProfileModule_EndpointsAndOnboarding(t *testing.T) {
	repo := newMockProfileRepo()
	router := setupProfileRouter(repo)

	userA := "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11"
	userB := "a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a22"

	// 1. Unauthenticated access rejected with 401
	wNoAuth := httptest.NewRecorder()
	router.ServeHTTP(wNoAuth, httptest.NewRequest(http.MethodGet, profile.RouteProfiles, nil))
	if wNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without user context, got %d", wNoAuth.Code)
	}
	var errResp response.ErrorResponse
	if err := json.Unmarshal(wNoAuth.Body.Bytes(), &errResp); err != nil || errResp.Error.Code != profile.ErrCodeAuthRequired {
		t.Errorf("expected error code %s, got %s (err=%v)", profile.ErrCodeAuthRequired, errResp.Error.Code, err)
	}

	// 2. Empty list returns [] (never null)
	reqEmpty := httptest.NewRequest(http.MethodGet, profile.RouteProfiles, nil)
	reqEmpty.Header.Set("X-Test-User-ID", userA)
	wEmpty := httptest.NewRecorder()
	router.ServeHTTP(wEmpty, reqEmpty)
	if wEmpty.Code != http.StatusOK {
		t.Fatalf("expected 200 on empty list, got %d", wEmpty.Code)
	}
	if !strings.Contains(wEmpty.Body.String(), `"items":[]`) {
		t.Errorf("expected empty items array [], got: %s", wEmpty.Body.String())
	}

	// 3. Validation failures: empty display_name & invalid timezone -> 422
	badPayloads := []string{
		`{"display_name":"   "}`,
		`{"display_name":"Mai","timezone":"Mars/Olympus"}`,
	}
	for _, body := range badPayloads {
		req := httptest.NewRequest(http.MethodPost, profile.RouteProfiles, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-User-ID", userA)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("payload %s: expected 422, got %d", body, w.Code)
		}
	}

	// 4. Create profile with omitted timezone defaults to Asia/Ho_Chi_Minh and completes onboarding
	reqCreate := httptest.NewRequest(http.MethodPost, profile.RouteProfiles, bytes.NewBufferString(`{"display_name":"  Patient Mai  "}`))
	reqCreate.Header.Set("Content-Type", "application/json")
	reqCreate.Header.Set("X-Test-User-ID", userA)
	wCreate := httptest.NewRecorder()
	router.ServeHTTP(wCreate, reqCreate)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", wCreate.Code, wCreate.Body.String())
	}

	var createResp struct {
		Success bool            `json:"success"`
		Message string          `json:"message"`
		Data    profile.Profile `json:"data"`
	}
	if err := json.Unmarshal(wCreate.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("invalid create JSON: %v", err)
	}
	if !createResp.Success || createResp.Message != profile.MessageProfileCreated {
		t.Errorf("unexpected create envelope: %+v", createResp)
	}
	if createResp.Data.DisplayName != "Patient Mai" || createResp.Data.Timezone != profile.DefaultTimezone || createResp.Data.OwnerAccountID != userA {
		t.Errorf("unexpected created profile: %+v", createResp.Data)
	}
	if !repo.onboarded[userA] {
		t.Errorf("expected owner %s onboarding flag to be marked complete", userA)
	}

	// 5. Create profile for userB and verify strict owner isolation in GET /profiles
	reqCreateB := httptest.NewRequest(http.MethodPost, profile.RouteProfiles, bytes.NewBufferString(`{"display_name":"Patient B","timezone":"UTC"}`))
	reqCreateB.Header.Set("Content-Type", "application/json")
	reqCreateB.Header.Set("X-Test-User-ID", userB)
	wCreateB := httptest.NewRecorder()
	router.ServeHTTP(wCreateB, reqCreateB)
	if wCreateB.Code != http.StatusCreated {
		t.Fatalf("expected 201 for userB, got %d", wCreateB.Code)
	}

	reqListA := httptest.NewRequest(http.MethodGet, profile.RouteProfiles, nil)
	reqListA.Header.Set("X-Test-User-ID", userA)
	wListA := httptest.NewRecorder()
	router.ServeHTTP(wListA, reqListA)

	var listResp struct {
		Success bool                         `json:"success"`
		Data    profile.ListProfilesResponse `json:"data"`
	}
	if err := json.Unmarshal(wListA.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("invalid list JSON: %v", err)
	}
	if len(listResp.Data.Items) != 1 || listResp.Data.Items[0].DisplayName != "Patient Mai" {
		t.Errorf("expected strictly 1 profile for userA, got: %+v", listResp.Data.Items)
	}

	// 6. s05 shared profile: userB sees own OWNER profile plus userA's CAREGIVER profile with grant_id and scopes
	scopes := authz.GrantScopes{Schedule: true, Medicine: true, Health: true, Write: true, Edit: false}
	repo.sharedWith[userB] = []profile.Profile{
		{
			ID:             createResp.Data.ID,
			OwnerAccountID: userA,
			DisplayName:    "Patient Mai",
			Timezone:       profile.DefaultTimezone,
			AccessRole:     profile.AccessRoleCaregiver,
			GrantID:        "99999999-9999-4999-8999-999999999999",
			GrantVersion:   2,
			Scopes:         &scopes,
		},
	}
	reqListB := httptest.NewRequest(http.MethodGet, profile.RouteProfiles, nil)
	reqListB.Header.Set("X-Test-User-ID", userB)
	wListB := httptest.NewRecorder()
	router.ServeHTTP(wListB, reqListB)
	var listBResp struct {
		Success bool                         `json:"success"`
		Data    profile.ListProfilesResponse `json:"data"`
	}
	if err := json.Unmarshal(wListB.Body.Bytes(), &listBResp); err != nil {
		t.Fatalf("invalid listB JSON: %v", err)
	}
	if len(listBResp.Data.Items) != 2 {
		t.Fatalf("expected 2 profiles (OWNER + CAREGIVER) for userB, got %+v", listBResp.Data.Items)
	}
	shared := listBResp.Data.Items[1]
	if shared.AccessRole != profile.AccessRoleCaregiver || shared.GrantID == "" || shared.Scopes == nil || !shared.Scopes.Write || shared.Scopes.Edit {
		t.Fatalf("unexpected caregiver shared profile: %+v", shared)
	}
}
