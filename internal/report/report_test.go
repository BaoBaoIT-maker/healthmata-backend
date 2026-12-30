package report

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

	"healthmata/internal/health"
	"healthmata/pkg/authz"
	"healthmata/pkg/gemini"
	"healthmata/pkg/id"
)

type stubAuthz struct{ ownerID string }

func (a *stubAuthz) AuthorizeProfile(ctx context.Context, actorID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
}

func (a *stubAuthz) AuthorizeProfileScope(_ context.Context, actorID, profileID string, _ authz.Scope) (*authz.ProfileAccess, error) {
	if actorID == "" {
		return nil, authz.ErrAuthRequired
	}
	if !id.IsValidUUID(profileID) {
		return nil, authz.ErrInvalidProfileID
	}
	if actorID != a.ownerID {
		return nil, authz.ErrProfileForbidden
	}
	return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: a.ownerID, Timezone: "Asia/Ho_Chi_Minh", IsOwner: true, Scopes: authz.AllScopes()}, nil
}

type stubHealthReader struct {
	data HealthSnapshotData
}

func (s *stubHealthReader) ReadHealthSnapshot(_ context.Context, _, profileID string, periodDays int, endDateStr, _ string) (*HealthSnapshotData, error) {
	cp := s.data
	cp.Analysis.ProfileID = profileID
	cp.Analysis.PeriodDays = periodDays
	cp.Analysis.ToDate = endDateStr
	cp.Analysis.FromDate = "2026-11-16"
	return &cp, nil
}

type stubMedReader struct{ data MedicationSnapshotData }

func (s *stubMedReader) ReadMedicationSnapshot(_ context.Context, _ string, _, _ time.Time) (*MedicationSnapshotData, error) {
	cp := s.data
	return &cp, nil
}

type memReportRepo struct {
	mu          sync.Mutex
	jobs        map[string]ReportJob
	generations map[string]AIReportGeneration
	operations  map[string]string
}

func newMemReportRepo() *memReportRepo {
	return &memReportRepo{
		jobs:        map[string]ReportJob{},
		generations: map[string]AIReportGeneration{},
		operations:  map[string]string{},
	}
}

func (m *memReportRepo) CreateReportJobTx(_ context.Context, job ReportJob, idempotencyKey, payloadHash string) (*ReportJob, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if idempotencyKey != "" {
		if prev, ok := m.operations[job.ActorAccountID+"|"+idempotencyKey]; ok {
			parts := strings.SplitN(prev, "|", 2)
			if parts[0] != payloadHash {
				return nil, "", false, ErrOperationKeyReused
			}
			j := m.jobs[parts[1]]
			return &j, idempotencyKey, true, nil
		}
	}
	opID := idempotencyKey
	if opID == "" {
		opID = id.NewUUID()
	}
	job.Status = StatusQueued
	job.Version = 1
	m.jobs[job.ID] = job
	m.operations[job.ActorAccountID+"|"+opID] = payloadHash + "|" + job.ID
	return &job, opID, false, nil
}

func (m *memReportRepo) GetReportJob(_ context.Context, profileID, reportID string) (*ReportJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[reportID]
	if !ok || j.ProfileID != profileID {
		return nil, ErrNotFound
	}
	return &j, nil
}

func (m *memReportRepo) ListReportJobs(_ context.Context, profileID string, _ *time.Time, _ string, limit int) ([]ReportSummaryItem, *string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []ReportSummaryItem
	for _, j := range m.jobs {
		if j.ProfileID == profileID {
			out = append(out, ReportSummaryItem{
				ReportID: j.ID, PeriodDays: j.PeriodDays, FromDate: j.FromDate, ToDate: j.ToDate,
				Status: j.Status, DefaultLocale: j.DefaultLocale, IncludeHealth: j.IncludeHealth,
				IncludeMedication: j.IncludeMedication, CreatedAt: j.CreatedAt, CompletedAt: j.CompletedAt,
			})
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil, false, nil
}

func (m *memReportRepo) ClaimReportJob(_ context.Context, reportID string, staleBefore, nowUTC time.Time) (*ReportJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[reportID]
	if !ok {
		return nil, false, nil
	}
	if j.Status == StatusQueued || ((j.Status == StatusGenerating || j.Status == StatusValidating) && j.UpdatedAt.Before(staleBefore)) {
		j.Status = StatusGenerating
		j.UpdatedAt = nowUTC
		m.jobs[reportID] = j
		return &j, true, nil
	}
	return nil, false, nil
}

func (m *memReportRepo) MarkJobValidating(_ context.Context, reportID string, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[reportID]; ok {
		j.Status = StatusValidating
		j.UpdatedAt = nowUTC
		m.jobs[reportID] = j
	}
	return nil
}

func (m *memReportRepo) SaveGeneration(_ context.Context, gen AIReportGeneration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.generations[gen.ReportID+"|"+gen.Locale] = gen
	return nil
}

func (m *memReportRepo) SaveGenerationAndMarkReadyTx(_ context.Context, gen AIReportGeneration, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.generations[gen.ReportID+"|"+gen.Locale] = gen
	if j, ok := m.jobs[gen.ReportID]; ok {
		j.Status = StatusReady
		j.UpdatedAt = nowUTC
		j.CompletedAt = &nowUTC
		m.jobs[gen.ReportID] = j
	}
	return nil
}

func (m *memReportRepo) MarkJobFailed(_ context.Context, reportID, errCode, errMsg string, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[reportID]; ok {
		j.Status = StatusFailed
		j.ErrorCode = errCode
		j.ErrorMessage = errMsg
		j.UpdatedAt = nowUTC
		m.jobs[reportID] = j
	}
	return nil
}

func (m *memReportRepo) ResetJobForRetryTx(_ context.Context, actorID, profileID, reportID, idempotencyKey, payloadHash string, staleBefore, nowUTC time.Time) (*ReportJob, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if idempotencyKey != "" {
		if prev, ok := m.operations[actorID+"|"+idempotencyKey]; ok {
			parts := strings.SplitN(prev, "|", 2)
			if parts[0] != payloadHash {
				return nil, "", false, ErrOperationKeyReused
			}
			j := m.jobs[parts[1]]
			return &j, idempotencyKey, true, nil
		}
	}
	j, ok := m.jobs[reportID]
	if !ok || j.ProfileID != profileID {
		return nil, "", false, ErrNotFound
	}
	if j.Status != StatusFailed && !j.UpdatedAt.Before(staleBefore) {
		return nil, "", false, ErrRetryNotAllowed
	}
	opID := idempotencyKey
	if opID == "" {
		opID = id.NewUUID()
	}
	j.Status = StatusQueued
	j.ErrorCode = ""
	j.ErrorMessage = ""
	j.Version++
	j.UpdatedAt = nowUTC
	m.jobs[reportID] = j
	m.operations[actorID+"|"+opID] = payloadHash + "|" + j.ID
	return &j, opID, false, nil
}

func (m *memReportRepo) GetGeneration(_ context.Context, reportID, loc string) (*AIReportGeneration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.generations[reportID+"|"+loc]
	if !ok {
		return nil, nil
	}
	return &g, nil
}

func (m *memReportRepo) ListStaleOrQueuedJobs(_ context.Context, _ time.Time, _ int) ([]ReportJob, error) {
	return nil, nil
}

func sampleHealthSnapshot(srcID string) HealthSnapshotData {
	avgSleep := 6.5
	score := 72
	var a health.AnalysisResponse
	a.Timezone = "Asia/Ho_Chi_Minh"
	a.Coverage.TotalDays = 30
	a.Coverage.AnsweredDays = 10
	a.Coverage.MissingDays = 20
	a.SummaryStats.AvgSleepHours = &avgSleep
	a.TrackingScore.Score = &score
	a.TrackingScore.IsDemoMetric = true
	a.DailySeries = []health.AnalysisDailyPoint{
		{Date: "2026-12-14", SleepHours: &avgSleep},
		{Date: "2026-12-15"},
	}
	return HealthSnapshotData{
		Analysis: a,
		ObservedCooccurrences: []CooccurrenceSignal{
			{Pattern: "symptom_with_short_sleep", MatchDays: 2, SourceIDs: []string{srcID}},
		},
		SourceIDs: []string{srcID},
	}
}

func TestOutputValidator_4Layers(t *testing.T) {
	srcID := id.NewUUID()
	hSnap := sampleHealthSnapshot(srcID)
	snap := ReportSnapshot{
		PeriodDays: 30,
		Health:     &hSnap,
		SourceIDs:  []string{srcID},
	}
	v := NewOutputValidator()
	sleep := 6.5

	valid := ReportSections{
		CitedMetrics: CitedMetrics{PeriodDays: 30, AnsweredDays: 10, AvgSleepHours: &sleep},
		Overview:     OverviewSection{Summary: "Summary ok", KeyFocus: "Keep logging"},
		Signals:      []SignalFactorItem{{Title: "T", Detail: "D", SourceIDs: []string{srcID}}},
		TrackingPlan: TrackingPlanSection{Next7Days: []string{"Log daily"}, LongerTerm: []string{"Compare"}},
		SpecialistAdvice: SpecialistNextStepsSection{
			DiscussionQuestions: []string{"What should I track next?"},
			Disclaimer:          "Not a diagnosis.",
		},
	}
	if res := v.Validate(snap, valid); !res.Passed {
		t.Fatalf("expected valid sections to pass, got %v", res.Failures)
	}

	// Layer 2: Hallucinated source_id
	badSource := valid
	badSource.Signals = []SignalFactorItem{{Title: "T", Detail: "D", SourceIDs: []string{"fake-source-999"}}}
	if res := v.Validate(snap, badSource); res.Passed {
		t.Fatal("expected hallucinated source_id to fail validation")
	}

	// Layer 3: Arithmetic mismatch
	badSleepVal := 9.5
	badMath := valid
	badMath.CitedMetrics.AvgSleepHours = &badSleepVal
	if res := v.Validate(snap, badMath); res.Passed {
		t.Fatal("expected mismatched avg_sleep_hours to fail validation")
	}

	// Layer 4: Medical boundary violation (prescribing / altering medication)
	badMed := valid
	badMed.Overview.Summary = "Bạn nên ngừng thuốc huyết áp ngay lập tức."
	if res := v.Validate(snap, badMed); res.Passed {
		t.Fatal("expected forbidden medication cessation advice to fail validation")
	}
}

func TestReportFlow_SnapshotImmutabilityGeminiAndFallback(t *testing.T) {
	now := time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC)
	actorID := id.NewUUID()
	profileID := id.NewUUID()
	srcID := id.NewUUID()

	healthRdr := &stubHealthReader{data: sampleHealthSnapshot(srcID)}
	medRdr := &stubMedReader{data: MedicationSnapshotData{SchedulesCount: 1, TotalOccurrences: 30, TakenCount: 28, SourceIDs: []string{"occ-1"}}}
	repo := newMemReportRepo()

	// Gemini returns valid JSON citing srcID and containing an HTML script tag to verify XSS escaping on render
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sec := ReportSections{
			CitedMetrics: CitedMetrics{PeriodDays: 30, AnsweredDays: 10, AvgSleepHours: healthRdr.data.Analysis.SummaryStats.AvgSleepHours},
			Overview:     OverviewSection{Summary: "Tóm tắt 30 ngày <script>alert(1)</script>", KeyFocus: "Theo dõi giấc ngủ"},
			Signals:      []SignalFactorItem{{Title: "Ngủ ngắn", Detail: "2 ngày ngủ ngắn", SourceIDs: []string{srcID}, NeedsMoreData: false}},
			TrackingPlan: TrackingPlanSection{Next7Days: []string{"Ghi đủ 7 ngày"}, LongerTerm: []string{"So sánh kỳ sau"}},
			SpecialistAdvice: SpecialistNextStepsSection{
				DiscussionQuestions: []string{"Tôi nên theo dõi thêm chỉ số nào?"},
				Disclaimer:          "Không thay thế chẩn đoán y khoa.",
			},
		}
		secBytes, _ := json.Marshal(sec)
		wrapper, _ := json.Marshal(map[string]any{
			"candidates": []any{map[string]any{"content": map[string]any{"parts": []any{map[string]any{"text": string(secBytes)}}}}},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(wrapper)
	}))
	defer srv.Close()

	gemClient := gemini.NewClient("key", "gemini-flash-lite-latest", srv.URL, 2*time.Second)
	worker := NewBoundedWorker(repo, NewGeminiNarrativeGenerator(gemClient), NewTemplateFallbackGenerator(), NewOutputValidator(), "GEMINI", 2)
	// Synchronous dispatcher for deterministic unit testing
	svc := NewService(repo, &stubAuthz{ownerID: actorID}, healthRdr, medRdr, nil, worker).(*serviceImpl)
	svc.nowFn = func() time.Time { return now }

	ctx := context.Background()
	// Reject end_date in the future and scope.health = false
	if _, err := svc.CreateReport(ctx, actorID, profileID, "", CreateReportRequest{PeriodDays: 30, EndDate: "2099-01-01"}); err == nil {
		t.Fatal("expected future end_date rejection")
	}
	if _, err := svc.CreateReport(ctx, actorID, profileID, "", CreateReportRequest{PeriodDays: 30, Scope: &ReportScope{Health: false, Medication: true}}); err == nil {
		t.Fatal("expected scope.health=false rejection")
	}

	accepted, err := svc.CreateReport(ctx, actorID, profileID, "rep-k1", CreateReportRequest{
		PeriodDays: 30, Locale: "vi", Scope: &ReportScope{Health: true, Medication: true},
	})
	if err != nil {
		t.Fatalf("create report failed: %v", err)
	}

	// Not ready yet -> RenderReportFile must return ErrReportNotReady
	if _, _, err := svc.RenderReportFile(ctx, actorID, profileID, accepted.ReportID, "vi"); err == nil {
		t.Fatal("expected ErrReportNotReady before worker completes")
	}

	// Mutate live health reader AFTER snapshot was frozen -> report must keep original 10 answered_days
	healthRdr.data.Analysis.Coverage.AnsweredDays = 99
	worker.ProcessJob(ctx, accepted.ReportID, "vi")

	detail, err := svc.GetReportDetail(ctx, actorID, profileID, accepted.ReportID, "vi")
	if err != nil || detail.Status != StatusReady {
		t.Fatalf("expected READY report, got status=%s err=%v", detail.Status, err)
	}
	if detail.Snapshot.Health.Analysis.Coverage.AnsweredDays != 10 {
		t.Fatalf("snapshot mutated after creation: got %d, want 10", detail.Snapshot.Health.Analysis.Coverage.AnsweredDays)
	}
	if detail.Provenance.GenerationSource != GenerationSourceGemini {
		t.Fatalf("expected GEMINI generation source, got %s", detail.Provenance.GenerationSource)
	}

	htmlOut, filename, err := svc.RenderReportFile(ctx, actorID, profileID, accepted.ReportID, "vi")
	if err != nil {
		t.Fatalf("render HTML failed: %v", err)
	}
	if !strings.HasSuffix(filename, ".html") || !strings.Contains(htmlOut, "<svg") || strings.Contains(htmlOut, "<script>alert(1)</script>") {
		t.Fatalf("expected safe A4 HTML with inline SVG and escaped script tag")
	}
}

func TestReportHTTP_CreateAccepted202(t *testing.T) {
	gin.SetMode(gin.TestMode)
	actorID := id.NewUUID()
	profileID := id.NewUUID()
	repo := newMemReportRepo()
	healthRdr := &stubHealthReader{data: sampleHealthSnapshot(id.NewUUID())}
	worker := NewBoundedWorker(repo, nil, NewTemplateFallbackGenerator(), NewOutputValidator(), "RULE", 2)
	svc := NewService(repo, &stubAuthz{ownerID: actorID}, healthRdr, nil, nil, worker)

	router := gin.New()
	api := router.Group("/api/v1")
	authMW := func(c *gin.Context) { c.Set(ContextKeyUserID, actorID); c.Next() }
	RegisterRoutes(api, NewHandler(svc), authMW)

	body, _ := json.Marshal(CreateReportRequest{PeriodDays: 30, Locale: "vi"})
	req, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/profiles/%s/reports", profileID), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d: %s", rec.Code, rec.Body.String())
	}

	// Empty POST body must also succeed with defaults (period_days=30, end_date=today)
	emptyReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/profiles/%s/reports", profileID), nil)
	emptyRec := httptest.NewRecorder()
	router.ServeHTTP(emptyRec, emptyReq)
	if emptyRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted for empty POST body, got %d: %s", emptyRec.Code, emptyRec.Body.String())
	}
}

type stubEntitlement struct {
	allow bool
}

func (s stubEntitlement) HasFeature(context.Context, string, string) (bool, error) {
	return s.allow, nil
}

func TestReport_FamilyPlusTemplateEntitlementGate(t *testing.T) {
	actorID := id.NewUUID()
	profileID := id.NewUUID()
	repo := newMemReportRepo()
	healthRdr := &stubHealthReader{data: sampleHealthSnapshot(id.NewUUID())}
	worker := NewBoundedWorker(repo, nil, NewTemplateFallbackGenerator(), NewOutputValidator(), "RULE", 2)

	svcFree := NewService(repo, &stubAuthz{ownerID: actorID}, healthRdr, nil, nil, worker).(*serviceImpl)
	svcFree.entitlement = stubEntitlement{allow: false}

	// 1. STANDARD (or omitted) always succeeds even without Family Plus
	if _, err := svcFree.CreateReport(context.Background(), actorID, profileID, "k-std", CreateReportRequest{PeriodDays: 30, Locale: "vi"}); err != nil {
		t.Fatalf("expected STANDARD report free, got %v", err)
	}

	// 2. FAMILY_PLUS denied without entitlement -> 403 ENTITLEMENT_REQUIRED
	if _, err := svcFree.CreateReport(context.Background(), actorID, profileID, "k-plus-deny", CreateReportRequest{PeriodDays: 30, Locale: "vi", Template: TemplateFamilyPlus}); err == nil {
		t.Fatalf("expected ErrEntitlementRequired for FAMILY_PLUS without entitlement")
	} else if code, status := FromError(err); code != ENTITLEMENT_REQUIRED || status != http.StatusForbidden {
		t.Fatalf("expected 403 ENTITLEMENT_REQUIRED, got %d %s", status, code)
	}

	// 3. Invalid template -> 422 VALIDATION_FAILED
	if _, err := svcFree.CreateReport(context.Background(), actorID, profileID, "k-bad-tmpl", CreateReportRequest{PeriodDays: 30, Locale: "vi", Template: "INVALID"}); err == nil {
		t.Fatalf("expected ErrValidationFailed for invalid template")
	}

	// 4. FAMILY_PLUS succeeds with entitlement and records Template in snapshot
	svcPlus := NewService(repo, &stubAuthz{ownerID: actorID}, healthRdr, nil, nil, worker).(*serviceImpl)
	svcPlus.entitlement = stubEntitlement{allow: true}
	acc, err := svcPlus.CreateReport(context.Background(), actorID, profileID, "k-plus-ok", CreateReportRequest{PeriodDays: 30, Locale: "vi", Template: TemplateFamilyPlus})
	if err != nil {
		t.Fatalf("expected FAMILY_PLUS report accepted with entitlement, got %v", err)
	}
	if got := repo.jobs[acc.ReportID].Snapshot.Template; got != TemplateFamilyPlus {
		t.Fatalf("expected snapshot template FAMILY_PLUS, got %q", got)
	}

	// 5. Reusing Idempotency-Key with a different template -> 409 OPERATION_KEY_REUSED
	if _, err := svcPlus.CreateReport(context.Background(), actorID, profileID, "k-plus-ok", CreateReportRequest{PeriodDays: 30, Locale: "vi", Template: TemplateStandard}); err == nil {
		t.Fatalf("expected ErrOperationKeyReused when changing template with same Idempotency-Key")
	}
}
