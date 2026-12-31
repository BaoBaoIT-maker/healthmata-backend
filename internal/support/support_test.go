package support

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	authmodel "healthmata/internal/auth/model"
	"healthmata/pkg/id"
)

type memSupportRepo struct {
	mu     sync.Mutex
	cases  map[string]*SupportCase
	events map[string][]SupportCaseEvent
	ops    map[string]string
}

func newMemSupportRepo() *memSupportRepo {
	return &memSupportRepo{
		cases:  map[string]*SupportCase{},
		events: map[string][]SupportCaseEvent{},
		ops:    map[string]string{},
	}
}

func (m *memSupportRepo) filterEvents(caseID string, includeInternal bool) []SupportCaseEvent {
	out := []SupportCaseEvent{}
	for _, e := range m.events[caseID] {
		if includeInternal || e.Visibility == VisibilityPublic {
			out = append(out, e)
		}
	}
	return out
}

func (m *memSupportRepo) CreateCaseTx(_ context.Context, c SupportCase, key, hash string, nowUTC time.Time) (*CaseDetailResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key != "" {
		if prev, ok := m.ops[*c.ReporterAccountID+"|"+key]; ok && prev != hash {
			return nil, ErrOperationKeyReused
		}
	}
	c.Status = StatusReceived
	c.DecisionAction = ActionNone
	c.Version = 1
	c.CreatedAt = nowUTC
	c.UpdatedAt = nowUTC
	cp := c
	m.cases[c.ID] = &cp
	ev := SupportCaseEvent{ID: id.NewUUID(), CaseID: c.ID, ActorAccountID: c.ReporterAccountID, EventType: EventSubmitted, Visibility: VisibilityPublic, Content: c.Description, CreatedAt: nowUTC}
	m.events[c.ID] = []SupportCaseEvent{ev}
	if key != "" {
		m.ops[*c.ReporterAccountID+"|"+key] = hash
	}
	return &CaseDetailResponse{OperationID: key, Case: cp, Events: []SupportCaseEvent{ev}}, nil
}

func (m *memSupportRepo) GetCaseDetail(_ context.Context, caseID string, includeInternal bool) (*CaseDetailResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cases[caseID]
	if !ok {
		return nil, ErrNotFound
	}
	return &CaseDetailResponse{Case: *c, Events: m.filterEvents(caseID, includeInternal)}, nil
}

func (m *memSupportRepo) ListCasesByReporter(_ context.Context, reporterID, _ string, _ int) ([]SupportCase, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []SupportCase{}
	for _, c := range m.cases {
		if c.ReporterAccountID != nil && *c.ReporterAccountID == reporterID {
			out = append(out, *c)
		}
	}
	return out, nil
}

func (m *memSupportRepo) ListCasesForOps(_ context.Context, team, _, _ string, _ int) ([]SupportCase, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []SupportCase{}
	for _, c := range m.cases {
		if team == "" || c.AssignedTeam == team || (c.AssignedTeam == "" && c.Category == team) {
			out = append(out, *c)
		}
	}
	return out, nil
}

func (m *memSupportRepo) AddSupplementTx(_ context.Context, caseID, actorID, content string, nowUTC time.Time) (*CaseDetailResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cases[caseID]
	if !ok {
		return nil, ErrNotFound
	}
	if c.ReporterAccountID == nil || *c.ReporterAccountID != actorID {
		return nil, ErrAccessDenied
	}
	c.Version++
	c.UpdatedAt = nowUTC
	m.events[caseID] = append(m.events[caseID], SupportCaseEvent{ID: id.NewUUID(), CaseID: caseID, ActorAccountID: &actorID, EventType: EventSupplement, Visibility: VisibilityPublic, Content: content, CreatedAt: nowUTC})
	return &CaseDetailResponse{Case: *c, Events: m.filterEvents(caseID, false)}, nil
}

func (m *memSupportRepo) RouteCaseTx(_ context.Context, caseID, staffID, team, note string, expectedVersion int, nowUTC time.Time) (*CaseDetailResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cases[caseID]
	if !ok {
		return nil, ErrNotFound
	}
	if c.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	c.AssignedTeam = team
	c.AssignedStaffID = &staffID
	if c.Status == StatusReceived {
		c.Status = StatusInReview
	}
	c.Version++
	c.UpdatedAt = nowUTC
	m.events[caseID] = append(m.events[caseID], SupportCaseEvent{ID: id.NewUUID(), CaseID: caseID, ActorAccountID: &staffID, EventType: EventRouted, Visibility: VisibilityInternal, Content: note, CreatedAt: nowUTC})
	return &CaseDetailResponse{Case: *c, Events: m.filterEvents(caseID, true)}, nil
}

func (m *memSupportRepo) DecideCaseTx(_ context.Context, caseID, staffID, text, action string, expectedVersion int, nowUTC time.Time) (*CaseDetailResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cases[caseID]
	if !ok {
		return nil, ErrNotFound
	}
	if c.Version != expectedVersion {
		return nil, ErrVersionConflict
	}
	if c.ReporterAccountID != nil && *c.ReporterAccountID == staffID {
		return nil, ErrConflictOfInterest
	}
	if c.Status == StatusAppealed && c.DecidedByAccountID != nil && *c.DecidedByAccountID == staffID {
		return nil, ErrConflictOfInterest
	}
	c.Status = StatusDecided
	c.DecisionText = text
	c.DecisionAction = action
	c.DecidedByAccountID = &staffID
	c.DecidedAt = &nowUTC
	c.Version++
	ver := c.Version
	m.events[caseID] = append(m.events[caseID], SupportCaseEvent{ID: id.NewUUID(), CaseID: caseID, ActorAccountID: &staffID, EventType: EventDecided, Visibility: VisibilityPublic, DecisionVersion: &ver, Content: text, CreatedAt: nowUTC})
	return &CaseDetailResponse{Case: *c, Events: m.filterEvents(caseID, true)}, nil
}

func (m *memSupportRepo) AppealCaseTx(_ context.Context, caseID, actorID, reason string, expectedDecisionVersion int, key, hash string, nowUTC time.Time) (*CaseDetailResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.cases[caseID]
	if !ok {
		return nil, ErrNotFound
	}
	if c.ReporterAccountID == nil || *c.ReporterAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if c.Status != StatusDecided {
		return nil, ErrResourceState
	}
	if c.Version != expectedDecisionVersion {
		return nil, ErrVersionConflict
	}
	c.Status = StatusAppealed
	c.Version++
	m.events[caseID] = append(m.events[caseID], SupportCaseEvent{ID: id.NewUUID(), CaseID: caseID, ActorAccountID: &actorID, EventType: EventAppealed, Visibility: VisibilityPublic, DecisionVersion: &expectedDecisionVersion, Content: reason, CreatedAt: nowUTC})
	return &CaseDetailResponse{OperationID: key, Case: *c, Events: m.filterEvents(caseID, false)}, nil
}

type stubPayableHolder struct {
	heldBookingID string
}

func (h *stubPayableHolder) PlaceHoldForBooking(_ context.Context, bookingID, _, _ string) error {
	h.heldBookingID = bookingID
	return nil
}

func TestSupport_LifecycleVisibilityCOIAndHoldHook(t *testing.T) {
	repo := newMemSupportRepo()
	holder := &stubPayableHolder{}
	svc := NewService(repo, holder)
	ctx := context.Background()

	patientID := "11111111-1111-4111-8111-111111111111"
	supportID := "22222222-2222-4222-8222-222222222222"
	finance1 := "33333333-3333-4333-8333-333333333333"
	finance2 := "44444444-4444-4444-8444-444444444444"
	bookingID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"

	// 1. Submit requires confirm_submit=true
	if _, err := svc.SubmitCase(ctx, patientID, authmodel.RoleUser, "k1", SubmitCaseRequest{
		Category: CategoryPayment, Description: "Double charged", ConfirmSubmit: false,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed without confirm_submit, got %v", err)
	}

	sub, err := svc.SubmitCase(ctx, patientID, authmodel.RoleUser, "k-sub-1", SubmitCaseRequest{
		Category: CategoryPayment, BookingID: bookingID, ReferenceCode: "HM-001", Description: "Billing dispute", ConfirmSubmit: true,
	})
	if err != nil || sub.Case.Status != StatusReceived {
		t.Fatalf("SubmitCase failed: %+v err=%v", sub, err)
	}
	caseID := sub.Case.ID

	// 2. Supplement appends PUBLIC event
	sup, err := svc.AddSupplement(ctx, patientID, caseID, AddSupplementRequest{Content: "Receipt attached"})
	if err != nil || len(sup.Events) != 2 {
		t.Fatalf("AddSupplement failed: %+v err=%v", sup, err)
	}

	// 3. Route requires SUPPORT; INTERNAL event must NOT leak to patient view (s65)
	if _, err := svc.RouteCase(ctx, finance1, authmodel.RoleFinance, caseID, RouteCaseRequest{Team: CategoryPayment, ExpectedVersion: sup.Case.Version}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected non-SUPPORT route rejected, got %v", err)
	}
	routed, err := svc.RouteCase(ctx, supportID, authmodel.RoleSupport, caseID, RouteCaseRequest{Team: CategoryPayment, Note: "Internal routing note", ExpectedVersion: sup.Case.Version})
	if err != nil || routed.Case.Status != StatusInReview {
		t.Fatalf("RouteCase failed: %+v err=%v", routed, err)
	}
	patView, _ := svc.GetMyCaseDetail(ctx, patientID, caseID)
	for _, ev := range patView.Events {
		if ev.Visibility == VisibilityInternal {
			t.Fatalf("INTERNAL event leaked to patient view: %+v", ev)
		}
	}

	// 4. Decide PAYMENT requires FINANCE; triggers PayableHolder on HOLD
	if _, err := svc.DecideCase(ctx, supportID, authmodel.RoleSupport, caseID, DecideCaseRequest{DecisionText: "Nope", Action: ActionExplain, ExpectedVersion: routed.Case.Version}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected SUPPORT blocked from deciding PAYMENT case, got %v", err)
	}
	dec, err := svc.DecideCase(ctx, finance1, authmodel.RoleFinance, caseID, DecideCaseRequest{DecisionText: "Holding payout pending review", Action: ActionHold, ExpectedVersion: routed.Case.Version})
	if err != nil || dec.Case.Status != StatusDecided || holder.heldBookingID != bookingID {
		t.Fatalf("DecideCase HOLD failed: %+v holder=%q err=%v", dec, holder.heldBookingID, err)
	}

	// 5. Appeal attached to decision version; prior reviewer CANNOT re-decide appeal (COI)
	app, err := svc.AppealCase(ctx, patientID, caseID, "k-app-1", AppealCaseRequest{Reason: "Provide extra proof", ExpectedDecisionVersion: dec.Case.Version})
	if err != nil || app.Case.Status != StatusAppealed {
		t.Fatalf("AppealCase failed: %+v err=%v", app, err)
	}
	if _, err := svc.DecideCase(ctx, finance1, authmodel.RoleFinance, caseID, DecideCaseRequest{DecisionText: "Same reviewer", Action: ActionExplain, ExpectedVersion: app.Case.Version}); !errors.Is(err, ErrConflictOfInterest) {
		t.Fatalf("expected ErrConflictOfInterest when prior reviewer decides appeal, got %v", err)
	}
	finalDec, err := svc.DecideCase(ctx, finance2, authmodel.RoleFinance, caseID, DecideCaseRequest{DecisionText: "Refund approved", Action: ActionRefund, ExpectedVersion: app.Case.Version})
	if err != nil || finalDec.Case.Status != StatusDecided || finalDec.Case.DecisionAction != ActionRefund {
		t.Fatalf("second reviewer appeal decision failed: %+v err=%v", finalDec, err)
	}
}
