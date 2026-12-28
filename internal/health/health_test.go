package health

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"

	"healthmata/internal/config"
	"healthmata/internal/health/catalog"
	"healthmata/pkg/authz"
	"healthmata/pkg/gemini"
	"healthmata/pkg/id"
)

type stubAuthorizer struct {
	ownerID  string
	timezone string
}

func (a *stubAuthorizer) AuthorizeProfile(ctx context.Context, actorAccountID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeOwnerOnly)
}

func (a *stubAuthorizer) AuthorizeProfileScope(_ context.Context, actorAccountID, profileID string, required authz.Scope) (*authz.ProfileAccess, error) {
	if actorAccountID == "" {
		return nil, authz.ErrAuthRequired
	}
	if !id.IsValidUUID(profileID) {
		return nil, authz.ErrInvalidProfileID
	}
	if actorAccountID == a.ownerID {
		return &authz.ProfileAccess{
			ProfileID:      profileID,
			OwnerAccountID: a.ownerID,
			Timezone:       a.timezone,
			IsOwner:        true,
			Scopes:         authz.AllScopes(),
		}, nil
	}
	return nil, authz.ErrProfileForbidden
}

type memOperation struct {
	payloadHash string
	raw         []byte
}

type memHealthRepo struct {
	mu         sync.Mutex
	bank       *catalog.QuestionBank
	sessions   map[string]CheckinSession
	answers    map[string]map[string]CheckinAnswer
	records    map[string]HealthRecord
	revisions  map[string][]HealthRecordRevision
	operations map[string]memOperation
}

func newMemHealthRepo() *memHealthRepo {
	return &memHealthRepo{
		bank:       catalog.DefaultQuestionBankV1(),
		sessions:   map[string]CheckinSession{},
		answers:    map[string]map[string]CheckinAnswer{},
		records:    map[string]HealthRecord{},
		revisions:  map[string][]HealthRecordRevision{},
		operations: map[string]memOperation{},
	}
}

func (m *memHealthRepo) LoadQuestionBank(_ context.Context, _ string) (*catalog.QuestionBank, error) {
	return m.bank, nil
}

func (m *memHealthRepo) sortedAnswers(sessionID string) []CheckinAnswer {
	ansMap := m.answers[sessionID]
	out := make([]CheckinAnswer, 0, len(ansMap))
	for _, a := range ansMap {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].QuestionID < out[j].QuestionID })
	return out
}

func (m *memHealthRepo) CreateCheckinSessionTx(_ context.Context, profileID, actorID, idempotencyKey, payloadHash string, initialOrder []string, nowUTC time.Time) (*CheckinSessionDetail, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	type ref struct {
		OperationID string `json:"operation_id"`
		SessionID   string `json:"session_id"`
	}
	if idempotencyKey != "" {
		k := actorID + "|" + idempotencyKey
		if op, ok := m.operations[k]; ok {
			if op.payloadHash != payloadHash {
				return nil, "", false, ErrOperationKeyReused
			}
			var r ref
			_ = json.Unmarshal(op.raw, &r)
			s := m.sessions[r.SessionID]
			return &CheckinSessionDetail{Session: s, Answers: m.sortedAnswers(s.ID)}, r.OperationID, true, nil
		}
	}

	opID := idempotencyKey
	if opID == "" {
		opID = id.NewUUID()
	}
	sID := id.NewUUID()
	s := CheckinSession{
		ID:                   sID,
		ProfileID:            profileID,
		ActorAccountID:       actorID,
		QuestionnaireVersion: catalog.QuestionnaireVersionV1,
		Status:               SessionStatusDraft,
		Version:              1,
		QuestionOrder:        initialOrder,
		SelectorSource:       catalog.SelectorSourceRule,
		CreatedAt:            nowUTC,
		UpdatedAt:            nowUTC,
	}
	m.sessions[sID] = s
	m.answers[sID] = map[string]CheckinAnswer{}
	raw, _ := json.Marshal(ref{OperationID: opID, SessionID: sID})
	m.operations[actorID+"|"+opID] = memOperation{payloadHash: payloadHash, raw: raw}
	return &CheckinSessionDetail{Session: s}, opID, false, nil
}

func (m *memHealthRepo) GetCheckinSessionDetail(_ context.Context, profileID, sessionID string) (*CheckinSessionDetail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.sessions[sessionID]
	if !ok || s.ProfileID != profileID {
		return nil, ErrNotFound
	}
	return &CheckinSessionDetail{Session: s, Answers: m.sortedAnswers(sessionID)}, nil
}

func (m *memHealthRepo) UpsertCheckinAnswersTx(ctx context.Context, params UpsertAnswersTxParams) (*CheckinSessionDetail, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.sessions[params.SessionID]
	if !ok || s.ProfileID != params.ProfileID {
		return nil, "", false, ErrNotFound
	}
	type ref struct {
		OperationID string `json:"operation_id"`
	}
	if params.IdempotencyKey != "" {
		k := params.ActorID + "|" + params.IdempotencyKey
		if op, exists := m.operations[k]; exists {
			if op.payloadHash != params.PayloadHash {
				return nil, "", false, ErrOperationKeyReused
			}
			var r ref
			_ = json.Unmarshal(op.raw, &r)
			return &CheckinSessionDetail{Session: s, Answers: m.sortedAnswers(params.SessionID)}, r.OperationID, true, nil
		}
	}

	if status := s.Status; status != SessionStatusDraft {
		return nil, "", false, ErrSessionAlreadyFinalized
	}
	if s.Version != params.ExpectedVersion {
		return nil, "", false, ErrVersionConflict
	}

	bank, err := params.LoadBankFn(ctx, s.QuestionnaireVersion)
	if err != nil {
		return nil, "", false, err
	}
	if len(params.Answers) > len(bank.Questions) {
		return nil, "", false, fmt.Errorf("%w: batch size exceeds question bank size", ErrValidationFailed)
	}

	type resolvedInput struct {
		qDef  catalog.QuestionDef
		input AnswerInput
	}
	resolved := make([]resolvedInput, 0, len(params.Answers))
	seenIDs := make(map[string]bool, len(params.Answers))
	for _, ans := range params.Answers {
		trimmedID := strings.TrimSpace(ans.QuestionID)
		if seenIDs[trimmedID] {
			return nil, "", false, fmt.Errorf("%w: duplicate question_id %q in batch", ErrValidationFailed, trimmedID)
		}
		seenIDs[trimmedID] = true
		qDef, ok := bank.FindQuestion(trimmedID)
		if !ok {
			return nil, "", false, fmt.Errorf("%w: unknown question_id %q", ErrValidationFailed, ans.QuestionID)
		}
		resolved = append(resolved, resolvedInput{qDef: qDef, input: ans})
	}
	sort.SliceStable(resolved, func(i, j int) bool {
		return catalog.TierPriority(resolved[i].qDef.Tier) < catalog.TierPriority(resolved[j].qDef.Tier)
	})

	ansBefore := map[string]catalog.AnsweredState{}
	for _, a := range m.answers[params.SessionID] {
		ansBefore[a.QuestionID] = catalog.AnsweredState{
			QuestionID: a.QuestionID, AnswerCode: a.AnswerCode, NumericValue: a.NumericValue, Unit: a.Unit, Skipped: a.Skipped,
		}
	}

	isBatch := len(resolved) > 1
	for _, item := range resolved {
		qDef := item.qDef
		ans := item.input
		if qDef.Tier != catalog.TierCore && !catalog.EvaluateTriggerRule(qDef.TriggerRule, ansBefore) {
			if isBatch && qDef.Tier == catalog.TierMandatoryFollowup {
				delete(m.answers[params.SessionID], qDef.ID)
				delete(ansBefore, qDef.ID)
				continue
			}
			return nil, "", false, fmt.Errorf("%w: question %q is not active", ErrValidationFailed, qDef.ID)
		}
		if qDef.Tier == catalog.TierAdaptiveFollowup && !slicesContains(s.AISelectedIDs, qDef.ID) {
			return nil, "", false, fmt.Errorf("%w: adaptive question %q not selected", ErrValidationFailed, qDef.ID)
		}
		code, numVal, unit, err := catalog.ValidateAndNormalizeAnswer(qDef, ans.RawAnswerCode, ans.RawNumericValue, ans.Skipped)
		if err != nil {
			return nil, "", false, fmt.Errorf("%w: %v", ErrValidationFailed, err)
		}

		m.answers[params.SessionID][qDef.ID] = CheckinAnswer{
			ID: id.NewUUID(), SessionID: params.SessionID, QuestionID: qDef.ID,
			AnswerCode: code, NumericValue: numVal, Unit: unit, Skipped: ans.Skipped,
			Provenance: SourceSelfReported, AnsweredAt: params.NowUTC,
		}
		ansBefore[qDef.ID] = catalog.AnsweredState{
			QuestionID: qDef.ID, AnswerCode: code, NumericValue: numVal, Unit: unit, Skipped: ans.Skipped,
		}
	}

	if params.PruneInvalidFn != nil {
		ansMap := map[string]catalog.AnsweredState{}
		for _, a := range m.answers[params.SessionID] {
			ansMap[a.QuestionID] = catalog.AnsweredState{
				QuestionID: a.QuestionID, AnswerCode: a.AnswerCode, NumericValue: a.NumericValue, Unit: a.Unit, Skipped: a.Skipped,
			}
		}
		nextSel, removed := params.PruneInvalidFn(bank, ansMap, s.AISelectedIDs)
		s.AISelectedIDs = nextSel
		if len(removed) > 0 {
			s.AICompleted = false
			for _, rem := range removed {
				delete(m.answers[params.SessionID], rem)
			}
		}
	}

	s.Version++
	s.UpdatedAt = params.NowUTC
	m.sessions[params.SessionID] = s

	opID := params.IdempotencyKey
	if opID == "" {
		opID = id.NewUUID()
	}
	raw, _ := json.Marshal(ref{OperationID: opID})
	m.operations[params.ActorID+"|"+opID] = memOperation{payloadHash: params.PayloadHash, raw: raw}
	return &CheckinSessionDetail{Session: s, Answers: m.sortedAnswers(params.SessionID)}, opID, false, nil
}

func (m *memHealthRepo) UpdateSessionAISelection(_ context.Context, profileID, sessionID string, aiSelectedIDs, questionOrder []string, aiCompleted bool, selectorSource, modelVersion, promptVersion string, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[sessionID]
	if !ok || s.ProfileID != profileID || s.Status != SessionStatusDraft {
		return nil
	}
	s.AISelectedIDs = aiSelectedIDs
	s.QuestionOrder = questionOrder
	s.AICompleted = aiCompleted
	s.SelectorSource = selectorSource
	s.AIModelVersion = modelVersion
	s.PromptVersion = promptVersion
	s.UpdatedAt = nowUTC
	m.sessions[sessionID] = s
	return nil
}

func (m *memHealthRepo) SubmitCheckinSessionTx(_ context.Context, profileID, actorID, sessionID string, expectedVersion int, reportedAt time.Time, idempotencyKey, payloadHash string, nowUTC time.Time) (*SubmitCheckinResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.sessions[sessionID]
	if !ok || s.ProfileID != profileID {
		return nil, ErrNotFound
	}
	if idempotencyKey != "" {
		k := actorID + "|" + idempotencyKey
		if op, exists := m.operations[k]; exists {
			if op.payloadHash != payloadHash {
				return nil, ErrOperationKeyReused
			}
			var resp SubmitCheckinResponse
			_ = json.Unmarshal(op.raw, &resp)
			return &resp, nil
		}
	}
	if s.Status != SessionStatusDraft {
		return nil, ErrSessionAlreadyFinalized
	}
	if s.Version != expectedVersion {
		return nil, ErrVersionConflict
	}

	answered := 0
	for _, a := range m.answers[sessionID] {
		if !a.Skipped {
			answered++
		}
	}
	targetStatus := SessionStatusSubmitted
	if answered == 0 {
		targetStatus = SessionStatusSkipped
	}
	s.Status = targetStatus
	s.Version++
	s.ReportedAt = &reportedAt
	s.UpdatedAt = nowUTC
	m.sessions[sessionID] = s

	var recIDPtr *string
	var recVerPtr *int
	if targetStatus == SessionStatusSubmitted {
		rid := id.NewUUID()
		rver := 1
		sessCopy := sessionID
		m.records[rid] = HealthRecord{
			ID:               rid,
			ProfileID:        profileID,
			ActorAccountID:   actorID,
			RecordType:       RecordTypeCheckin,
			CheckinSessionID: &sessCopy,
			MetricType:       MetricCheckin,
			Source:           SourceSelfReported,
			RecordedForAt:    reportedAt,
			Version:          rver,
			CreatedAt:        nowUTC,
			UpdatedAt:        nowUTC,
		}
		recIDPtr = &rid
		recVerPtr = &rver
	}

	opID := idempotencyKey
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := SubmitCheckinResponse{
		OperationID:    opID,
		SessionID:      sessionID,
		ProfileID:      profileID,
		Status:         targetStatus,
		SessionVersion: s.Version,
		HealthRecordID: recIDPtr,
		RecordVersion:  recVerPtr,
		ReportedAt:     reportedAt,
		AnsweredCount:  answered,
	}
	raw, _ := json.Marshal(resp)
	m.operations[actorID+"|"+opID] = memOperation{payloadHash: payloadHash, raw: raw}
	return &resp, nil
}

func (m *memHealthRepo) CreateMeasurementTx(_ context.Context, rec HealthRecord, idempotencyKey, payloadHash string) (*HealthRecordItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if idempotencyKey != "" {
		k := rec.ActorAccountID + "|" + idempotencyKey
		if op, exists := m.operations[k]; exists {
			if op.payloadHash != payloadHash {
				return nil, ErrOperationKeyReused
			}
			var item HealthRecordItem
			_ = json.Unmarshal(op.raw, &item)
			return &item, nil
		}
	}
	m.records[rec.ID] = rec
	opID := idempotencyKey
	if opID == "" {
		opID = id.NewUUID()
	}
	item := HealthRecordItem{
		ID:             rec.ID,
		OperationID:    opID,
		ProfileID:      rec.ProfileID,
		ActorAccountID: rec.ActorAccountID,
		RecordType:     rec.RecordType,
		MetricType:     rec.MetricType,
		ValuePrimary:   rec.ValuePrimary,
		ValueSecondary: rec.ValueSecondary,
		Unit:           rec.Unit,
		Note:           rec.Note,
		Source:         rec.Source,
		RecordedForAt:  rec.RecordedForAt,
		Version:        1,
		CreatedAt:      rec.CreatedAt,
		UpdatedAt:      rec.CreatedAt,
	}
	raw, _ := json.Marshal(item)
	m.operations[rec.ActorAccountID+"|"+opID] = memOperation{payloadHash: payloadHash, raw: raw}
	return &item, nil
}

func (m *memHealthRepo) ListHealthRecords(_ context.Context, profileID string, recordType, metricType *string, fromUTC, toUTC *time.Time, _ *time.Time, _ string, limit int) ([]HealthRecord, *string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out []HealthRecord
	for _, r := range m.records {
		if r.ProfileID != profileID || r.IsDeleted {
			continue
		}
		if recordType != nil && r.RecordType != *recordType {
			continue
		}
		if metricType != nil && r.MetricType != *metricType {
			continue
		}
		if fromUTC != nil && r.RecordedForAt.Before(*fromUTC) {
			continue
		}
		if toUTC != nil && !r.RecordedForAt.Before(*toUTC) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].RecordedForAt.Equal(out[j].RecordedForAt) {
			return out[i].RecordedForAt.After(out[j].RecordedForAt)
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		c := EncodeCursor(last.RecordedForAt, last.ID)
		return out, &c, true, nil
	}
	return out, nil, false, nil
}

func (m *memHealthRepo) GetHealthRecordDetail(_ context.Context, profileID, recordID string) (*HealthRecord, []CheckinAnswer, []HealthRecordRevision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	r, ok := m.records[recordID]
	if !ok || r.ProfileID != profileID || r.IsDeleted {
		return nil, nil, nil, ErrNotFound
	}
	var ans []CheckinAnswer
	if r.CheckinSessionID != nil {
		ans = m.sortedAnswers(*r.CheckinSessionID)
	}
	return &r, ans, m.revisions[recordID], nil
}

func (m *memHealthRepo) AmendMeasurementTx(_ context.Context, patch AmendMeasurementPatch) (*HealthRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if patch.IdempotencyKey != "" {
		k := patch.ActorID + "|" + patch.IdempotencyKey
		if op, ok := m.operations[k]; ok {
			if op.payloadHash != patch.PayloadHash {
				return nil, ErrOperationKeyReused
			}
			var cached HealthRecord
			_ = json.Unmarshal(op.raw, &cached)
			return &cached, nil
		}
	}

	cur, ok := m.records[patch.RecordID]
	if !ok || cur.ProfileID != patch.ProfileID || cur.IsDeleted {
		return nil, ErrNotFound
	}
	if cur.RecordType != RecordTypeMeasurement {
		return nil, ErrValidationFailed
	}
	if cur.Version != patch.ExpectedVersion {
		return nil, ErrVersionConflict
	}

	nextPrimary := cur.ValuePrimary
	if patch.ValuePrimary != nil {
		nextPrimary = patch.ValuePrimary
	}
	nextSecondary := cur.ValueSecondary
	if patch.ValueSecondary != nil {
		nextSecondary = patch.ValueSecondary
	}
	nextUnit := cur.Unit
	if patch.Unit != nil {
		nextUnit = *patch.Unit
	}
	if patch.ValidateMerged != nil {
		if err := patch.ValidateMerged(cur.MetricType, nextUnit, nextPrimary, nextSecondary); err != nil {
			return nil, err
		}
	}
	nextNote := cur.Note
	if patch.Note != nil {
		nextNote = *patch.Note
	}
	nextRecorded := cur.RecordedForAt
	if patch.RecordedForAt != nil {
		nextRecorded = *patch.RecordedForAt
	}

	prevJSON, _ := json.Marshal(MeasurementSnapshotPayload{
		MetricType: cur.MetricType, ValuePrimary: cur.ValuePrimary, ValueSecondary: cur.ValueSecondary,
		Unit: cur.Unit, Note: cur.Note, RecordedForAt: cur.RecordedForAt,
	})
	newJSON, _ := json.Marshal(MeasurementSnapshotPayload{
		MetricType: cur.MetricType, ValuePrimary: nextPrimary, ValueSecondary: nextSecondary,
		Unit: nextUnit, Note: nextNote, RecordedForAt: nextRecorded,
	})

	cur.ValuePrimary = nextPrimary
	cur.ValueSecondary = nextSecondary
	cur.Unit = nextUnit
	cur.Note = nextNote
	cur.RecordedForAt = nextRecorded
	cur.Version++
	cur.UpdatedAt = patch.NowUTC
	m.records[patch.RecordID] = cur

	m.revisions[patch.RecordID] = append([]HealthRecordRevision{{
		ID:              id.NewUUID(),
		HealthRecordID:  patch.RecordID,
		Version:         cur.Version,
		ActorAccountID:  patch.ActorID,
		PreviousPayload: string(prevJSON),
		NewPayload:      string(newJSON),
		Reason:          patch.Reason,
		CreatedAt:       patch.NowUTC,
	}}, m.revisions[patch.RecordID]...)
	if patch.IdempotencyKey != "" {
		raw, _ := json.Marshal(cur)
		m.operations[patch.ActorID+"|"+patch.IdempotencyKey] = memOperation{
			payloadHash: patch.PayloadHash,
			raw:         raw,
		}
	}
	return &cur, nil
}

func (m *memHealthRepo) LoadPeriodSourceData(_ context.Context, profileID string, startUTC, endUTC time.Time) (*HealthPeriodSourceData, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := &HealthPeriodSourceData{}
	for _, r := range m.records {
		if r.ProfileID != profileID || r.IsDeleted {
			continue
		}
		if r.RecordedForAt.Before(startUTC) || !r.RecordedForAt.Before(endUTC) {
			continue
		}
		if r.RecordType == RecordTypeCheckin && r.CheckinSessionID != nil {
			out.Checkins = append(out.Checkins, CheckinRecordWithAnswers{
				Record:  r,
				Answers: m.sortedAnswers(*r.CheckinSessionID),
			})
		} else if r.RecordType == RecordTypeMeasurement {
			out.Measurements = append(out.Measurements, r)
		}
	}
	sort.Slice(out.Checkins, func(i, j int) bool {
		return out.Checkins[i].Record.RecordedForAt.Before(out.Checkins[j].Record.RecordedForAt)
	})
	sort.Slice(out.Measurements, func(i, j int) bool {
		return out.Measurements[i].RecordedForAt.Before(out.Measurements[j].RecordedForAt)
	})
	for _, s := range m.sessions {
		if s.ProfileID == profileID && s.Status == SessionStatusSkipped && s.ReportedAt != nil {
			if !s.ReportedAt.Before(startUTC) && s.ReportedAt.Before(endUTC) {
				out.SkippedRanges = append(out.SkippedRanges, *s.ReportedAt)
			}
		}
	}
	return out, nil
}

func setupHealthService(now time.Time, selector catalog.QuestionSelector) (*serviceImpl, string, string) {
	actorID := id.NewUUID()
	profileID := id.NewUUID()
	repo := newMemHealthRepo()
	auth := &stubAuthorizer{ownerID: actorID, timezone: "Asia/Ho_Chi_Minh"}
	svc := NewService(repo, auth, selector).(*serviceImpl)
	svc.nowFn = func() time.Time { return now }
	return svc, actorID, profileID
}

func strPtr(s string) *string { return &s }

func TestCheckinConditionalSeverityIdempotencyAndLocaleSwitch(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	svc, actorID, profileID := setupHealthService(now, catalog.NewRuleBasedQuestionSelector())
	ctx := context.Background()

	sess, err := svc.CreateCheckinSession(ctx, actorID, profileID, "k1", "en")
	if err != nil {
		t.Fatalf("create checkin failed: %v", err)
	}
	if sess.NextQuestion == nil || sess.NextQuestion.QuestionID != catalog.QuestionFeeling || sess.Locale != "en" {
		t.Fatalf("expected first question feeling in en, got %+v", sess.NextQuestion)
	}

	// Answer feeling with Idempotency-Key and retry the exact same key -> must replay 200 without 409
	ans1, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "ans-key-1", SubmitAnswerRequest{
		QuestionID: catalog.QuestionFeeling, AnswerCode: strPtr("4"), ExpectedVersion: sess.Version, Locale: "en",
	})
	if err != nil {
		t.Fatalf("first answer failed: %v", err)
	}
	replayed, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "ans-key-1", SubmitAnswerRequest{
		QuestionID: catalog.QuestionFeeling, AnswerCode: strPtr("4"), ExpectedVersion: sess.Version, Locale: "en",
	})
	if err != nil || replayed.Version != ans1.Version {
		t.Fatalf("expected idempotent replay at version %d, got err=%v ver=%d", ans1.Version, err, replayed.Version)
	}

	// Answer remaining core questions setting symptom = headache -> triggers mandatory severity
	curVer := ans1.Version
	for _, st := range [][2]string{
		{catalog.QuestionSleepHours, "7"},
		{catalog.QuestionSleepQuality, "4"},
		{catalog.QuestionActivityMinutes, "30"},
		{catalog.QuestionStress, "2"},
		{catalog.QuestionSymptom, catalog.SymptomHeadache},
	} {
		res, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
			QuestionID: st[0], AnswerCode: strPtr(st[1]), ExpectedVersion: curVer, Locale: "en",
		})
		if err != nil {
			t.Fatalf("submit answer %s failed: %v", st[0], err)
		}
		curVer = res.Version
		sess = res
	}

	if sess.NextQuestion == nil || sess.NextQuestion.QuestionID != catalog.QuestionSeverity {
		t.Fatalf("expected severity followup after headache, got %+v", sess.NextQuestion)
	}

	// Switch language to VI while preserving answers and progress
	viSess, err := svc.GetCheckinSession(ctx, actorID, profileID, sess.SessionID, "vi")
	if err != nil {
		t.Fatalf("get checkin vi failed: %v", err)
	}
	if viSess.Locale != "vi" || viSess.AnsweredCount != 6 || viSess.NextQuestion == nil || viSess.NextQuestion.QuestionID != catalog.QuestionSeverity {
		t.Fatalf("locale switch lost progress: %+v", viSess)
	}

	// Answer severity then revert symptom back to "none" -> severity must be pruned automatically
	resSev, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
		QuestionID: catalog.QuestionSeverity, AnswerCode: strPtr("3"), ExpectedVersion: curVer, Locale: "vi",
	})
	if err != nil {
		t.Fatalf("submit severity failed: %v", err)
	}
	resRevert, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
		QuestionID: catalog.QuestionSymptom, AnswerCode: strPtr(catalog.SymptomNone), ExpectedVersion: resSev.Version, Locale: "vi",
	})
	if err != nil {
		t.Fatalf("revert symptom to none failed: %v", err)
	}
	if resRevert.TotalActiveQuestions != 6 || !resRevert.ReadyForReview {
		t.Fatalf("expected severity pruned and ready for review, got total=%d ready=%v", resRevert.TotalActiveQuestions, resRevert.ReadyForReview)
	}
}

func TestHybridGeminiAdaptiveSelectorAndFallbacks(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)

	t.Run("Gemini picks >2 adaptive questions in a single shot for multi-signal severe case", func(t *testing.T) {
		callCount := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(gemini.HeaderAPIKey) != "test-gemini-key" {
				t.Fatalf("missing x-goog-api-key header")
			}
			callCount++
			inner := `{"selected_question_ids":["symptomOnset","sleepDisruption","stressSource"],"reason_code":"COOCCURRING_SEVERE_SIGNALS"}`
			payload, _ := json.Marshal(map[string]any{
				"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": inner}}}}},
			})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(payload)
		}))
		defer srv.Close()

		client := gemini.NewClient("test-gemini-key", "gemini-2.5-flash", srv.URL, 2*time.Second)
		svc, actorID, profileID := setupHealthService(now, catalog.NewHybridAdaptiveQuestionSelector(client))
		ctx := context.Background()

		sess, _ := svc.CreateCheckinSession(ctx, actorID, profileID, "", "vi")
		ver := sess.Version
		var last *CheckinSessionResponse
		for _, pair := range [][2]string{
			{catalog.QuestionFeeling, "2"},
			{catalog.QuestionSleepHours, "4"},
			{catalog.QuestionSleepQuality, "2"},
			{catalog.QuestionActivityMinutes, "0"},
			{catalog.QuestionStress, "5"},
			{catalog.QuestionSymptom, catalog.SymptomHeadache},
			{catalog.QuestionSeverity, "4"},
		} {
			res, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
				QuestionID: pair[0], AnswerCode: strPtr(pair[1]), ExpectedVersion: ver, Locale: "vi",
			})
			if err != nil {
				t.Fatalf("answer %s failed: %v", pair[0], err)
			}
			ver = res.Version
			last = res
		}
		if callCount != 1 || len(last.FollowupQuestions) != 3 {
			t.Fatalf("expected 1 Gemini call returning 3 followups, got calls=%d followups=%d", callCount, len(last.FollowupQuestions))
		}
		if last.SelectorSource != catalog.SelectorSourceGemini || last.PromptVersion != catalog.PromptVersionCheckinSelectorV2 {
			t.Fatalf("expected GEMINI v2 audit metadata, got source=%s prompt=%s", last.SelectorSource, last.PromptVersion)
		}

		// Answer all 3 followups one by one -> Gemini must NOT be called a second time
		for _, ans := range [][2]string{
			{catalog.QuestionSymptomOnset, "morning"},
			{catalog.QuestionSleepDisruption, "woke_up_mid_night"},
			{catalog.QuestionStressSource, "work_study"},
		} {
			res, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
				QuestionID: ans[0], AnswerCode: strPtr(ans[1]), ExpectedVersion: ver, Locale: "vi",
			})
			if err != nil {
				t.Fatalf("answer %s failed: %v", ans[0], err)
			}
			ver = res.Version
			last = res
		}
		if callCount != 1 {
			t.Fatalf("expected single-shot Gemini selection (1 call total), got %d", callCount)
		}
		if !last.ReadyForReview || last.NextQuestion != nil {
			t.Fatalf("expected ready_for_review=true after answering selected followups, got ready=%v next=%+v", last.ReadyForReview, last.NextQuestion)
		}
		if last.SelectorSource != catalog.SelectorSourceGemini || last.AIModelVersion != "gemini-2.5-flash" {
			t.Fatalf("expected GEMINI audit metadata preserved on completion, got source=%s model=%s", last.SelectorSource, last.AIModelVersion)
		}
	})

	t.Run("Gemini returning out-of-allowlist ID safely falls back to clinical priority rule", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"{\"selected_question_ids\":[\"inventedFakeQuestion\"],\"reason_code\":\"BAD\"}"}]}}]}`))
		}))
		defer srv.Close()

		client := gemini.NewClient("test-gemini-key", "gemini-2.5-flash", srv.URL, 2*time.Second)
		svc, actorID, profileID := setupHealthService(now, catalog.NewHybridAdaptiveQuestionSelector(client))
		ctx := context.Background()

		sess, _ := svc.CreateCheckinSession(ctx, actorID, profileID, "", "en")
		ver := sess.Version
		var last *CheckinSessionResponse
		for _, pair := range [][2]string{
			{catalog.QuestionFeeling, "3"},
			{catalog.QuestionSleepHours, "4"},
			{catalog.QuestionSleepQuality, "2"},
			{catalog.QuestionActivityMinutes, "15"},
			{catalog.QuestionStress, "4"},
			{catalog.QuestionSymptom, catalog.SymptomNone},
		} {
			res, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
				QuestionID: pair[0], AnswerCode: strPtr(pair[1]), ExpectedVersion: ver, Locale: "en",
			})
			if err != nil {
				t.Fatalf("answer %s failed: %v", pair[0], err)
			}
			ver = res.Version
			last = res
		}
		if last.SelectorSource != catalog.SelectorSourceRuleFallback || len(last.FollowupQuestions) < 2 {
			t.Fatalf("expected RULE_FALLBACK selecting sleepDisruption + stressSource, got source=%s followups=%d", last.SelectorSource, len(last.FollowupQuestions))
		}
	})
}

func TestCheckinBatchAnswersAndSingleShotGemini(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	callCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		callCount++
		inner := `{"selected_question_ids":["symptomOnset","symptomContext","sleepDisruption"],"reason_code":"MULTI_SIGNAL_TRIAGE"}`
		payload, _ := json.Marshal(map[string]any{
			"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": inner}}}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	client := gemini.NewClient("test-gemini-key", "gemini-2.5-flash", srv.URL, 2*time.Second)
	svc, actorID, profileID := setupHealthService(now, catalog.NewHybridAdaptiveQuestionSelector(client))
	ctx := context.Background()

	sess, err := svc.CreateCheckinSession(ctx, actorID, profileID, "batch-create", "vi")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if len(sess.AnchorQuestions) != 7 {
		t.Fatalf("expected 7 anchor questions (6 core + severity with show_when), got %d", len(sess.AnchorQuestions))
	}
	if sess.AnchorQuestions[6].ShowWhen == nil {
		t.Fatalf("expected severity anchor question to carry show_when trigger rule")
	}

	// Duplicate question_id in the same batch must be rejected with ErrValidationFailed
	if _, err := svc.SubmitAnswersBatch(ctx, actorID, profileID, sess.SessionID, "dup-batch", SubmitBatchAnswersRequest{
		ExpectedVersion: sess.Version,
		Locale:          "vi",
		Answers: []BatchAnswerItem{
			{QuestionID: catalog.QuestionFeeling, AnswerCode: strPtr("4")},
			{QuestionID: catalog.QuestionFeeling, AnswerCode: strPtr("2")},
		},
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for duplicate question_id in batch, got %v", err)
	}

	// Batch 1: submit all 7 anchor answers (including severity even if placed before symptom in slice!)
	batch1, err := svc.SubmitAnswersBatch(ctx, actorID, profileID, sess.SessionID, "batch-1", SubmitBatchAnswersRequest{
		ExpectedVersion: sess.Version,
		Locale:          "vi",
		Answers: []BatchAnswerItem{
			{QuestionID: catalog.QuestionSeverity, AnswerCode: strPtr("4")},
			{QuestionID: catalog.QuestionFeeling, AnswerCode: strPtr("2")},
			{QuestionID: catalog.QuestionSleepHours, AnswerCode: strPtr("4")},
			{QuestionID: catalog.QuestionSleepQuality, AnswerCode: strPtr("2")},
			{QuestionID: catalog.QuestionActivityMinutes, AnswerCode: strPtr("0")},
			{QuestionID: catalog.QuestionStress, AnswerCode: strPtr("4")},
			{QuestionID: catalog.QuestionSymptom, AnswerCode: strPtr(catalog.SymptomHeadache)},
		},
	})
	if err != nil {
		t.Fatalf("batch 1 failed: %v", err)
	}
	if callCount != 1 || batch1.Version != 2 || len(batch1.FollowupQuestions) != 3 || batch1.ReadyForReview {
		t.Fatalf("unexpected batch 1 state: calls=%d ver=%d followups=%d ready=%v", callCount, batch1.Version, len(batch1.FollowupQuestions), batch1.ReadyForReview)
	}

	// Batch 2: submit all 3 follow-up answers in 1 call -> 0 extra Gemini calls -> ready_for_review = true
	batch2, err := svc.SubmitAnswersBatch(ctx, actorID, profileID, sess.SessionID, "batch-2", SubmitBatchAnswersRequest{
		ExpectedVersion: batch1.Version,
		Locale:          "vi",
		Answers: []BatchAnswerItem{
			{QuestionID: catalog.QuestionSymptomOnset, AnswerCode: strPtr("morning")},
			{QuestionID: catalog.QuestionSymptomContext, AnswerCode: strPtr("during_stress")},
			{QuestionID: catalog.QuestionSleepDisruption, AnswerCode: strPtr("woke_up_mid_night")},
		},
	})
	if err != nil {
		t.Fatalf("batch 2 failed: %v", err)
	}
	if callCount != 1 || batch2.Version != 3 || !batch2.ReadyForReview || len(batch2.FollowupQuestions) != 0 {
		t.Fatalf("unexpected batch 2 state: calls=%d ver=%d followups=%d ready=%v", callCount, batch2.Version, len(batch2.FollowupQuestions), batch2.ReadyForReview)
	}
}

func TestAllSkippedCheckinCreatesNoHealthRecord(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	svc, actorID, profileID := setupHealthService(now, catalog.NewRuleBasedQuestionSelector())
	ctx := context.Background()

	sess, err := svc.CreateCheckinSession(ctx, actorID, profileID, "skip-start", "vi")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	ver := sess.Version
	for _, qID := range []string{
		catalog.QuestionFeeling, catalog.QuestionSleepHours, catalog.QuestionSleepQuality,
		catalog.QuestionActivityMinutes, catalog.QuestionStress, catalog.QuestionSymptom,
	} {
		res, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
			QuestionID: qID, Skipped: true, ExpectedVersion: ver,
		})
		if err != nil {
			t.Fatalf("skip %s failed: %v", qID, err)
		}
		ver = res.Version
	}

	sub, err := svc.SubmitCheckin(ctx, actorID, profileID, sess.SessionID, "skip-submit", SubmitCheckinRequest{
		ExpectedVersion: ver,
	})
	if err != nil {
		t.Fatalf("submit skipped failed: %v", err)
	}
	if sub.Status != SessionStatusSkipped || sub.HealthRecordID != nil {
		t.Fatalf("expected SKIPPED with nil HealthRecordID, got %+v", sub)
	}
}

func TestMeasurementValidationAndImmutableRevisions(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)
	svc, actorID, profileID := setupHealthService(now, catalog.NewRuleBasedQuestionSelector())
	ctx := context.Background()

	sys := 120.0
	dia := 80.0
	if _, err := svc.CreateMeasurement(ctx, actorID, profileID, "m1", CreateMeasurementRequest{
		MetricType: MetricBloodPressure, ValuePrimary: &sys, ValueSecondary: &dia, Unit: "bpm",
	}); err == nil {
		t.Fatal("expected invalid unit rejection for blood pressure in bpm")
	}

	badSys := 75.0
	if _, err := svc.CreateMeasurement(ctx, actorID, profileID, "m2", CreateMeasurementRequest{
		MetricType: MetricBloodPressure, ValuePrimary: &badSys, ValueSecondary: &dia, Unit: UnitBloodPressure,
	}); err == nil {
		t.Fatal("expected systolic <= diastolic rejection")
	}

	created, err := svc.CreateMeasurement(ctx, actorID, profileID, "m-ok", CreateMeasurementRequest{
		MetricType: MetricBloodPressure, ValuePrimary: &sys, ValueSecondary: &dia, Unit: UnitBloodPressure, Note: "morning",
	})
	if err != nil {
		t.Fatalf("create valid BP failed: %v", err)
	}

	newSys := 118.0
	amended, err := svc.AmendMeasurement(ctx, actorID, profileID, created.ID, "idem-amend-1", AmendMeasurementRequest{
		ExpectedVersion: created.Version, ValuePrimary: &newSys, Reason: "re-measured",
	})
	if err != nil {
		t.Fatalf("amend BP failed: %v", err)
	}
	if amended.Version != 2 || *amended.ValuePrimary != 118.0 {
		t.Fatalf("unexpected amended record: %+v", amended)
	}

	detail, err := svc.GetHealthRecordDetail(ctx, actorID, profileID, created.ID, "vi")
	if err != nil {
		t.Fatalf("get detail failed: %v", err)
	}
	if len(detail.Revisions) != 1 || detail.Revisions[0].Version != 2 {
		t.Fatalf("expected 1 immutable revision, got %+v", detail.Revisions)
	}

	// Idempotent replay with same key & payload returns version 2 without creating a duplicate revision.
	replayed, err := svc.AmendMeasurement(ctx, actorID, profileID, created.ID, "idem-amend-1", AmendMeasurementRequest{
		ExpectedVersion: created.Version, ValuePrimary: &newSys, Reason: "re-measured",
	})
	if err != nil {
		t.Fatalf("idempotent amend replay failed: %v", err)
	}
	if replayed.Version != 2 || *replayed.ValuePrimary != 118.0 {
		t.Fatalf("unexpected replayed amend record: %+v", replayed)
	}
	// Reusing the same key with a different payload must return ErrOperationKeyReused.
	diffSys := 125.0
	if _, err := svc.AmendMeasurement(ctx, actorID, profileID, created.ID, "idem-amend-1", AmendMeasurementRequest{
		ExpectedVersion: created.Version, ValuePrimary: &diffSys, Reason: "different",
	}); !errors.Is(err, ErrOperationKeyReused) {
		t.Fatalf("expected ErrOperationKeyReused on key reuse with different payload, got %v", err)
	}
}

func TestAnalysisMultiCheckinSameDayStressAndZeroPreservation(t *testing.T) {
	base := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	svc, actorID, profileID := setupHealthService(base, catalog.NewRuleBasedQuestionSelector())
	ctx := context.Background()

	seedDay := func(ts time.Time, sleepCode, activityCode, stressCode, symptomCode string, keySuffix string) {
		sess, _ := svc.CreateCheckinSession(ctx, actorID, profileID, "s-"+keySuffix, "vi")
		ver := sess.Version
		for _, pair := range [][2]string{
			{catalog.QuestionFeeling, "4"},
			{catalog.QuestionSleepHours, sleepCode},
			{catalog.QuestionSleepQuality, "4"},
			{catalog.QuestionActivityMinutes, activityCode},
			{catalog.QuestionStress, stressCode},
			{catalog.QuestionSymptom, symptomCode},
		} {
			res, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
				QuestionID: pair[0], AnswerCode: strPtr(pair[1]), ExpectedVersion: ver,
			})
			if err != nil {
				t.Fatalf("seed answer failed: %v", err)
			}
			ver = res.Version
		}
		if symptomCode != catalog.SymptomNone {
			res, _ := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
				QuestionID: catalog.QuestionSeverity, AnswerCode: strPtr("4"), ExpectedVersion: ver,
			})
			ver = res.Version
		}
		rAt := ts.Format(time.RFC3339)
		_, _ = svc.SubmitCheckin(ctx, actorID, profileID, sess.SessionID, "sub-"+keySuffix, SubmitCheckinRequest{
			ExpectedVersion: ver, ReportedAt: &rAt,
		})
	}

	// Morning: stress=5, headache, severity=4. Evening: stress=2, symptom=none -> end-of-day stress=2 (not high stress) & severity=nil!
	seedDay(time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC), "5", "30", "5", catalog.SymptomHeadache, "1")
	seedDay(time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC), "8", "0", "2", catalog.SymptomNone, "2")

	analysis, err := svc.GetAnalysis(ctx, actorID, profileID, 3, "2026-12-15", "vi")
	if err != nil {
		t.Fatalf("get analysis failed: %v", err)
	}
	if analysis.SummaryStats.HighStressDays != 0 || analysis.SummaryStats.SymptomCooccurDays != 0 {
		t.Fatalf("expected finalized end-of-day high_stress_days=0, got high=%d cooccur=%d", analysis.SummaryStats.HighStressDays, analysis.SummaryStats.SymptomCooccurDays)
	}
	day15 := analysis.DailySeries[2]
	if day15.Severity != nil {
		t.Fatalf("expected severity reset to nil when evening symptom became none, got %v", *day15.Severity)
	}
	if day15.ActivityMinutes == nil || *day15.ActivityMinutes != 0.0 {
		t.Fatalf("expected activityMinutes=0 preserved (not null), got %v", day15.ActivityMinutes)
	}
}

func TestHandlerRoutesHTTPCheckinFlow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc, actorID, profileID := setupHealthService(time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), catalog.NewRuleBasedQuestionSelector())
	router := gin.New()
	api := router.Group("/api/v1")
	authMW := func(c *gin.Context) {
		c.Set(ContextKeyUserID, actorID)
		c.Next()
	}
	RegisterRoutes(api, NewHandler(svc), authMW)

	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/profiles/%s/check-ins?locale=en", profileID), bytes.NewBuffer(nil))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 from POST /check-ins, got %d: %s", rec.Code, rec.Body.String())
	}

	var created struct {
		Data CheckinSessionResponse `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode POST /check-ins failed: %v", err)
	}
	batchBody, _ := json.Marshal(SubmitBatchAnswersRequest{
		ExpectedVersion: created.Data.Version,
		Locale:          "en",
		Answers: []BatchAnswerItem{
			{QuestionID: catalog.QuestionFeeling, AnswerCode: strPtr("4")},
			{QuestionID: catalog.QuestionSleepHours, AnswerCode: strPtr("7")},
			{QuestionID: catalog.QuestionSleepQuality, AnswerCode: strPtr("4")},
			{QuestionID: catalog.QuestionActivityMinutes, AnswerCode: strPtr("30")},
			{QuestionID: catalog.QuestionStress, AnswerCode: strPtr("2")},
			{QuestionID: catalog.QuestionSymptom, AnswerCode: strPtr(catalog.SymptomNone)},
		},
	})
	batchReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/profiles/%s/check-ins/%s/answers/batch", profileID, created.Data.SessionID), bytes.NewReader(batchBody))
	batchReq.Header.Set("Content-Type", "application/json")
	batchRec := httptest.NewRecorder()
	router.ServeHTTP(batchRec, batchReq)
	if batchRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from POST /answers/batch, got %d: %s", batchRec.Code, batchRec.Body.String())
	}
}

func TestLiveGeminiCheckinSelectorFromEnv(t *testing.T) {
	if os.Getenv("RUN_LIVE_GEMINI_TEST") != "1" {
		t.Skip("set RUN_LIVE_GEMINI_TEST=1 to run live Gemini API test")
	}
	_ = godotenv.Load("../../.env")
	apiKey := os.Getenv(config.EnvGeminiAPIKey)
	if apiKey == "" {
		t.Skip("GEMINI_API_KEY not set in .env; skipping live Gemini API check")
	}
	model := os.Getenv(config.EnvGeminiModel)
	if model == "" {
		model = config.DefaultGeminiModel
	}
	baseURL := os.Getenv(config.EnvGeminiBaseURL)
	if baseURL == "" {
		baseURL = config.DefaultGeminiBaseURL
	}

	client := gemini.NewClient(apiKey, model, baseURL, config.GeminiSelectorTimeout)
	now := time.Now().UTC()
	svc, actorID, profileID := setupHealthService(now, catalog.NewHybridAdaptiveQuestionSelector(client))
	ctx := context.Background()

	sess, err := svc.CreateCheckinSession(ctx, actorID, profileID, "live-ai-start", "vi")
	if err != nil {
		t.Fatalf("create live session failed: %v", err)
	}
	ver := sess.Version
	var afterCore *CheckinSessionResponse
	for _, pair := range [][2]string{
		{catalog.QuestionFeeling, "2"},
		{catalog.QuestionSleepHours, "4"},
		{catalog.QuestionSleepQuality, "2"},
		{catalog.QuestionActivityMinutes, "0"},
		{catalog.QuestionStress, "5"},
		{catalog.QuestionSymptom, catalog.SymptomHeadache},
		{catalog.QuestionSeverity, "4"},
	} {
		res, err := svc.SubmitAnswer(ctx, actorID, profileID, sess.SessionID, "", SubmitAnswerRequest{
			QuestionID: pair[0], AnswerCode: strPtr(pair[1]), ExpectedVersion: ver, Locale: "vi",
		})
		if err != nil {
			t.Fatalf("submit %s failed: %v", pair[0], err)
		}
		ver = res.Version
		afterCore = res
	}

	pretty, _ := json.MarshalIndent(afterCore, "", "  ")
	t.Logf("LIVE_GEMINI_RESPONSE:\n%s", string(pretty))

	if afterCore.SelectorSource != catalog.SelectorSourceGemini {
		t.Fatalf("expected live selector_source=GEMINI, got %s (model=%s)", afterCore.SelectorSource, afterCore.AIModelVersion)
	}
	if !afterCore.ReadyForReview && afterCore.NextQuestion == nil {
		t.Fatalf("expected either next_question or ready_for_review=true")
	}
}

type scopedStubAuthorizer struct {
	ownerID string
	grants  map[string]authz.GrantScopes
}

func (a *scopedStubAuthorizer) AuthorizeProfile(ctx context.Context, actorAccountID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorAccountID, profileID, authz.ScopeOwnerOnly)
}

func (a *scopedStubAuthorizer) AuthorizeProfileScope(_ context.Context, actorAccountID, profileID string, required authz.Scope) (*authz.ProfileAccess, error) {
	if actorAccountID == a.ownerID {
		return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: a.ownerID, Timezone: authz.DefaultProfileTimezone, IsOwner: true, Scopes: authz.AllScopes()}, nil
	}
	sc, ok := a.grants[actorAccountID]
	if !ok || !sc.Satisfies(required) {
		return nil, authz.ErrProfileForbidden
	}
	return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: a.ownerID, Timezone: authz.DefaultProfileTimezone, IsOwner: false, Scopes: sc}, nil
}

func TestHealthFlow06_CaregiverScopeEnforcement(t *testing.T) {
	ownerID := id.NewUUID()
	caregiverWriterID := id.NewUUID()
	caregiverNoHealthID := id.NewUUID()
	profileID := id.NewUUID()
	now := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)

	repo := newMemHealthRepo()
	auth := &scopedStubAuthorizer{
		ownerID: ownerID,
		grants: map[string]authz.GrantScopes{
			caregiverWriterID:   {Health: true, Write: true, Edit: false},
			caregiverNoHealthID: {Schedule: true, Medicine: true, Write: true},
		},
	}
	svc := NewService(repo, auth, catalog.NewRuleBasedQuestionSelector()).(*serviceImpl)
	svc.nowFn = func() time.Time { return now }
	ctx := context.Background()

	// Caregiver with health=true, write=true, edit=false can create a measurement (recorded with actor=caregiver)
	bpSys := 122.0
	bpDia := 78.0
	recTime := now.Format(time.RFC3339)
	created, err := svc.CreateMeasurement(ctx, caregiverWriterID, profileID, "cg-m1", CreateMeasurementRequest{
		MetricType:     MetricBloodPressure,
		ValuePrimary:   &bpSys,
		ValueSecondary: &bpDia,
		Unit:           UnitBloodPressure,
		RecordedForAt:  &recTime,
	})
	if err != nil {
		t.Fatalf("expected caregiver with WRITE_HEALTH to create measurement, got %v", err)
	}
	if created.ActorAccountID != caregiverWriterID || created.ProfileID != profileID {
		t.Fatalf("expected actor=%s profile=%s, got actor=%s profile=%s", caregiverWriterID, profileID, created.ActorAccountID, created.ProfileID)
	}

	// Same caregiver WITHOUT edit=true must get ErrAccessDenied when amending
	newSys := 130.0
	if _, err := svc.AmendMeasurement(ctx, caregiverWriterID, profileID, created.ID, "cg-amend-1", AmendMeasurementRequest{
		ExpectedVersion: created.Version,
		ValuePrimary:    &newSys,
		ValueSecondary:  &bpDia,
		Reason:          "typo correction",
	}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for caregiver without EDIT_HEALTH, got %v", err)
	}

	// Caregiver WITHOUT health=true must get ErrAccessDenied when starting check-in session
	if _, err := svc.CreateCheckinSession(ctx, caregiverNoHealthID, profileID, "cg-sess-1", "vi"); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for caregiver without WRITE_HEALTH on check-in, got %v", err)
	}
}
