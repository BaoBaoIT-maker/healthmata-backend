package medication_test

import (
	"bytes"
	"context"
	"encoding/json"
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

// mockDoseRepository extends mockMedicationRepository in memory for Flow 03 unit tests.
type mockDoseRepository struct {
	*mockMedicationRepository
	events []model.DoseEvent
}

func newMockDoseRepo() *mockDoseRepository {
	return &mockDoseRepository{
		mockMedicationRepository: newMockMedicationRepo(),
		events:                   make([]model.DoseEvent, 0),
	}
}

func (m *mockDoseRepository) ListTodayOccurrences(_ context.Context, profileID string, startUTC, endUTC time.Time) ([]repository.TodayOccurrenceRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	rows := make([]repository.TodayOccurrenceRow, 0)
	for _, occ := range m.occurrences {
		if occ.ProfileID != profileID {
			continue
		}
		if occ.ScheduledAt.Before(startUTC) || !occ.ScheduledAt.Before(endUTC) {
			continue
		}
		medName, instructions := m.findScheduleSnapshotLocked(occ.ScheduleID, occ.ScheduleVersion)
		var latest *model.DoseEvent
		for i := len(m.events) - 1; i >= 0; i-- {
			if m.events[i].OccurrenceID == occ.ID {
				ev := m.events[i]
				latest = &ev
				break
			}
		}
		rows = append(rows, repository.TodayOccurrenceRow{
			Occurrence:   occ,
			MedName:      medName,
			Instructions: instructions,
			CurrentEvent: latest,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].Occurrence.ScheduledAt.Before(rows[j].Occurrence.ScheduledAt)
	})
	return rows, nil
}

func (m *mockDoseRepository) FindOccurrenceDetail(_ context.Context, profileID, occurrenceID string) (*repository.OccurrenceDetailRow, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, occ := range m.occurrences {
		if occ.ID == occurrenceID && occ.ProfileID == profileID {
			medName, instructions := m.findScheduleSnapshotLocked(occ.ScheduleID, occ.ScheduleVersion)
			events := make([]model.DoseEvent, 0)
			for i := len(m.events) - 1; i >= 0; i-- {
				if m.events[i].OccurrenceID == occ.ID {
					events = append(events, m.events[i])
				}
			}
			return &repository.OccurrenceDetailRow{
				Occurrence:   occ,
				MedName:      medName,
				Instructions: instructions,
				Events:       events,
			}, nil
		}
	}
	return nil, mederrors.ErrOccurrenceNotFound
}

func (m *mockDoseRepository) RecordDoseEventTx(_ context.Context, params repository.RecordDoseEventParams) (*dto.RecordDoseEventResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	occIdx := -1
	for i := range m.occurrences {
		if m.occurrences[i].ID == params.OccurrenceID && m.occurrences[i].ProfileID == params.ProfileID {
			occIdx = i
			break
		}
	}
	if occIdx < 0 {
		return nil, mederrors.ErrOccurrenceNotFound
	}
	if op, exists := m.operations[params.ActorAccountID+":"+params.OperationID]; exists {
		if op.PayloadHash != params.PayloadHash {
			return nil, mederrors.ErrOperationKeyReused
		}
		var cached dto.RecordDoseEventResponse
		_ = json.Unmarshal(op.ResponsePayload, &cached)
		return &cached, nil
	}
	if m.occurrences[occIdx].Version != params.ExpectedVersion {
		return nil, mederrors.ErrVersionConflict
	}

	var latestEventID string
	for i := len(m.events) - 1; i >= 0; i-- {
		if m.events[i].OccurrenceID == params.OccurrenceID {
			latestEventID = m.events[i].ID
			break
		}
	}

	nextStatus, err := repository.ResolveNextOccurrenceStatus(m.occurrences[occIdx].Status, latestEventID, params)
	if err != nil {
		return nil, err
	}

	ev := model.DoseEvent{
		ID:              params.EventID,
		OccurrenceID:    params.OccurrenceID,
		ProfileID:       params.ProfileID,
		OperationID:     params.OperationID,
		ActorAccountID:  params.ActorAccountID,
		EventType:       params.EventType,
		ReportedTakenAt: params.ReportedTakenAt,
		RecordedAt:      params.NowUTC,
		TargetEventID:   params.TargetEventID,
		Note:            params.Note,
	}
	m.events = append(m.events, ev)
	m.occurrences[occIdx].Status = nextStatus
	m.occurrences[occIdx].Version++

	var reportedStr *string
	if params.ReportedTakenAt != nil {
		s := params.ReportedTakenAt.UTC().Format(time.RFC3339)
		reportedStr = &s
	}

	resp := &dto.RecordDoseEventResponse{
		OperationID:       params.OperationID,
		OperationStatus:   model.OperationStatusSucceeded,
		ProfileID:         params.ProfileID,
		OccurrenceID:      params.OccurrenceID,
		EventID:           params.EventID,
		ActorAccountID:    params.ActorAccountID,
		OccurrenceVersion: m.occurrences[occIdx].Version,
		ScheduledAt:       m.occurrences[occIdx].ScheduledAt.UTC().Format(time.RFC3339),
		ReportedTakenAt:   reportedStr,
		RecordedAt:        params.NowUTC.UTC().Format(time.RFC3339),
		ReportStatus:      repository.ReportStatusForOccurrence(nextStatus),
		TargetEventID:     params.TargetEventID,
	}
	respBytes, _ := json.Marshal(resp)
	m.operations[params.ActorAccountID+":"+params.OperationID] = &model.Operation{
		ID:              params.OperationID,
		ActorAccountID:  params.ActorAccountID,
		ResourceScope:   model.ResourceScopeDoseOccurrence,
		CommandType:     model.CommandRecordDoseEvent,
		PayloadHash:     params.PayloadHash,
		Status:          model.OperationStatusSucceeded,
		ResponsePayload: respBytes,
		CreatedAt:       params.NowUTC,
	}
	return resp, nil
}

func (m *mockDoseRepository) ListDoseHistory(
	_ context.Context,
	profileID string,
	startUTC, endUTC time.Time,
	cursorTime *time.Time,
	cursorID string,
	limit int,
) ([]dto.DoseHistoryItem, *string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	filtered := make([]model.DoseEvent, 0)
	for _, ev := range m.events {
		if ev.ProfileID != profileID {
			continue
		}
		if ev.RecordedAt.Before(startUTC) || !ev.RecordedAt.Before(endUTC) {
			continue
		}
		if cursorTime != nil && cursorID != "" {
			if ev.RecordedAt.After(*cursorTime) || (ev.RecordedAt.Equal(*cursorTime) && ev.ID >= cursorID) {
				continue
			}
		}
		filtered = append(filtered, ev)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].RecordedAt.Equal(filtered[j].RecordedAt) {
			return filtered[i].ID > filtered[j].ID
		}
		return filtered[i].RecordedAt.After(filtered[j].RecordedAt)
	})

	items := make([]dto.DoseHistoryItem, 0, limit)
	for i, ev := range filtered {
		if i == limit {
			last := filtered[i-1]
			cur := repository.EncodeHistoryCursor(last.RecordedAt, last.ID)
			return items, &cur, true, nil
		}
		var occ model.DoseOccurrence
		for _, o := range m.occurrences {
			if o.ID == ev.OccurrenceID {
				occ = o
				break
			}
		}
		medName, _ := m.findScheduleSnapshotLocked(occ.ScheduleID, occ.ScheduleVersion)
		var repStr *string
		if ev.ReportedTakenAt != nil {
			s := ev.ReportedTakenAt.UTC().Format(time.RFC3339)
			repStr = &s
		}
		items = append(items, dto.DoseHistoryItem{
			EventID:         ev.ID,
			OccurrenceID:    ev.OccurrenceID,
			ScheduleID:      occ.ScheduleID,
			ScheduleVersion: occ.ScheduleVersion,
			MedicationName:  medName,
			ScheduledAt:     occ.ScheduledAt.UTC().Format(time.RFC3339),
			Timezone:        occ.Timezone,
			ActorAccountID:  ev.ActorAccountID,
			Type:            ev.EventType,
			ReportedTakenAt: repStr,
			RecordedAt:      ev.RecordedAt.UTC().Format(time.RFC3339),
			TargetEventID:   ev.TargetEventID,
			Note:            ev.Note,
		})
	}
	return items, nil, false, nil
}

func (m *mockDoseRepository) findScheduleSnapshotLocked(scheduleID string, version int) (string, string) {
	for _, rev := range m.revisions {
		if rev.ScheduleID == scheduleID && rev.Version == version {
			return rev.MedicationName, rev.Instructions
		}
	}
	return "Medication", ""
}

func setupDoseTestRouter(repo *mockDoseRepository) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	svc := service.NewMedicationServiceWithDose(repo, repo)
	authMW := func(c *gin.Context) {
		actor := c.GetHeader("X-Test-Actor")
		if actor != "" {
			c.Set(handler.ContextKeyUserID, actor)
		}
		c.Next()
	}
	medication.RegisterRoutes(r, handler.NewMedicationHandler(svc), authMW)
	medication.RegisterDoseRoutesWithLimiters(r, handler.NewDoseHandler(svc), authMW, nil, nil)
	return r
}

func doJSONReq(r *gin.Engine, method, path, actor, idempKey string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if actor != "" {
		req.Header.Set("X-Test-Actor", actor)
	}
	if idempKey != "" {
		req.Header.Set("Idempotency-Key", idempKey)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestFlow03_TodayDoseEventsHistoryAndOperations(t *testing.T) {
	repo := newMockDoseRepo()
	ownerID := "11111111-1111-4111-8111-111111111111"
	otherID := "22222222-2222-4222-8222-222222222222"
	profileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	scheduleID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"

	repo.profiles[profileID] = &model.Profile{
		ID:             profileID,
		OwnerAccountID: ownerID,
		DisplayName:    "Patient Mai",
		Timezone:       "Asia/Ho_Chi_Minh",
	}
	repo.revisions[scheduleID+":v1"] = &model.ScheduleRevision{
		ID:             "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
		ScheduleID:     scheduleID,
		Version:        1,
		MedicationName: "Amlodipine 5mg",
		Instructions:   "1 tablet after breakfast",
	}

	nowUTC := time.Now().UTC().Truncate(time.Second)
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	todayStr := nowUTC.In(loc).Format("2006-01-02")

	occID := "occ_today_01"
	repo.occurrences = append(repo.occurrences, model.DoseOccurrence{
		ID:              occID,
		ScheduleID:      scheduleID,
		ScheduleVersion: 1,
		ProfileID:       profileID,
		ScheduledAt:     nowUTC.Add(-30 * time.Minute),
		Timezone:        "Asia/Ho_Chi_Minh",
		Status:          model.OccurrenceStatusPending,
		Version:         1,
	})

	r := setupDoseTestRouter(repo)

	// 1. Cross-user access denied on /today (QA-01C)
	recDenied := doJSONReq(r, http.MethodGet, "/profiles/"+profileID+"/today?date="+todayStr, otherID, "", nil)
	if recDenied.Code != http.StatusForbidden {
		t.Fatalf("expected 403 ACCESS_DENIED, got %d", recDenied.Code)
	}

	// 2. GET /today returns unconfirmed occurrence (QA-01A)
	recToday := doJSONReq(r, http.MethodGet, "/profiles/"+profileID+"/today?date="+todayStr, ownerID, "", nil)
	if recToday.Code != http.StatusOK {
		t.Fatalf("expected 200 on /today, got %d: %s", recToday.Code, recToday.Body.String())
	}
	var todayResp struct {
		Data dto.TodayResponse `json:"data"`
	}
	_ = json.Unmarshal(recToday.Body.Bytes(), &todayResp)
	if todayResp.Data.Summary.Total != 1 || todayResp.Data.Summary.Unconfirmed != 1 {
		t.Fatalf("expected 1 total / 1 unconfirmed, got %+v", todayResp.Data.Summary)
	}

	// 3. POST /events CONFIRM_TAKEN with Idempotency-Key (QA-01A / QA-01B)
	takenAt := nowUTC.Add(-15 * time.Minute).Format(time.RFC3339)
	opKey := "12345678-1234-4123-8123-123456789012"
	recConfirm := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, opKey, dto.RecordDoseEventRequest{
		Type:            model.DoseEventConfirmTaken,
		ExpectedVersion: 1,
		ReportedTakenAt: &takenAt,
	})
	if recConfirm.Code != http.StatusCreated {
		t.Fatalf("expected 201 on confirm, got %d: %s", recConfirm.Code, recConfirm.Body.String())
	}
	var confirmResp struct {
		Data dto.RecordDoseEventResponse `json:"data"`
	}
	_ = json.Unmarshal(recConfirm.Body.Bytes(), &confirmResp)
	if confirmResp.Data.OccurrenceVersion != 2 || confirmResp.Data.ReportStatus != model.ReportStatusConfirmed {
		t.Fatalf("unexpected confirm response: %+v", confirmResp.Data)
	}

	// 4. Retry exact same Idempotency-Key returns same event without bumping version (QA-01B / QA-01D)
	recRetry := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, opKey, dto.RecordDoseEventRequest{
		Type:            model.DoseEventConfirmTaken,
		ExpectedVersion: 1,
		ReportedTakenAt: &takenAt,
	})
	if recRetry.Code != http.StatusCreated {
		t.Fatalf("expected 201 on idempotent retry, got %d", recRetry.Code)
	}
	var retryResp struct {
		Data dto.RecordDoseEventResponse `json:"data"`
	}
	_ = json.Unmarshal(recRetry.Body.Bytes(), &retryResp)
	if retryResp.Data.EventID != confirmResp.Data.EventID {
		t.Errorf("expected same event_id on retry, got %s vs %s", retryResp.Data.EventID, confirmResp.Data.EventID)
	}

	// 5. Reusing same Idempotency-Key with different payload -> 409 OPERATION_KEY_REUSED
	recTamper := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, opKey, dto.RecordDoseEventRequest{
		Type:            model.DoseEventSkip,
		ExpectedVersion: 1,
	})
	if recTamper.Code != http.StatusConflict {
		t.Errorf("expected 409 OPERATION_KEY_REUSED, got %d", recTamper.Code)
	}

	// 6. Stale expected_version -> 409 VERSION_CONFLICT (QA-01E)
	recStale := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, "op-stale-1", dto.RecordDoseEventRequest{
		Type:            model.DoseEventAmend,
		ExpectedVersion: 1,
		ReportedTakenAt: &takenAt,
		TargetEventID:   &confirmResp.Data.EventID,
	})
	if recStale.Code != http.StatusConflict {
		t.Errorf("expected 409 VERSION_CONFLICT, got %d", recStale.Code)
	}

	// 7. Amend taken dose with version=2 and target_event_id -> 201 (QA-01F)
	amendedAt := nowUTC.Add(-5 * time.Minute).Format(time.RFC3339)
	note := "Took slightly later after meal"
	recAmend := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, "op-amend-1", dto.RecordDoseEventRequest{
		Type:            model.DoseEventAmend,
		ExpectedVersion: 2,
		ReportedTakenAt: &amendedAt,
		TargetEventID:   &confirmResp.Data.EventID,
		Note:            &note,
	})
	if recAmend.Code != http.StatusCreated {
		t.Fatalf("expected 201 on amend, got %d: %s", recAmend.Code, recAmend.Body.String())
	}
	var amendResp struct {
		Data dto.RecordDoseEventResponse `json:"data"`
	}
	_ = json.Unmarshal(recAmend.Body.Bytes(), &amendResp)

	// 8. Future reported_taken_at & ancient reported_taken_at rejected -> 422 VALIDATION_FAILED
	futureAt := nowUTC.Add(30 * time.Minute).Format(time.RFC3339)
	recFuture := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, "op-future", dto.RecordDoseEventRequest{
		Type:            model.DoseEventAmend,
		ExpectedVersion: 3,
		ReportedTakenAt: &futureAt,
		TargetEventID:   &amendResp.Data.EventID,
	})
	if recFuture.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for future reported_taken_at, got %d", recFuture.Code)
	}

	ancientAt := "1990-01-01T00:00:00Z"
	recAncient := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, "op-ancient", dto.RecordDoseEventRequest{
		Type:            model.DoseEventAmend,
		ExpectedVersion: 3,
		ReportedTakenAt: &ancientAt,
		TargetEventID:   &amendResp.Data.EventID,
	})
	if recAncient.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for ancient reported_taken_at, got %d", recAncient.Code)
	}

	// 9. GET /dose-occurrences/:occurrenceId (200 OK with timeline & 404 for wrong profile)
	recOccDetail := doJSONReq(r, http.MethodGet, "/profiles/"+profileID+"/dose-occurrences/"+occID, ownerID, "", nil)
	if recOccDetail.Code != http.StatusOK {
		t.Fatalf("expected 200 on occurrence detail, got %d: %s", recOccDetail.Code, recOccDetail.Body.String())
	}
	var detailResp struct {
		Data dto.OccurrenceDetailResponse `json:"data"`
	}
	_ = json.Unmarshal(recOccDetail.Body.Bytes(), &detailResp)
	if len(detailResp.Data.Events) != 2 {
		t.Errorf("expected 2 events in timeline, got %d", len(detailResp.Data.Events))
	}
	recOccWrongProf := doJSONReq(r, http.MethodGet, "/profiles/"+profileID+"/dose-occurrences/occ_nonexistent", ownerID, "", nil)
	if recOccWrongProf.Code != http.StatusNotFound {
		t.Errorf("expected 404 for missing occurrence, got %d", recOccWrongProf.Code)
	}

	// 10. GET /dose-history page 1 & page 2 using next_cursor (limit=1)
	recHist := doJSONReq(r, http.MethodGet, "/profiles/"+profileID+"/dose-history?limit=1", ownerID, "", nil)
	if recHist.Code != http.StatusOK {
		t.Fatalf("expected 200 on dose-history, got %d: %s", recHist.Code, recHist.Body.String())
	}
	var histResp struct {
		Data dto.DoseHistoryResponse `json:"data"`
	}
	_ = json.Unmarshal(recHist.Body.Bytes(), &histResp)
	if len(histResp.Data.Items) != 1 || !histResp.Data.Pagination.HasMore || histResp.Data.Pagination.NextCursor == nil {
		t.Fatalf("expected 1 history item with next_cursor, got %+v", histResp.Data)
	}
	if histResp.Data.Items[0].Type != model.DoseEventAmend {
		t.Errorf("expected newest history event AMEND, got %s", histResp.Data.Items[0].Type)
	}

	recHistPage2 := doJSONReq(r, http.MethodGet, "/profiles/"+profileID+"/dose-history?limit=1&cursor="+*histResp.Data.Pagination.NextCursor, ownerID, "", nil)
	if recHistPage2.Code != http.StatusOK {
		t.Fatalf("expected 200 on dose-history page 2, got %d", recHistPage2.Code)
	}
	var histPage2 struct {
		Data dto.DoseHistoryResponse `json:"data"`
	}
	_ = json.Unmarshal(recHistPage2.Body.Bytes(), &histPage2)
	if len(histPage2.Data.Items) != 1 || histPage2.Data.Pagination.HasMore || histPage2.Data.Items[0].Type != model.DoseEventConfirmTaken {
		t.Errorf("expected page 2 to return CONFIRM_TAKEN with has_more=false, got %+v", histPage2.Data)
	}

	// 11. UNCONFIRM returns occurrence to PENDING/UNCONFIRMED, then SKIP moves to SKIPPED, then duplicate CONFIRM -> 409 RESOURCE_STATE_CONFLICT
	recUnconfirm := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, "op-unconfirm-1", dto.RecordDoseEventRequest{
		Type:            model.DoseEventUnconfirm,
		ExpectedVersion: 3,
		TargetEventID:   &amendResp.Data.EventID,
	})
	if recUnconfirm.Code != http.StatusCreated {
		t.Fatalf("expected 201 on UNCONFIRM, got %d: %s", recUnconfirm.Code, recUnconfirm.Body.String())
	}
	var unconfirmResp struct {
		Data dto.RecordDoseEventResponse `json:"data"`
	}
	_ = json.Unmarshal(recUnconfirm.Body.Bytes(), &unconfirmResp)
	if unconfirmResp.Data.OccurrenceVersion != 4 || unconfirmResp.Data.ReportStatus != model.ReportStatusUnconfirmed {
		t.Errorf("expected version=4 UNCONFIRMED, got %+v", unconfirmResp.Data)
	}

	recSkip := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, "op-skip-1", dto.RecordDoseEventRequest{
		Type:            model.DoseEventSkip,
		ExpectedVersion: 4,
	})
	if recSkip.Code != http.StatusCreated {
		t.Fatalf("expected 201 on SKIP after UNCONFIRM, got %d: %s", recSkip.Code, recSkip.Body.String())
	}

	recDupConfirm := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/"+occID+"/events", ownerID, "op-confirm-after-skip", dto.RecordDoseEventRequest{
		Type:            model.DoseEventConfirmTaken,
		ExpectedVersion: 5,
	})
	if recDupConfirm.Code != http.StatusConflict {
		t.Errorf("expected 409 RESOURCE_STATE_CONFLICT on CONFIRM_TAKEN when already SKIPPED, got %d", recDupConfirm.Code)
	}

	// 12. Timing window checks: too early (> 2h ahead) & too old (> 7d ago) -> 422 VALIDATION_FAILED
	repo.occurrences = append(repo.occurrences,
		model.DoseOccurrence{ID: "occ_too_early", ScheduleID: scheduleID, ScheduleVersion: 1, ProfileID: profileID, ScheduledAt: nowUTC.Add(4 * time.Hour), Timezone: "Asia/Ho_Chi_Minh", Status: model.OccurrenceStatusPending, Version: 1},
		model.DoseOccurrence{ID: "occ_too_old", ScheduleID: scheduleID, ScheduleVersion: 1, ProfileID: profileID, ScheduledAt: nowUTC.Add(-8 * 24 * time.Hour), Timezone: "Asia/Ho_Chi_Minh", Status: model.OccurrenceStatusPending, Version: 1},
		model.DoseOccurrence{ID: "occ_concurrent", ScheduleID: scheduleID, ScheduleVersion: 1, ProfileID: profileID, ScheduledAt: nowUTC.Add(-10 * time.Minute), Timezone: "Asia/Ho_Chi_Minh", Status: model.OccurrenceStatusPending, Version: 1},
	)
	if recEarly := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/occ_too_early/events", ownerID, "op-early", dto.RecordDoseEventRequest{Type: model.DoseEventConfirmTaken, ExpectedVersion: 1}); recEarly.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for >2h early confirm, got %d", recEarly.Code)
	}
	if recOld := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/occ_too_old/events", ownerID, "op-old", dto.RecordDoseEventRequest{Type: model.DoseEventConfirmTaken, ExpectedVersion: 1}); recOld.Code != http.StatusUnprocessableEntity {
		t.Errorf("expected 422 for >7d old confirm, got %d", recOld.Code)
	}

	// 13. Concurrent duplicate Idempotency-Key returns same 201 response (QA-01B)
	var wg sync.WaitGroup
	concurrentCodes := make([]int, 2)
	concurrentEventIDs := make([]string, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := doJSONReq(r, http.MethodPost, "/profiles/"+profileID+"/dose-occurrences/occ_concurrent/events", ownerID, "op-concurrent-key", dto.RecordDoseEventRequest{
				Type:            model.DoseEventConfirmTaken,
				ExpectedVersion: 1,
			})
			concurrentCodes[idx] = rec.Code
			var resp struct {
				Data dto.RecordDoseEventResponse `json:"data"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			concurrentEventIDs[idx] = resp.Data.EventID
		}(i)
	}
	wg.Wait()
	if concurrentCodes[0] != http.StatusCreated || concurrentCodes[1] != http.StatusCreated || concurrentEventIDs[0] == "" || concurrentEventIDs[0] != concurrentEventIDs[1] {
		t.Errorf("expected concurrent duplicate key to return 201 with identical event_id, got codes=%v events=%v", concurrentCodes, concurrentEventIDs)
	}

	// 14. GET /operations/:operationId succeeds for owner and returns 404 for another user
	recOpOwner := doJSONReq(r, http.MethodGet, "/operations/"+opKey, ownerID, "", nil)
	if recOpOwner.Code != http.StatusOK {
		t.Fatalf("expected 200 on /operations/:id for actor, got %d: %s", recOpOwner.Code, recOpOwner.Body.String())
	}
	recOpOther := doJSONReq(r, http.MethodGet, "/operations/"+opKey, otherID, "", nil)
	if recOpOther.Code != http.StatusNotFound {
		t.Errorf("expected 404 on /operations/:id for different actor, got %d", recOpOther.Code)
	}
}
