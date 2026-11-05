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

	m.schedules[schedule.ID] = schedule
	m.revisions[rev.ID] = rev
	m.occurrences = append(m.occurrences, occurrences...)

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
			c.Set("userID", userID)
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
