package medication_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"healthmata/internal/medication/dto"
	mederrors "healthmata/internal/medication/errors"
	"healthmata/internal/medication/model"
	"healthmata/internal/medication/repository"
	"healthmata/internal/medication/service"
	"healthmata/pkg/authz"
)

type stubProfileAuthorizer struct {
	access *authz.ProfileAccess
	err    error
	calls  int
}

func (s *stubProfileAuthorizer) AuthorizeProfile(ctx context.Context, actorID, profileID string) (*authz.ProfileAccess, error) {
	return s.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
}

func (s *stubProfileAuthorizer) AuthorizeProfileScope(_ context.Context, _, _ string, required authz.Scope) (*authz.ProfileAccess, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	cp := *s.access
	if cp.IsOwner {
		cp.Scopes = authz.AllScopes()
		return &cp, nil
	}
	// If legacy test didn't populate Scopes/IsOwner explicitly, treat owner match as owner.
	if !cp.Scopes.HasAnyRead() && cp.GrantID == "" {
		cp.IsOwner = true
		cp.Scopes = authz.AllScopes()
		return &cp, nil
	}
	if !cp.Scopes.Satisfies(required) {
		return nil, authz.ErrProfileForbidden
	}
	return &cp, nil
}

type stubTodayEnricher struct {
	hs  *dto.TodayHealthSummary
	rs  *dto.TodayReminderSummary
	err error
}

func (e *stubTodayEnricher) LoadTodayExtras(_ context.Context, _, _ string, _, _ time.Time) (*dto.TodayHealthSummary, *dto.TodayReminderSummary, error) {
	return e.hs, e.rs, e.err
}

func TestBuildBatchInsertOccurrencesQuery(t *testing.T) {
	now := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)

	if q, args := repository.BuildBatchInsertOccurrencesQuery(nil); q != "" || len(args) != 0 {
		t.Fatalf("expected empty query for nil input, got %q / %d args", q, len(args))
	}

	for _, count := range []int{1, 3, 90} {
		t.Run(fmt.Sprintf("%d_rows", count), func(t *testing.T) {
			occs := make([]model.DoseOccurrence, count)
			for i := 0; i < count; i++ {
				occs[i] = model.DoseOccurrence{
					ID:              fmt.Sprintf("occ_%d", i),
					ScheduleID:      "11111111-1111-4111-8111-111111111111",
					ScheduleVersion: 1,
					ProfileID:       "22222222-2222-4222-8222-222222222222",
					ScheduledAt:     now.Add(time.Duration(i) * time.Hour),
					Timezone:        model.DefaultTimezone,
					Status:          model.OccurrenceStatusPending,
					Version:         1,
					CreatedAt:       now,
				}
			}
			q, args := repository.BuildBatchInsertOccurrencesQuery(occs)
			if len(args) != count*9 {
				t.Fatalf("expected %d args, got %d", count*9, len(args))
			}
			if !strings.HasPrefix(q, "INSERT INTO dose_occurrences ") {
				t.Fatalf("unexpected query prefix: %s", q)
			}
			if got := strings.Count(q, "($"); got != count {
				t.Fatalf("expected %d row tuples, got %d", count, got)
			}
			lastPlaceholder := fmt.Sprintf("$%d)", count*9)
			if !strings.HasSuffix(q, lastPlaceholder) {
				t.Fatalf("expected query to end with %s, got tail %q", lastPlaceholder, q[len(q)-12:])
			}
		})
	}
}

func TestMedicationService_DelegatesToProfileAuthorizer(t *testing.T) {
	const (
		actorID   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		profileID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	)

	repo := newMockDoseRepo()
	auth := &stubProfileAuthorizer{
		access: &authz.ProfileAccess{
			ProfileID:      profileID,
			OwnerAccountID: actorID,
			Timezone:       model.DefaultTimezone,
		},
	}
	svc := service.NewMedicationServiceWithDeps(repo, repo, auth, nil)

	if _, err := svc.GetToday(context.Background(), actorID, profileID, "2026-12-28"); err != nil {
		t.Fatalf("expected authorized GetToday to succeed, got %v", err)
	}
	if auth.calls != 1 {
		t.Fatalf("expected 1 authorizer call, got %d", auth.calls)
	}

	auth.err = authz.ErrProfileForbidden
	if _, err := svc.GetToday(context.Background(), actorID, profileID, "2026-12-28"); !errors.Is(err, mederrors.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied, got %v", err)
	}

	auth.err = authz.ErrProfileNotFound
	if _, err := svc.GetToday(context.Background(), actorID, profileID, "2026-12-28"); !errors.Is(err, mederrors.ErrProfileNotFound) {
		t.Fatalf("expected ErrProfileNotFound, got %v", err)
	}
}

func TestGetOperationStatus_PostRevocationGuard(t *testing.T) {
	const (
		actorID   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		profileID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		opID      = "op-qa-02a"
	)
	pid := profileID

	repo := newMockDoseRepo()
	repo.operations[actorID+":"+opID] = &model.Operation{
		ID:              opID,
		ActorAccountID:  actorID,
		ProfileID:       &pid,
		ResourceScope:   model.ResourceScopeDoseOccurrence,
		CommandType:     model.CommandRecordDoseEvent,
		Status:          model.OperationStatusSucceeded,
		ResponsePayload: []byte(`{"ok":true}`),
		CreatedAt:       time.Now().UTC(),
	}

	auth := &stubProfileAuthorizer{
		access: &authz.ProfileAccess{
			ProfileID:      profileID,
			OwnerAccountID: actorID,
			Timezone:       model.DefaultTimezone,
		},
	}
	svc := service.NewMedicationServiceWithDeps(repo, repo, auth, nil)

	// While actor still holds access, operation result is returned.
	resp, err := svc.GetOperationStatus(context.Background(), actorID, opID)
	if err != nil {
		t.Fatalf("expected GetOperationStatus to succeed while authorized, got %v", err)
	}
	if resp.OperationID != opID {
		t.Fatalf("unexpected operation_id: %q", resp.OperationID)
	}

	// After grant revocation (QA-02A), actor must be denied reading cached payload for that profile.
	auth.err = authz.ErrProfileForbidden
	if _, err := svc.GetOperationStatus(context.Background(), actorID, opID); !errors.Is(err, mederrors.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied after revocation, got %v", err)
	}
}

func TestGetToday_AggregatedSummariesAndGracefulFallback(t *testing.T) {
	const (
		actorID   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		profileID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	)
	latest := "2026-12-28T07:30:00Z"
	repo := newMockDoseRepo()
	auth := &stubProfileAuthorizer{
		access: &authz.ProfileAccess{
			ProfileID:      profileID,
			OwnerAccountID: actorID,
			Timezone:       model.DefaultTimezone,
		},
	}

	// With enricher wired
	enricher := &stubTodayEnricher{
		hs: &dto.TodayHealthSummary{
			TodayRecordsCount: 2,
			CheckedInToday:    true,
			LatestMetricType:  "BLOOD_PRESSURE",
			LatestRecordedAt:  &latest,
		},
		rs: &dto.TodayReminderSummary{
			Enabled:         true,
			LeadTimeMinutes: 10,
		},
	}
	svc := service.NewMedicationServiceWithDeps(repo, repo, auth, enricher)
	today, err := svc.GetToday(context.Background(), actorID, profileID, "2026-12-28")
	if err != nil {
		t.Fatalf("GetToday failed: %v", err)
	}
	if today.HealthSummary == nil || today.HealthSummary.TodayRecordsCount != 2 || !today.HealthSummary.CheckedInToday {
		t.Fatalf("unexpected health_summary: %+v", today.HealthSummary)
	}
	if today.ReminderSummary == nil || !today.ReminderSummary.Enabled || today.ReminderSummary.LeadTimeMinutes != 10 {
		t.Fatalf("unexpected reminder_summary: %+v", today.ReminderSummary)
	}

	// Without enricher -> omitted cleanly
	svcNil := service.NewMedicationServiceWithDeps(repo, repo, auth, nil)
	todayNil, err := svcNil.GetToday(context.Background(), actorID, profileID, "2026-12-28")
	if err != nil {
		t.Fatalf("GetToday without enricher failed: %v", err)
	}
	if todayNil.HealthSummary != nil || todayNil.ReminderSummary != nil {
		t.Fatalf("expected nil summaries when enricher is nil, got %+v / %+v", todayNil.HealthSummary, todayNil.ReminderSummary)
	}

	// Enricher error degrades gracefully without breaking medication Today view
	svcErr := service.NewMedicationServiceWithDeps(repo, repo, auth, &stubTodayEnricher{err: errors.New("boom")})
	todayErr, err := svcErr.GetToday(context.Background(), actorID, profileID, "2026-12-28")
	if err != nil {
		t.Fatalf("expected graceful degradation on enricher error, got %v", err)
	}
	if todayErr.HealthSummary != nil || todayErr.ReminderSummary != nil {
		t.Fatalf("expected nil summaries on enricher error")
	}
}

func TestCreateSchedule_ConcurrentIdempotencySameScheduleID(t *testing.T) {
	const (
		actorID   = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		profileID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		idemKey   = "idem-concurrent-create-001"
		workers   = 10
	)
	repo := newMockDoseRepo()
	auth := &stubProfileAuthorizer{
		access: &authz.ProfileAccess{
			ProfileID:      profileID,
			OwnerAccountID: actorID,
			Timezone:       model.DefaultTimezone,
		},
	}
	svc := service.NewMedicationServiceWithDeps(repo, repo, auth, nil)

	req := dto.CreateScheduleRequest{
		MedicationName: "Vitamin D",
		Instructions:   "After breakfast",
		Recurrence: dto.RecurrenceRule{
			Type:       model.RecurrenceDaily,
			LocalTimes: []string{"08:00"},
			StartDate:  "2026-12-28",
		},
	}

	var wg sync.WaitGroup
	results := make([]string, workers)
	errs := make([]error, workers)
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			resp, err := svc.CreateSchedule(context.Background(), actorID, profileID, idemKey, req)
			errs[idx] = err
			if resp != nil {
				results[idx] = resp.ScheduleID
			}
		}(i)
	}
	close(start)
	wg.Wait()

	var expectedID string
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d failed: %v", i, errs[i])
		}
		if results[i] == "" {
			t.Fatalf("goroutine %d returned empty schedule_id", i)
		}
		if expectedID == "" {
			expectedID = results[i]
		} else if results[i] != expectedID {
			t.Fatalf("goroutine %d returned phantom schedule_id %q, want %q", i, results[i], expectedID)
		}
	}
	if len(repo.schedules) != 1 {
		t.Fatalf("expected exactly 1 persisted schedule, got %d", len(repo.schedules))
	}
}

func TestFlow06_CaregiverScopedAccessAndTodayFiltering(t *testing.T) {
	const (
		ownerID     = "11111111-1111-4111-8111-111111111111"
		caregiverID = "22222222-2222-4222-8222-222222222222"
		profileID   = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
		occID       = "occ_flow06_test"
	)

	repo := newMockDoseRepo()
	repo.occurrences = append(repo.occurrences, model.DoseOccurrence{
		ID:              occID,
		ScheduleID:      "33333333-3333-4333-8333-333333333333",
		ScheduleVersion: 1,
		ProfileID:       profileID,
		ScheduledAt:     time.Date(2026, 12, 28, 1, 0, 0, 0, time.UTC),
		Timezone:        model.DefaultTimezone,
		Status:          model.OccurrenceStatusPending,
		Version:         1,
	})
	latest := "2026-12-28T07:00:00Z"
	enricher := &stubTodayEnricher{
		hs: &dto.TodayHealthSummary{TodayRecordsCount: 3, CheckedInToday: true, LatestMetricType: "HEART_RATE", LatestRecordedAt: &latest},
		rs: &dto.TodayReminderSummary{Enabled: true, LeadTimeMinutes: 10},
	}

	// Caregiver with medicine=true ONLY (no health, no write, no edit)
	auth := &stubProfileAuthorizer{
		access: &authz.ProfileAccess{
			ProfileID:      profileID,
			OwnerAccountID: ownerID,
			Timezone:       model.DefaultTimezone,
			IsOwner:        false,
			GrantID:        "44444444-4444-4444-8444-444444444444",
			Scopes:         authz.GrantScopes{Medicine: true},
		},
	}
	svc := service.NewMedicationServiceWithDeps(repo, repo, auth, enricher)

	today, err := svc.GetToday(context.Background(), caregiverID, profileID, "2026-12-28")
	if err != nil {
		t.Fatalf("expected medicine view-only caregiver to read today, got %v", err)
	}
	if today.SharedSections == nil || !today.SharedSections.Medicine || today.SharedSections.Health {
		t.Fatalf("unexpected shared_sections: %+v", today.SharedSections)
	}
	if today.HealthSummary != nil || today.ReminderSummary != nil {
		t.Fatalf("unshared health_summary and owner reminder_summary must be stripped for caregiver")
	}
	if len(today.Items) != 1 || len(today.Items[0].AllowedActions) != 0 {
		t.Fatalf("expected 1 read-only item with empty allowed_actions, got %+v", today.Items)
	}

	// Caregiver without write cannot CONFIRM_TAKEN
	if _, err := svc.RecordDoseEvent(context.Background(), caregiverID, profileID, occID, "k-w", dto.RecordDoseEventRequest{
		Type: model.DoseEventConfirmTaken, ExpectedVersion: 1,
	}); !errors.Is(err, mederrors.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for CONFIRM_TAKEN without write scope, got %v", err)
	}

	// Owner-only mutation blocked for caregiver even with write=true
	auth.access.Scopes = authz.GrantScopes{Schedule: true, Medicine: true, Health: true, Write: true, Edit: true}
	if _, err := svc.CreateSchedule(context.Background(), caregiverID, profileID, "k-cs", dto.CreateScheduleRequest{
		MedicationName: "X", Recurrence: dto.RecurrenceRule{Type: model.RecurrenceDaily, LocalTimes: []string{"08:00"}, StartDate: "2026-12-28"},
	}); !errors.Is(err, mederrors.ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for caregiver creating owner schedule, got %v", err)
	}
}
