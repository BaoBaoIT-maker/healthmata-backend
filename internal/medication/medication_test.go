package medication_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/internal/medication"
	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/handler"
	"healthmata/internal/medication/model"
	"healthmata/internal/medication/repository"
	"healthmata/internal/medication/service"
)

// mockMedicationRepository implements repository.MedicationRepository in memory for unit & contract testing.
type mockMedicationRepository struct {
	mu          sync.RWMutex
	profiles    map[string]*model.Profile
	schedules   map[string]*model.MedicationSchedule
	revisions   map[string]*model.ScheduleRevision
	occurrences []model.DoseOccurrence
	operations  map[string]*model.Operation
}

func newMockMedicationRepo() *mockMedicationRepository {
	return &mockMedicationRepository{
		profiles:   make(map[string]*model.Profile),
		schedules:  make(map[string]*model.MedicationSchedule),
		revisions:  make(map[string]*model.ScheduleRevision),
		operations: make(map[string]*model.Operation),
	}
}

func (m *mockMedicationRepository) FindProfileByID(ctx context.Context, profileID string) (*model.Profile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.profiles[profileID]
	if !ok {
		return nil, mederrors.ErrProfileNotFound
	}
	return p, nil
}

func (m *mockMedicationRepository) CreateProfile(ctx context.Context, profile *model.Profile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.profiles[profile.ID] = profile
	return nil
}

func (m *mockMedicationRepository) GetOperation(ctx context.Context, actorAccountID, operationID string) (*model.Operation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key := actorAccountID + ":" + operationID
	op, ok := m.operations[key]
	if !ok {
		return nil, nil
	}
	return op, nil
}

func (m *mockMedicationRepository) CreateScheduleTx(
	ctx context.Context,
	op *model.Operation,
	schedule *model.MedicationSchedule,
	rev *model.ScheduleRevision,
	occurrences []model.DoseOccurrence,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if op != nil {
		key := op.ActorAccountID + ":" + op.ID
		if existing, exists := m.operations[key]; exists {
			if existing.PayloadHash != op.PayloadHash {
				return mederrors.ErrOperationKeyReused
			}
			op.ResponsePayload = existing.ResponsePayload
			return nil
		}
	}

	m.schedules[schedule.ID] = schedule
	m.revisions[rev.ID] = rev
	m.occurrences = append(m.occurrences, occurrences...)

	if op != nil {
		key := op.ActorAccountID + ":" + op.ID
		m.operations[key] = op
	}
	return nil
}

func (m *mockMedicationRepository) FindScheduleDetail(ctx context.Context, profileID, scheduleID string) (*dto.ScheduleDetailResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	sched, ok := m.schedules[scheduleID]
	if !ok || sched.ProfileID != profileID {
		return nil, mederrors.ErrScheduleNotFound
	}

	var currentRev *model.ScheduleRevision
	for _, rev := range m.revisions {
		if rev.ScheduleID == scheduleID && rev.Version == sched.CurrentVersion {
			currentRev = rev
			break
		}
	}
	if currentRev == nil {
		return nil, mederrors.ErrScheduleNotFound
	}

	var recRule dto.RecurrenceRule
	_ = json.Unmarshal(currentRev.RecurrenceRule, &recRule)

	return &dto.ScheduleDetailResponse{
		ScheduleID:     sched.ID,
		ProfileID:      sched.ProfileID,
		Status:         sched.Status,
		Version:        sched.CurrentVersion,
		MedicationName: currentRev.MedicationName,
		Instructions:   currentRev.Instructions,
		Recurrence:     recRule,
		EffectivePeriod: dto.EffectivePeriod{
			StartDate: recRule.StartDate,
			EndDate:   recRule.EndDate,
		},
		Timezone:       currentRev.Timezone,
		EffectiveAt:    currentRev.EffectiveAt.UTC().Format(time.RFC3339),
		CreatedAt:      sched.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:      sched.UpdatedAt.UTC().Format(time.RFC3339),
	}, nil
}

func (m *mockMedicationRepository) ListSchedulesByProfile(
	ctx context.Context,
	profileID string,
	statusFilter string,
	offset, limit int,
) ([]dto.ScheduleDetailResponse, int, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !model.IsValidUUID(profileID) {
		return nil, 0, mederrors.ErrProfileNotFound
	}

	var matchingSchedules []*model.MedicationSchedule
	for _, sched := range m.schedules {
		if sched.ProfileID == profileID {
			if statusFilter == "" || sched.Status == statusFilter {
				matchingSchedules = append(matchingSchedules, sched)
			}
		}
	}

	totalCount := len(matchingSchedules)
	if totalCount == 0 {
		return []dto.ScheduleDetailResponse{}, 0, nil
	}

	sort.Slice(matchingSchedules, func(i, j int) bool {
		if matchingSchedules[i].CreatedAt.Equal(matchingSchedules[j].CreatedAt) {
			return matchingSchedules[i].ID > matchingSchedules[j].ID
		}
		return matchingSchedules[i].CreatedAt.After(matchingSchedules[j].CreatedAt)
	})

	if offset >= totalCount {
		return []dto.ScheduleDetailResponse{}, totalCount, nil
	}
	end := offset + limit
	if end > totalCount {
		end = totalCount
	}
	pagedSchedules := matchingSchedules[offset:end]

	items := make([]dto.ScheduleDetailResponse, 0, len(pagedSchedules))
	for _, sched := range pagedSchedules {
		var currentRev *model.ScheduleRevision
		for _, rev := range m.revisions {
			if rev.ScheduleID == sched.ID && rev.Version == sched.CurrentVersion {
				currentRev = rev
				break
			}
		}
		if currentRev == nil {
			continue
		}

		var recRule dto.RecurrenceRule
		_ = json.Unmarshal(currentRev.RecurrenceRule, &recRule)

		items = append(items, dto.ScheduleDetailResponse{
			ScheduleID:     sched.ID,
			ProfileID:      sched.ProfileID,
			Status:         sched.Status,
			Version:        sched.CurrentVersion,
			MedicationName: currentRev.MedicationName,
			Instructions:   currentRev.Instructions,
			Recurrence:     recRule,
			EffectivePeriod: dto.EffectivePeriod{
				StartDate: recRule.StartDate,
				EndDate:   recRule.EndDate,
			},
			Timezone:    currentRev.Timezone,
			EffectiveAt: currentRev.EffectiveAt.UTC().Format(time.RFC3339),
			CreatedAt:   sched.CreatedAt.UTC().Format(time.RFC3339),
			UpdatedAt:   sched.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}

	return items, totalCount, nil
}

func (m *mockMedicationRepository) UpdateScheduleStatus(ctx context.Context, scheduleID, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	sched, ok := m.schedules[scheduleID]
	if !ok {
		return mederrors.ErrScheduleNotFound
	}
	sched.Status = status
	sched.UpdatedAt = time.Now().UTC()
	return nil
}

func (m *mockMedicationRepository) UpdateScheduleTx(
	ctx context.Context,
	op *model.Operation,
	scheduleID, profileID string,
	expectedVersion int,
	newRev *model.ScheduleRevision,
	newOccurrences []model.DoseOccurrence,
	effectiveAt time.Time,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	sched, ok := m.schedules[scheduleID]
	if !ok || sched.ProfileID != profileID {
		return mederrors.ErrScheduleNotFound
	}
	if sched.Status != model.ScheduleStatusActive {
		return mederrors.ErrResourceStateConflict
	}
	if sched.CurrentVersion != expectedVersion {
		return mederrors.ErrVersionConflict
	}

	sched.CurrentVersion = sched.CurrentVersion + 1
	sched.UpdatedAt = newRev.CreatedAt
	m.revisions[newRev.ID] = newRev

	// Retain occurrences <= effectiveAt or status != PENDING
	var keptOccurrences []model.DoseOccurrence
	for _, occ := range m.occurrences {
		if occ.ScheduleID == scheduleID && occ.ProfileID == profileID {
			if occ.ScheduledAt.After(effectiveAt) && occ.Status == model.OccurrenceStatusPending {
				continue // Discard future unrecorded occurrences
			}
		}
		keptOccurrences = append(keptOccurrences, occ)
	}
	m.occurrences = append(keptOccurrences, newOccurrences...)

	if op != nil {
		key := op.ActorAccountID + ":" + op.ID
		m.operations[key] = op
	}
	return nil
}

func (m *mockMedicationRepository) StopScheduleTx(
	ctx context.Context,
	op *model.Operation,
	scheduleID, profileID string,
	expectedVersion int,
	newRev *model.ScheduleRevision,
	effectiveAt time.Time,
) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	sched, ok := m.schedules[scheduleID]
	if !ok || sched.ProfileID != profileID {
		return mederrors.ErrScheduleNotFound
	}
	if sched.Status != model.ScheduleStatusActive {
		return mederrors.ErrResourceStateConflict
	}
	if sched.CurrentVersion != expectedVersion {
		return mederrors.ErrVersionConflict
	}

	sched.Status = model.ScheduleStatusStopped
	sched.CurrentVersion = sched.CurrentVersion + 1
	sched.UpdatedAt = effectiveAt
	m.revisions[newRev.ID] = newRev

	// Retain occurrences <= effectiveAt or status != PENDING
	var keptOccurrences []model.DoseOccurrence
	for _, occ := range m.occurrences {
		if occ.ScheduleID == scheduleID && occ.ProfileID == profileID {
			if occ.ScheduledAt.After(effectiveAt) && occ.Status == model.OccurrenceStatusPending {
				continue // Discard future unrecorded occurrences
			}
		}
		keptOccurrences = append(keptOccurrences, occ)
	}
	m.occurrences = keptOccurrences

	if op != nil {
		key := op.ActorAccountID + ":" + op.ID
		m.operations[key] = op
	}
	return nil
}

func setupTestServer(repo repository.MedicationRepository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	svc := service.NewMedicationService(repo)
	h := handler.NewMedicationHandler(svc)

	// Injected test auth middleware using X-Test-User-ID header
	authMW := func(c *gin.Context) {
		userID := c.GetHeader("X-Test-User-ID")
		if userID != "" {
			c.Set(handler.ContextKeyUserID, userID)
		}
		c.Next()
	}

	medication.RegisterRoutes(router, h, authMW)
	return router
}

// 1. Happy Path: Valid request creates schedule, revision, and occurrences
func TestCreateSchedule_HappyPath(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-happy-001"
	userID := "usr-owner-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai Anh",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	endDate := "2026-11-15"
	reqBody := dto.CreateScheduleRequest{
		MedicationName: "Amlodipine 5mg",
		Instructions:   "Uong 1 vien sau bua sang",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
			EndDate:    &endDate,
		},
		Timezone: "Asia/Ho_Chi_Minh",
	}
	bodyBytes, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)
	req.Header.Set("Idempotency-Key", "idemp-happy-001")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Success bool                       `json:"success"`
		Message string                     `json:"message"`
		Data    dto.CreateScheduleResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	if !resp.Success {
		t.Fatalf("expected success: true")
	}
	if resp.Data.OperationStatus != "SUCCEEDED" {
		t.Errorf("expected operation_status SUCCEEDED, got %s", resp.Data.OperationStatus)
	}
	if resp.Data.Version != 1 {
		t.Errorf("expected version 1, got %d", resp.Data.Version)
	}
	if resp.Data.Status != "ACTIVE" {
		t.Errorf("expected status ACTIVE, got %s", resp.Data.Status)
	}
	if resp.Data.ScheduleID == "" {
		t.Errorf("expected non-empty schedule_id")
	}
	// 6 days: Nov 10 to Nov 15 inclusive = 6 occurrences
	if resp.Data.OccurrencesCount != 6 {
		t.Errorf("expected 6 occurrences, got %d", resp.Data.OccurrencesCount)
	}
}

// 2. Timezone fallback: Uses profile timezone when omitted in request
func TestCreateSchedule_TimezoneFallback(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-tz-001"
	userID := "usr-tz-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Profile NY",
		Timezone:       "America/New_York",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	endDate := "2026-11-10"
	reqBody := dto.CreateScheduleRequest{
		MedicationName: "Metformin 500mg",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"09:00"},
			StartDate:  "2026-11-10",
			EndDate:    &endDate,
		},
		Timezone: "", // Omitted: should fallback to America/New_York
	}
	bodyBytes, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", w.Code, w.Body.String())
	}

	// Verify occurrence UTC time: 09:00 EST (UTC-5 in Nov) is 14:00 UTC
	if len(repo.occurrences) != 1 {
		t.Fatalf("expected 1 occurrence, got %d", len(repo.occurrences))
	}
	occ := repo.occurrences[0]
	if occ.Timezone != "America/New_York" {
		t.Errorf("expected occurrence timezone America/New_York, got %s", occ.Timezone)
	}
	if occ.ScheduledAt.Hour() != 14 {
		t.Errorf("expected scheduled_at UTC hour 14, got %d", occ.ScheduledAt.Hour())
	}
}

// 3. Idempotency: Retrying with the same key and identical body returns cached 201 without duplicate writes
func TestCreateSchedule_Idempotency_SamePayload(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-idemp-001"
	userID := "usr-idemp-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	reqBody := dto.CreateScheduleRequest{
		MedicationName: "Paracetamol",
		Recurrence: dto.RecurrenceRule{
			Type:       "ONE_TIME",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-06",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	}
	bodyBytes, _ := json.Marshal(reqBody)

	// First request
	req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(bodyBytes))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	req1.Header.Set("Idempotency-Key", "key-repeat-123")

	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusCreated {
		t.Fatalf("first call failed with status %d: %s", w1.Code, w1.Body.String())
	}

	var res1 struct {
		Data dto.CreateScheduleResponse `json:"data"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &res1)

	// Second request with SAME key and SAME body
	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	req2.Header.Set("Idempotency-Key", "key-repeat-123")

	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusCreated {
		t.Fatalf("second call failed with status %d: %s", w2.Code, w2.Body.String())
	}

	var res2 struct {
		Data dto.CreateScheduleResponse `json:"data"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &res2)

	// Verify IDs match and no duplicates were written
	if res1.Data.ScheduleID != res2.Data.ScheduleID {
		t.Errorf("expected schedule_id %s, got %s", res1.Data.ScheduleID, res2.Data.ScheduleID)
	}
	if len(repo.schedules) != 1 {
		t.Errorf("expected 1 schedule in repo, got %d", len(repo.schedules))
	}
	if len(repo.occurrences) != 1 {
		t.Errorf("expected 1 occurrence in repo, got %d", len(repo.occurrences))
	}
}

// 4. Idempotency Key Reuse with Changed Body: Must return 409 Conflict
func TestCreateSchedule_Idempotency_KeyReused_DiffPayload(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-idemp-002"
	userID := "usr-idemp-002"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	body1, _ := json.Marshal(dto.CreateScheduleRequest{
		MedicationName: "Original Medication",
		Recurrence: dto.RecurrenceRule{
			Type:       "ONE_TIME",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-06",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	})

	req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(body1))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	req1.Header.Set("Idempotency-Key", "reused-key-999")

	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusCreated {
		t.Fatalf("first call failed: %d", w1.Code)
	}

	// Second request with SAME key but CHANGED medication_name
	body2, _ := json.Marshal(dto.CreateScheduleRequest{
		MedicationName: "Tampered Medication",
		Recurrence: dto.RecurrenceRule{
			Type:       "ONE_TIME",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-06",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	})

	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(body2))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	req2.Header.Set("Idempotency-Key", "reused-key-999")

	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusConflict {
		t.Fatalf("expected status 409 Conflict, got %d: %s", w2.Code, w2.Body.String())
	}

	var errResp struct {
		Success bool `json:"success"`
		Error   struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.OPERATION_KEY_REUSED) {
		t.Errorf("expected error code OPERATION_KEY_REUSED, got %s", errResp.Error.Code)
	}
}

// 5. Access Control: Cross-account caller without profile ownership must receive 403 Forbidden
func TestCreateSchedule_AccessDenied(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-cross-001"
	realOwner := "usr-real-owner"
	attacker := "usr-intruder"

	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: realOwner,
		DisplayName:    "Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	body, _ := json.Marshal(dto.CreateScheduleRequest{
		MedicationName: "Illegal Schedule",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-06",
		},
	})

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", attacker)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 Forbidden, got %d: %s", w.Code, w.Body.String())
	}

	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.ACCESS_DENIED) {
		t.Errorf("expected error code ACCESS_DENIED, got %s", errResp.Error.Code)
	}
}

// 6. Validation Failures: Bad Timezone, Start Date > End Date, Empty Name, Invalid Time
func TestCreateSchedule_ValidationErrors(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-val-001"
	userID := "usr-val-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Validation User",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	testCases := []struct {
		name    string
		payload dto.CreateScheduleRequest
	}{
		{
			name: "Invalid Timezone",
			payload: dto.CreateScheduleRequest{
				MedicationName: "Drug",
				Recurrence: dto.RecurrenceRule{
					Type:       "DAILY",
					LocalTimes: []string{"08:00"},
					StartDate:  "2026-11-06",
				},
				Timezone: "Mars/Olympus_Mons",
			},
		},
		{
			name: "Start Date after End Date",
			payload: func() dto.CreateScheduleRequest {
				end := "2026-11-01"
				return dto.CreateScheduleRequest{
					MedicationName: "Drug",
					Recurrence: dto.RecurrenceRule{
						Type:       "DAILY",
						LocalTimes: []string{"08:00"},
						StartDate:  "2026-11-10",
						EndDate:    &end,
					},
				}
			}(),
		},
		{
			name: "Empty Medication Name",
			payload: dto.CreateScheduleRequest{
				MedicationName: "   ",
				Recurrence: dto.RecurrenceRule{
					Type:       "DAILY",
					LocalTimes: []string{"08:00"},
					StartDate:  "2026-11-06",
				},
			},
		},
		{
			name: "Invalid Local Time format",
			payload: dto.CreateScheduleRequest{
				MedicationName: "Drug",
				Recurrence: dto.RecurrenceRule{
					Type:       "DAILY",
					LocalTimes: []string{"25:99"},
					StartDate:  "2026-11-06",
				},
			},
		},
		{
			name: "Invalid Recurrence Type",
			payload: dto.CreateScheduleRequest{
				MedicationName: "Drug",
				Recurrence: dto.RecurrenceRule{
					Type:       "BIWEEKLY",
					LocalTimes: []string{"08:00"},
					StartDate:  "2026-11-06",
				},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := json.Marshal(tc.payload)
			req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User-ID", userID)

			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != http.StatusUnprocessableEntity {
				t.Errorf("[%s] expected 422 Unprocessable Entity, got %d: %s", tc.name, w.Code, w.Body.String())
			}

			var errResp struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			_ = json.Unmarshal(w.Body.Bytes(), &errResp)
			if errResp.Error.Code != string(mederrors.VALIDATION_FAILED) {
				t.Errorf("[%s] expected error code VALIDATION_FAILED, got %s", tc.name, errResp.Error.Code)
			}
		})
	}
}

// 7. Weekdays recurrence rule: Skips weekends
func TestCreateSchedule_WeekdaysRule(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-weekdays-001"
	userID := "usr-weekdays-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Weekday User",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	// 2026-11-09 is Monday, 2026-11-15 is Sunday (7 calendar days, 5 weekdays)
	endDate := "2026-11-15"
	reqBody := dto.CreateScheduleRequest{
		MedicationName: "Workday Vitamin",
		Recurrence: dto.RecurrenceRule{
			Type:       "WEEKDAYS",
			LocalTimes: []string{"07:30"},
			StartDate:  "2026-11-09",
			EndDate:    &endDate,
		},
		Timezone: "Asia/Ho_Chi_Minh",
	}
	bodyBytes, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", w.Code, w.Body.String())
	}

	if len(repo.occurrences) != 5 {
		t.Fatalf("expected exactly 5 weekday occurrences, got %d", len(repo.occurrences))
	}

	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	for _, occ := range repo.occurrences {
		localTime := occ.ScheduledAt.In(loc)
		if localTime.Weekday() == time.Saturday || localTime.Weekday() == time.Sunday {
			t.Errorf("occurrence generated on weekend: %s", localTime)
		}
	}
}

// 8. Deterministic Stable Occurrence ID Verification
func TestCreateSchedule_DeterministicStableOccurrenceID(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-stable-001"
	userID := "usr-stable-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Stable User",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	reqBody := dto.CreateScheduleRequest{
		MedicationName: "Deterministic Pill",
		Recurrence: dto.RecurrenceRule{
			Type:       "ONE_TIME",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-06",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	}
	bodyBytes, _ := json.Marshal(reqBody)

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d: %s", w.Code, w.Body.String())
	}

	if len(repo.occurrences) != 1 {
		t.Fatalf("expected 1 occurrence, got %d", len(repo.occurrences))
	}

	occ := repo.occurrences[0]
	// Verify ID matches the deterministic formula: occ_<sha256(schedule_id + "_" + scheduled_at_rfc3339)[:24]>
	hashInput := fmt.Sprintf("%s_%s", occ.ScheduleID, occ.ScheduledAt.Format(time.RFC3339))
	sum := sha256.Sum256([]byte(hashInput))
	expectedID := fmt.Sprintf("occ_%s", hex.EncodeToString(sum[:])[:24])

	if occ.ID != expectedID {
		t.Errorf("expected deterministic ID %s, got %s", expectedID, occ.ID)
	}
}

// 9. Get Schedule Details: Happy Path for ACTIVE schedule
func TestGetScheduleDetail_HappyPath_Active(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-get-001"
	userID := "usr-get-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, err := svc.CreateSchedule(context.Background(), userID, profileID, "key-get-01", dto.CreateScheduleRequest{
		MedicationName: "Amlodipine 5mg",
		Instructions:   "1 vien buoi sang",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	})
	if err != nil {
		t.Fatalf("failed to create schedule: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), nil)
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var res struct {
		Success bool                       `json:"success"`
		Message string                     `json:"message"`
		Data    dto.ScheduleDetailResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	if !res.Success {
		t.Errorf("expected success: true")
	}
	if res.Message != "MEDICATION_SCHEDULE_FOUND" {
		t.Errorf("expected message MEDICATION_SCHEDULE_FOUND, got %s", res.Message)
	}
	if res.Data.ScheduleID != created.ScheduleID {
		t.Errorf("expected schedule_id %s, got %s", created.ScheduleID, res.Data.ScheduleID)
	}
	if res.Data.Status != model.ScheduleStatusActive {
		t.Errorf("expected status ACTIVE, got %s", res.Data.Status)
	}
	if res.Data.Version != 1 {
		t.Errorf("expected version 1, got %d", res.Data.Version)
	}
	if res.Data.MedicationName != "Amlodipine 5mg" {
		t.Errorf("expected medication_name Amlodipine 5mg, got %s", res.Data.MedicationName)
	}
	if res.Data.EffectivePeriod.StartDate != "2026-11-10" {
		t.Errorf("expected effective_period.start_date 2026-11-10, got %s", res.Data.EffectivePeriod.StartDate)
	}
}

// 10. Get Schedule Details: Returns STOPPED status when schedule was stopped
func TestGetScheduleDetail_StoppedSchedule(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-get-002"
	userID := "usr-get-002"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, err := svc.CreateSchedule(context.Background(), userID, profileID, "key-get-02", dto.CreateScheduleRequest{
		MedicationName: "Metformin 500mg",
		Instructions:   "1 vien sau an",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"12:00"},
			StartDate:  "2026-11-10",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	})
	if err != nil {
		t.Fatalf("failed to create schedule: %v", err)
	}

	// Stop schedule in repository
	if err := repo.UpdateScheduleStatus(context.Background(), created.ScheduleID, model.ScheduleStatusStopped); err != nil {
		t.Fatalf("failed to update status: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), nil)
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var res struct {
		Data dto.ScheduleDetailResponse `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &res)

	if res.Data.Status != model.ScheduleStatusStopped {
		t.Errorf("expected status STOPPED, got %s", res.Data.Status)
	}
}

// 11. Get Schedule Details: Cross-Account Access Denied (403 Forbidden)
func TestGetScheduleDetail_AccessDenied(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-owner-profile"
	ownerID := "usr-owner"
	attackerID := "usr-intruder"

	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: ownerID,
		DisplayName:    "Owner",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), ownerID, profileID, "key-get-03", dto.CreateScheduleRequest{
		MedicationName: "Secret Drug",
		Recurrence: dto.RecurrenceRule{
			Type:       "ONE_TIME",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	// Intruder attempts to read owner's schedule
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), nil)
	req.Header.Set("X-Test-User-ID", attackerID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected status 403 Forbidden, got %d: %s", w.Code, w.Body.String())
	}

	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.ACCESS_DENIED) {
		t.Errorf("expected error code ACCESS_DENIED, got %s", errResp.Error.Code)
	}
}

// 12. Get Schedule Details: Non-existent schedule returns 404
func TestGetScheduleDetail_NotFound(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-get-004"
	userID := "usr-get-004"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Owner",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules/non-existent-id", profileID), nil)
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected status 404 Not Found, got %d: %s", w.Code, w.Body.String())
	}

	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.RESOURCE_NOT_FOUND) {
		t.Errorf("expected error code RESOURCE_NOT_FOUND, got %s", errResp.Error.Code)
	}
}

// 13. Get Schedule Details: Cross-profile leakage prevention returns 404 when schedule belongs to another profile
func TestGetScheduleDetail_CrossProfileLeakage(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	userID := "usr-cross"
	profile1 := "pr-profile-1"
	profile2 := "pr-profile-2"

	// Both profiles owned by same user
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profile1,
		OwnerAccountID: userID,
		DisplayName:    "Profile 1",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profile2,
		OwnerAccountID: userID,
		DisplayName:    "Profile 2",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	// Create schedule under Profile 2
	createdUnderProfile2, _ := svc.CreateSchedule(context.Background(), userID, profile2, "key-cross-01", dto.CreateScheduleRequest{
		MedicationName: "Profile 2 Drug",
		Recurrence: dto.RecurrenceRule{
			Type:       "ONE_TIME",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	// Caller attempts to query schedule of Profile 2 via Profile 1 URL path:
	// /profiles/pr-profile-1/medication-schedules/{schedule_from_profile_2}
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profile1, createdUnderProfile2.ScheduleID), nil)
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	// Must return 404 Not Found to prevent data leakage across profiles
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected status 404 Not Found (Cross-profile leakage protection), got %d: %s", w.Code, w.Body.String())
	}
}

// 14. Get Schedule Details: Missing Auth Token returns 401 Unauthorized
func TestGetScheduleDetail_MissingAuth(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	req := httptest.NewRequest(http.MethodGet, "/profiles/pr-any/medication-schedules/sch-any", nil)
	// No X-Test-User-ID set

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected status 401 Unauthorized, got %d: %s", w.Code, w.Body.String())
	}

	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.AUTH_REQUIRED) {
		t.Errorf("expected error code AUTH_REQUIRED, got %s", errResp.Error.Code)
	}
}

// 15. Update Schedule: Happy Path persists changes, increments version to 2, reports actual effective time
func TestUpdateSchedule_HappyPath(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-upd-001"
	userID := "usr-upd-001"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai Update",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, err := svc.CreateSchedule(context.Background(), userID, profileID, "key-upd-create-01", dto.CreateScheduleRequest{
		MedicationName: "Metformin 500mg",
		Instructions:   "Uong sau bua sang",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
		Timezone: "Asia/Ho_Chi_Minh",
	})
	if err != nil {
		t.Fatalf("failed to create schedule: %v", err)
	}

	newInstructions := "Uong sau bua toi"
	patchBody := dto.UpdateScheduleRequest{
		ExpectedVersion: created.Version,
		Instructions:    &newInstructions,
		Recurrence: &dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"20:00"},
			StartDate:  "2026-11-10",
		},
	}
	bodyBytes, _ := json.Marshal(patchBody)

	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)
	req.Header.Set(handler.HeaderIdempotencyKey, "key-upd-patch-01")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Success bool                       `json:"success"`
		Message string                     `json:"message"`
		Data    dto.UpdateScheduleResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	if !resp.Success {
		t.Errorf("expected success: true")
	}
	if resp.Data.Version != 2 {
		t.Errorf("expected incremented version 2, got %d", resp.Data.Version)
	}
	if resp.Data.Status != model.ScheduleStatusActive {
		t.Errorf("expected status ACTIVE, got %s", resp.Data.Status)
	}
	if resp.Data.EffectiveAt == "" {
		t.Errorf("expected effective_at timestamp to be reported")
	}
}

// 16. Update Schedule: Version Conflict rejects stale version
func TestUpdateSchedule_VersionConflict(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-upd-002"
	userID := "usr-upd-002"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai Conflict",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "key-upd-create-02", dto.CreateScheduleRequest{
		MedicationName: "Panadol",
		Recurrence: dto.RecurrenceRule{
			Type:       "ONE_TIME",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	// Client sends expected_version = 99 (stale version)
	patchBody := dto.UpdateScheduleRequest{
		ExpectedVersion: 99,
		MedicationName:  func(s string) *string { return &s }("Panadol Extra"),
	}
	bodyBytes, _ := json.Marshal(patchBody)

	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Fatalf("expected status 409 Conflict, got %d: %s", w.Code, w.Body.String())
	}

	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.VERSION_CONFLICT) {
		t.Errorf("expected error code VERSION_CONFLICT, got %s", errResp.Error.Code)
	}
}

// 17. Update Schedule: Idempotency Hit returns cached response
func TestUpdateSchedule_Idempotency_SamePayload(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-upd-003"
	userID := "usr-upd-003"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai Idemp",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "key-upd-create-03", dto.CreateScheduleRequest{
		MedicationName: "Insulin",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"07:00"},
			StartDate:  "2026-11-10",
		},
	})

	patchBody := dto.UpdateScheduleRequest{
		ExpectedVersion: 1,
		Instructions:    func(s string) *string { return &s }("Tiếp tục theo dõi"),
	}
	bodyBytes, _ := json.Marshal(patchBody)

	idempKey := "key-update-idemp-same"

	// First PATCH request
	req1 := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(bodyBytes))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	req1.Header.Set(handler.HeaderIdempotencyKey, idempKey)

	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)

	if w1.Code != http.StatusOK {
		t.Fatalf("expected first request 200 OK, got %d: %s", w1.Code, w1.Body.String())
	}

	// Retry with SAME key and SAME body
	req2 := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(bodyBytes))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	req2.Header.Set(handler.HeaderIdempotencyKey, idempKey)

	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected retry request 200 OK, got %d: %s", w2.Code, w2.Body.String())
	}

	var resp1, resp2 struct {
		Data dto.UpdateScheduleResponse `json:"data"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &resp1)
	_ = json.Unmarshal(w2.Body.Bytes(), &resp2)

	if resp1.Data.Version != resp2.Data.Version || resp2.Data.Version != 2 {
		t.Errorf("expected version to remain 2, got %d and %d", resp1.Data.Version, resp2.Data.Version)
	}
}

// 18. Update Schedule: Idempotency Key Reused with Changed Payload is Rejected
func TestUpdateSchedule_Idempotency_KeyReused_DiffPayload(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-upd-004"
	userID := "usr-upd-004"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai Idemp Diff",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "key-upd-create-04", dto.CreateScheduleRequest{
		MedicationName: "Aspirin",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	idempKey := "key-update-idemp-diff"

	// Request 1
	body1, _ := json.Marshal(dto.UpdateScheduleRequest{
		ExpectedVersion: 1,
		MedicationName:  func(s string) *string { return &s }("Aspirin 81mg"),
	})
	req1 := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(body1))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	req1.Header.Set(handler.HeaderIdempotencyKey, idempKey)

	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected request 1 200 OK, got %d", w1.Code)
	}

	// Request 2 with SAME key but DIFFERENT body
	body2, _ := json.Marshal(dto.UpdateScheduleRequest{
		ExpectedVersion: 1,
		MedicationName:  func(s string) *string { return &s }("Aspirin 100mg TAMPERED"),
	})
	req2 := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(body2))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	req2.Header.Set(handler.HeaderIdempotencyKey, idempKey)

	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusConflict {
		t.Fatalf("expected status 409 Conflict, got %d: %s", w2.Code, w2.Body.String())
	}

	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w2.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.OPERATION_KEY_REUSED) {
		t.Errorf("expected error code OPERATION_KEY_REUSED, got %s", errResp.Error.Code)
	}
}

// 19. Update Schedule: Stopped Schedule Conflict
func TestUpdateSchedule_StoppedSchedule_Conflict(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-upd-005"
	userID := "usr-upd-005"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai Stopped",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "key-upd-create-05", dto.CreateScheduleRequest{
		MedicationName: "Stopped Drug",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})
	// Stop the schedule
	_ = repo.UpdateScheduleStatus(context.Background(), created.ScheduleID, model.ScheduleStatusStopped)

	patchBody, _ := json.Marshal(dto.UpdateScheduleRequest{
		ExpectedVersion: 1,
		Instructions:    func(s string) *string { return &s }("Try to edit stopped"),
	})
	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(patchBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for stopped schedule, got %d: %s", w.Code, w.Body.String())
	}

	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &errResp)
	if errResp.Error.Code != string(mederrors.RESOURCE_STATE_CONFLICT) {
		t.Errorf("expected error code RESOURCE_STATE_CONFLICT, got %s", errResp.Error.Code)
	}
}

// 20. Update Schedule: Preserves Historical Dose Occurrences
func TestUpdateSchedule_PreservesHistoricalOccurrences(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "pr-upd-006"
	userID := "usr-upd-006"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Mai Hist",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "key-upd-create-06", dto.CreateScheduleRequest{
		MedicationName: "Chronic Med",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-01",
		},
	})

	// Manually mark one past dose occurrence as TAKEN
	repo.mu.Lock()
	for i := range repo.occurrences {
		if repo.occurrences[i].ScheduleID == created.ScheduleID {
			repo.occurrences[i].Status = model.OccurrenceStatusTaken
			repo.occurrences[i].ScheduledAt = time.Now().UTC().Add(-24 * time.Hour)
			break
		}
	}
	repo.mu.Unlock()

	// Update schedule to new time 20:00
	patchBody, _ := json.Marshal(dto.UpdateScheduleRequest{
		ExpectedVersion: 1,
		Recurrence: &dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"20:00"},
			StartDate:  "2026-11-01",
		},
	})
	req := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/profiles/%s/medication-schedules/%s", profileID, created.ScheduleID), bytes.NewReader(patchBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	// Verify that the historical TAKEN occurrence is still in DB and intact
	repo.mu.RLock()
	var foundTaken bool
	for _, occ := range repo.occurrences {
		if occ.ScheduleID == created.ScheduleID && occ.Status == model.OccurrenceStatusTaken {
			foundTaken = true
			if occ.ScheduleVersion != 1 {
				t.Errorf("historical occurrence version changed! Expected 1, got %d", occ.ScheduleVersion)
			}
			break
		}
	}
	repo.mu.RUnlock()

	if !foundTaken {
		t.Fatalf("historical TAKEN occurrence was unexpectedly deleted or modified!")
	}
}

// Tests for Flow 02: List Medication Schedules for a Profile (GET /v1/profiles/:profileId/medication-schedules)

func TestListSchedules_HappyPath_MultiItems(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "11111111-1111-1111-1111-111111111111"
	userID := "usr-owner-list-1"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)

	// Create 3 schedules
	for i := 1; i <= 3; i++ {
		_, err := svc.CreateSchedule(context.Background(), userID, profileID, fmt.Sprintf("idemp-list-%d", i), dto.CreateScheduleRequest{
			MedicationName: fmt.Sprintf("Medication %d", i),
			Instructions:   fmt.Sprintf("Instruction %d", i),
			Recurrence: dto.RecurrenceRule{
				Type:       "DAILY",
				LocalTimes: []string{"08:00"},
				StartDate:  "2026-11-10",
			},
		})
		if err != nil {
			t.Fatalf("failed to create schedule %d: %v", i, err)
		}
		time.Sleep(2 * time.Millisecond)
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), nil)
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items      []dto.ScheduleDetailResponse `json:"items"`
			Pagination dto.PaginationMeta           `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	if len(resp.Data.Items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(resp.Data.Items))
	}
	if resp.Data.Pagination.TotalItems != 3 {
		t.Errorf("expected TotalItems 3, got %d", resp.Data.Pagination.TotalItems)
	}
	if resp.Data.Pagination.Page != 1 {
		t.Errorf("expected Page 1, got %d", resp.Data.Pagination.Page)
	}
	if resp.Data.Pagination.TotalPages != 1 {
		t.Errorf("expected TotalPages 1, got %d", resp.Data.Pagination.TotalPages)
	}
	if resp.Data.Pagination.HasMore {
		t.Errorf("expected HasMore false, got true")
	}

	item := resp.Data.Items[0]
	if item.MedicationName != "Medication 3" {
		t.Errorf("expected newest item first ('Medication 3'), got '%s'", item.MedicationName)
	}
	if item.Status != "ACTIVE" {
		t.Errorf("expected status ACTIVE, got %s", item.Status)
	}
	if item.Version != 1 {
		t.Errorf("expected version 1, got %d", item.Version)
	}
	if item.EffectivePeriod.StartDate != "2026-11-10" {
		t.Errorf("expected effective_period.start_date '2026-11-10', got %s", item.EffectivePeriod.StartDate)
	}
}

func TestListSchedules_EmptyResult(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "22222222-2222-2222-2222-222222222222"
	userID := "usr-owner-empty"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Empty Schedule Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), nil)
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items      []dto.ScheduleDetailResponse `json:"items"`
			Pagination dto.PaginationMeta           `json:"pagination"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	if resp.Data.Items == nil {
		t.Fatalf("expected empty non-nil slice, got nil")
	}
	if len(resp.Data.Items) != 0 {
		t.Fatalf("expected 0 items, got %d", len(resp.Data.Items))
	}
	if resp.Data.Pagination.TotalItems != 0 {
		t.Errorf("expected TotalItems 0, got %d", resp.Data.Pagination.TotalItems)
	}
	if resp.Data.Pagination.TotalPages != 0 {
		t.Errorf("expected TotalPages 0, got %d", resp.Data.Pagination.TotalPages)
	}
	if resp.Data.Pagination.HasMore {
		t.Errorf("expected HasMore false, got true")
	}
}

func TestListSchedules_Pagination(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "33333333-3333-3333-3333-333333333333"
	userID := "usr-owner-page"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Paged Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	for i := 1; i <= 5; i++ {
		_, _ = svc.CreateSchedule(context.Background(), userID, profileID, fmt.Sprintf("idemp-page-%d", i), dto.CreateScheduleRequest{
			MedicationName: fmt.Sprintf("PageMed %d", i),
			Recurrence: dto.RecurrenceRule{
				Type:       "DAILY",
				LocalTimes: []string{"09:00"},
				StartDate:  "2026-11-10",
			},
		})
		time.Sleep(2 * time.Millisecond)
	}

	type pageCheck struct {
		page        int
		limit       int
		expectItems int
		expectTotal int
		expectPages int
		expectMore  bool
	}

	checks := []pageCheck{
		{page: 1, limit: 2, expectItems: 2, expectTotal: 5, expectPages: 3, expectMore: true},
		{page: 2, limit: 2, expectItems: 2, expectTotal: 5, expectPages: 3, expectMore: true},
		{page: 3, limit: 2, expectItems: 1, expectTotal: 5, expectPages: 3, expectMore: false},
		{page: 4, limit: 2, expectItems: 0, expectTotal: 5, expectPages: 3, expectMore: false},
	}

	for _, tc := range checks {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules?page=%d&limit=%d", profileID, tc.page, tc.limit), nil)
		req.Header.Set("X-Test-User-ID", userID)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("page %d: expected 200, got %d", tc.page, w.Code)
		}

		var resp struct {
			Data struct {
				Items      []dto.ScheduleDetailResponse `json:"items"`
				Pagination dto.PaginationMeta           `json:"pagination"`
			} `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)

		if len(resp.Data.Items) != tc.expectItems {
			t.Errorf("page %d: expected %d items, got %d", tc.page, tc.expectItems, len(resp.Data.Items))
		}
		if resp.Data.Pagination.TotalItems != tc.expectTotal {
			t.Errorf("page %d: expected TotalItems %d, got %d", tc.page, tc.expectTotal, resp.Data.Pagination.TotalItems)
		}
		if resp.Data.Pagination.TotalPages != tc.expectPages {
			t.Errorf("page %d: expected TotalPages %d, got %d", tc.page, tc.expectPages, resp.Data.Pagination.TotalPages)
		}
		if resp.Data.Pagination.HasMore != tc.expectMore {
			t.Errorf("page %d: expected HasMore %v, got %v", tc.page, tc.expectMore, resp.Data.Pagination.HasMore)
		}
	}
}

func TestListSchedules_StatusFilter(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "44444444-4444-4444-4444-444444444444"
	userID := "usr-owner-filter"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Filter Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	res1, _ := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-filter-1", dto.CreateScheduleRequest{
		MedicationName: "Active Med 1",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})
	_, _ = svc.CreateSchedule(context.Background(), userID, profileID, "idemp-filter-2", dto.CreateScheduleRequest{
		MedicationName: "Active Med 2",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"12:00"},
			StartDate:  "2026-11-10",
		},
	})
	_ = repo.UpdateScheduleStatus(context.Background(), res1.ScheduleID, model.ScheduleStatusStopped)

	// Filter ACTIVE
	reqActive := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules?status=ACTIVE", profileID), nil)
	reqActive.Header.Set("X-Test-User-ID", userID)
	wActive := httptest.NewRecorder()
	router.ServeHTTP(wActive, reqActive)

	if wActive.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", wActive.Code)
	}
	var respActive struct {
		Data struct {
			Items []dto.ScheduleDetailResponse `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wActive.Body.Bytes(), &respActive)
	if len(respActive.Data.Items) != 1 {
		t.Fatalf("expected 1 active item, got %d", len(respActive.Data.Items))
	}
	if respActive.Data.Items[0].MedicationName != "Active Med 2" {
		t.Errorf("expected 'Active Med 2', got '%s'", respActive.Data.Items[0].MedicationName)
	}

	// Filter STOPPED
	reqStopped := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules?status=STOPPED", profileID), nil)
	reqStopped.Header.Set("X-Test-User-ID", userID)
	wStopped := httptest.NewRecorder()
	router.ServeHTTP(wStopped, reqStopped)

	if wStopped.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", wStopped.Code)
	}
	var respStopped struct {
		Data struct {
			Items []dto.ScheduleDetailResponse `json:"items"`
		} `json:"data"`
	}
	_ = json.Unmarshal(wStopped.Body.Bytes(), &respStopped)
	if len(respStopped.Data.Items) != 1 {
		t.Fatalf("expected 1 stopped item, got %d", len(respStopped.Data.Items))
	}
	if respStopped.Data.Items[0].MedicationName != "Active Med 1" {
		t.Errorf("expected 'Active Med 1', got '%s'", respStopped.Data.Items[0].MedicationName)
	}

	// Filter INVALID
	reqInvalid := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules?status=INVALID_STATUS", profileID), nil)
	reqInvalid.Header.Set("X-Test-User-ID", userID)
	wInvalid := httptest.NewRecorder()
	router.ServeHTTP(wInvalid, reqInvalid)

	if wInvalid.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for invalid status filter, got %d", wInvalid.Code)
	}
}

func TestListSchedules_AccessDenied(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "55555555-5555-5555-5555-555555555555"
	ownerID := "usr-real-owner"
	attackerID := "usr-attacker-list"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: ownerID,
		DisplayName:    "Victim Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules", profileID), nil)
	req.Header.Set("X-Test-User-ID", attackerID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden, got %d: %s", w.Code, w.Body.String())
	}
}

func TestListSchedules_NotFound_Profile(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	// Non-existent valid UUID
	req := httptest.NewRequest(http.MethodGet, "/profiles/99999999-9999-9999-9999-999999999999/medication-schedules", nil)
	req.Header.Set("X-Test-User-ID", "any-user")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found, got %d: %s", w.Code, w.Body.String())
	}

	// Invalid format UUID
	reqInvalidUUID := httptest.NewRequest(http.MethodGet, "/profiles/invalid-uuid-format/medication-schedules", nil)
	reqInvalidUUID.Header.Set("X-Test-User-ID", "any-user")

	wInvalidUUID := httptest.NewRecorder()
	router.ServeHTTP(wInvalidUUID, reqInvalidUUID)

	if wInvalidUUID.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for invalid UUID profile format, got %d: %s", wInvalidUUID.Code, wInvalidUUID.Body.String())
	}
}

func TestListSchedules_MissingAuth(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	req := httptest.NewRequest(http.MethodGet, "/profiles/11111111-1111-1111-1111-111111111111/medication-schedules", nil)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d: %s", w.Code, w.Body.String())
	}
}

func TestListSchedules_InvalidPaginationParams(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "66666666-6666-6666-6666-666666666666"
	userID := "usr-owner-invalid-params"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	invalidQueries := []string{
		"?page=0",
		"?page=-1",
		"?page=abc",
		"?limit=0",
		"?limit=-5",
		"?limit=xyz",
	}

	for _, q := range invalidQueries {
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/profiles/%s/medication-schedules%s", profileID, q), nil)
		req.Header.Set("X-Test-User-ID", userID)

		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("query %s: expected 422 Unprocessable Entity, got %d: %s", q, w.Code, w.Body.String())
		}
	}
}

// Tests for Flow 02: Stop Medication Schedule (POST /v1/profiles/:profileId/medication-schedules/:scheduleId/stop)

func TestStopSchedule_HappyPath(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "11111111-1111-1111-1111-111111111111"
	userID := "usr-owner-stop-1"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, err := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-create-stop-1", dto.CreateScheduleRequest{
		MedicationName: "Metformin 500mg",
		Instructions:   "Take with meal",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})
	if err != nil {
		t.Fatalf("failed to create schedule: %v", err)
	}

	stopBody, _ := json.Marshal(dto.StopScheduleRequest{
		ExpectedVersion: 1,
	})

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)
	req.Header.Set("Idempotency-Key", "idemp-stop-key-1")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Success bool                     `json:"success"`
		Message string                   `json:"message"`
		Data    dto.StopScheduleResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal stop response: %v", err)
	}

	if resp.Message != "MEDICATION_SCHEDULE_STOPPED" {
		t.Errorf("expected message MEDICATION_SCHEDULE_STOPPED, got %s", resp.Message)
	}
	if resp.Data.Status != "STOPPED" {
		t.Errorf("expected status STOPPED, got %s", resp.Data.Status)
	}
	if resp.Data.Version != 2 {
		t.Errorf("expected version 2, got %d", resp.Data.Version)
	}
	if resp.Data.ReminderStatus == nil || resp.Data.ReminderStatus.Enabled {
		t.Errorf("expected reminder_status.enabled to be false, got %+v", resp.Data.ReminderStatus)
	}

	// Verify Detail endpoint reflects STOPPED state
	detail, err := svc.GetScheduleDetail(context.Background(), userID, profileID, created.ScheduleID)
	if err != nil {
		t.Fatalf("GetScheduleDetail failed: %v", err)
	}
	if detail.Status != "STOPPED" {
		t.Errorf("expected detail status STOPPED, got %s", detail.Status)
	}
	if detail.Version != 2 {
		t.Errorf("expected detail version 2, got %d", detail.Version)
	}
}

func TestStopSchedule_Idempotency_SamePayload(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "22222222-2222-2222-2222-222222222222"
	userID := "usr-owner-stop-idemp"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-stop-init", dto.CreateScheduleRequest{
		MedicationName: "Paracetamol 500mg",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	stopBody, _ := json.Marshal(dto.StopScheduleRequest{
		ExpectedVersion: 1,
	})

	idempKey := "idemp-stop-key-replay"

	// First stop request
	req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	req1.Header.Set("Idempotency-Key", idempKey)

	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("first stop request failed: %d: %s", w1.Code, w1.Body.String())
	}

	// Replay exact same request with same idempotency key
	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	req2.Header.Set("Idempotency-Key", idempKey)

	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("replay stop request failed: %d: %s", w2.Code, w2.Body.String())
	}

	var resp1, resp2 struct {
		Data dto.StopScheduleResponse `json:"data"`
	}
	_ = json.Unmarshal(w1.Body.Bytes(), &resp1)
	_ = json.Unmarshal(w2.Body.Bytes(), &resp2)

	if resp2.Data.Version != resp1.Data.Version {
		t.Errorf("expected version to remain %d on replay, got %d", resp1.Data.Version, resp2.Data.Version)
	}
	if resp2.Data.OperationID != resp1.Data.OperationID {
		t.Errorf("expected operation_id %s, got %s", resp1.Data.OperationID, resp2.Data.OperationID)
	}
}

func TestStopSchedule_Idempotency_KeyReused_DiffPayload(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "33333333-3333-3333-3333-333333333333"
	userID := "usr-owner-stop-diff"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-stop-diff-init", dto.CreateScheduleRequest{
		MedicationName: "Ibuprofen 400mg",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	idempKey := "idemp-stop-reused-key"

	// First stop call
	body1, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 1})
	req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(body1))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	req1.Header.Set("Idempotency-Key", idempKey)

	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("first stop failed: %d", w1.Code)
	}

	// Reused key with different payload (e.g. stopped_at specified)
	stoppedAt := "2026-11-10T12:00:00Z"
	body2, _ := json.Marshal(dto.StopScheduleRequest{
		ExpectedVersion: 1,
		StoppedAt:       &stoppedAt,
	})
	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(body2))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	req2.Header.Set("Idempotency-Key", idempKey)

	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on reused key with diff payload, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestStopSchedule_VersionConflict(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "44444444-4444-4444-4444-444444444444"
	userID := "usr-owner-stop-ver"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-stop-ver-init", dto.CreateScheduleRequest{
		MedicationName: "Aspirin 81mg",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	// Stale expected_version (e.g. 99 instead of 1)
	stopBody, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 99})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for stale expected_version, got %d: %s", w.Code, w.Body.String())
	}
}

func TestStopSchedule_AlreadyStopped_Conflict(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "55555555-5555-5555-5555-555555555555"
	userID := "usr-owner-stop-twice"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-stop-twice-init", dto.CreateScheduleRequest{
		MedicationName: "Atorvastatin 20mg",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"20:00"},
			StartDate:  "2026-11-10",
		},
	})

	// Stop the schedule successfully (version becomes 2)
	stopBody1, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 1})
	req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody1))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	req1.Header.Set("Idempotency-Key", "key-first-stop")

	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected first stop to succeed, got %d", w1.Code)
	}

	// Attempt to stop the already stopped schedule with new expected_version = 2 and new key
	stopBody2, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 2})
	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody2))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	req2.Header.Set("Idempotency-Key", "key-second-stop")

	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when stopping an already STOPPED schedule, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestStopSchedule_PreservesHistoricalOccurrences(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "66666666-6666-6666-6666-666666666666"
	userID := "usr-owner-stop-history"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Patient",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-stop-hist-init", dto.CreateScheduleRequest{
		MedicationName: "Losartan 50mg",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	// Manually mark one past dose occurrence as TAKEN
	repo.mu.Lock()
	for i := range repo.occurrences {
		if repo.occurrences[i].ScheduleID == created.ScheduleID {
			repo.occurrences[i].Status = model.OccurrenceStatusTaken
			repo.occurrences[i].ScheduledAt = time.Now().UTC().Add(-24 * time.Hour)
			break
		}
	}
	repo.mu.Unlock()

	// Stop schedule
	stopBody, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 1})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", w.Code, w.Body.String())
	}

	// Verify that the historical TAKEN occurrence is still in DB and intact
	repo.mu.RLock()
	var foundTaken bool
	var foundFuturePending bool
	now := time.Now().UTC()
	for _, occ := range repo.occurrences {
		if occ.ScheduleID == created.ScheduleID {
			if occ.Status == model.OccurrenceStatusTaken {
				foundTaken = true
			}
			if occ.Status == model.OccurrenceStatusPending && occ.ScheduledAt.After(now) {
				foundFuturePending = true
			}
		}
	}
	repo.mu.RUnlock()

	if !foundTaken {
		t.Fatalf("historical TAKEN occurrence was unexpectedly deleted!")
	}
	if foundFuturePending {
		t.Fatalf("future PENDING occurrences were NOT cleaned up after stop!")
	}
}

func TestStopSchedule_AccessDenied(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "77777777-7777-7777-7777-777777777777"
	ownerID := "usr-real-owner-stop"
	attackerID := "usr-attacker-stop"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: ownerID,
		DisplayName:    "Victim Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), ownerID, profileID, "idemp-stop-auth-init", dto.CreateScheduleRequest{
		MedicationName: "Target Med",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	stopBody, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 1})
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(stopBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", attackerID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden, got %d: %s", w.Code, w.Body.String())
	}
}

func TestStopSchedule_NotFound(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "88888888-8888-8888-8888-888888888888"
	userID := "usr-owner-stop-notfound"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	stopBody, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 1})
	// Non-existent schedule
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/00000000-0000-0000-0000-000000000000/stop", profileID), bytes.NewReader(stopBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", userID)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found, got %d: %s", w.Code, w.Body.String())
	}
}

func TestStopSchedule_MissingAuth(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	stopBody, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 1})
	req := httptest.NewRequest(http.MethodPost, "/profiles/11111111-1111-1111-1111-111111111111/medication-schedules/22222222-2222-2222-2222-222222222222/stop", bytes.NewReader(stopBody))
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d: %s", w.Code, w.Body.String())
	}
}

func TestStopSchedule_ValidationErrors(t *testing.T) {
	repo := newMockMedicationRepo()
	router := setupTestServer(repo)

	profileID := "99999999-9999-9999-9999-999999999999"
	userID := "usr-owner-stop-val"
	_ = repo.CreateProfile(context.Background(), &model.Profile{
		ID:             profileID,
		OwnerAccountID: userID,
		DisplayName:    "Test Profile",
		Timezone:       "Asia/Ho_Chi_Minh",
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	})

	svc := service.NewMedicationService(repo)
	created, _ := svc.CreateSchedule(context.Background(), userID, profileID, "idemp-stop-val-init", dto.CreateScheduleRequest{
		MedicationName: "Test Med",
		Recurrence: dto.RecurrenceRule{
			Type:       "DAILY",
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-11-10",
		},
	})

	// Case 1: expected_version <= 0
	bodyZeroVer, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 0})
	req1 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(bodyZeroVer))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Test-User-ID", userID)
	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)

	if w1.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for expected_version=0, got %d", w1.Code)
	}

	// Case 2: malformed stopped_at timestamp
	badTime := "not-a-timestamp"
	bodyBadTime, _ := json.Marshal(dto.StopScheduleRequest{ExpectedVersion: 1, StoppedAt: &badTime})
	req2 := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/profiles/%s/medication-schedules/%s/stop", profileID, created.ScheduleID), bytes.NewReader(bodyBadTime))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Test-User-ID", userID)
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for bad stopped_at, got %d", w2.Code)
	}
}
