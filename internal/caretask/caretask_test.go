package caretask

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"healthmata/pkg/authz"
	"healthmata/pkg/id"
)

type memOp struct {
	hash string
	raw  []byte
}

type memCareTaskRepo struct {
	mu       sync.Mutex
	profiles map[string]string // profileID -> ownerID
	grants   map[string]bool   // profileID|accountID -> active
	tasks    map[string]*CareTask
	handoffs map[string]*Handoff
	events   map[string][]TaskEvent
	prefs    map[string]ReminderPreferences
	ops      map[string]memOp
}

func newMemCareTaskRepo() *memCareTaskRepo {
	return &memCareTaskRepo{
		profiles: map[string]string{},
		grants:   map[string]bool{},
		tasks:    map[string]*CareTask{},
		handoffs: map[string]*Handoff{},
		events:   map[string][]TaskEvent{},
		prefs:    map[string]ReminderPreferences{},
		ops:      map[string]memOp{},
	}
}

func (m *memCareTaskRepo) checkOp(actor, key, hash string) ([]byte, bool, error) {
	if key == "" {
		return nil, false, nil
	}
	op, ok := m.ops[actor+"|"+key]
	if !ok {
		return nil, false, nil
	}
	if op.hash != hash {
		return nil, true, ErrOperationKeyReused
	}
	return op.raw, true, nil
}

func (m *memCareTaskRepo) saveOp(actor, key, hash string, resp *TaskActionResponse) {
	if key == "" {
		return
	}
	b, _ := json.Marshal(resp)
	m.ops[actor+"|"+key] = memOp{hash: hash, raw: b}
}

func (m *memCareTaskRepo) addEvent(taskID, evType string, actor, target *string, ver int, now time.Time) {
	m.events[taskID] = append([]TaskEvent{{
		ID: id.NewUUID(), TaskID: taskID, EventType: evType, ActorAccountID: actor, TargetAccountID: target,
		TaskVersion: ver, CreatedAt: now,
	}}, m.events[taskID]...)
}

func (m *memCareTaskRepo) HasActiveGrant(_ context.Context, profileID, accountID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.grants[profileID+"|"+accountID], nil
}

func (m *memCareTaskRepo) ListTasks(_ context.Context, actorID, profileID, statusFilter string, _ int, now time.Time) ([]TaskItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]TaskItem, 0)
	for _, t := range m.tasks {
		if profileID != "" && t.ProfileID != profileID {
			continue
		}
		if statusFilter != "" && t.Status != statusFilter {
			continue
		}
		visible := t.ProfileOwnerID == actorID ||
			(t.CurrentAssigneeAccountID != nil && *t.CurrentAssigneeAccountID == actorID) ||
			(t.InvitedAssigneeAccountID != nil && *t.InvitedAssigneeAccountID == actorID)
		if !visible {
			for _, h := range m.handoffs {
				if h.TaskID == t.ID && h.Status == HandoffPending && h.ToAccountID != nil && *h.ToAccountID == actorID {
					visible = true
					break
				}
			}
		}
		if visible {
			out = append(out, toTaskItem(*t, now))
		}
	}
	return out, nil
}

func (m *memCareTaskRepo) GetBoard(_ context.Context, profileID string, now time.Time) (*BoardResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := &BoardResponse{ProfileID: profileID, Items: make([]TaskItem, 0)}
	for _, t := range m.tasks {
		if t.ProfileID != profileID {
			continue
		}
		item := toTaskItem(*t, now)
		switch item.Status {
		case StatusPendingAcceptance:
			out.Counts.PendingAcceptance++
		case StatusAssigned:
			out.Counts.Assigned++
		case StatusNeedsReassignment:
			out.Counts.NeedsReassignment++
		case StatusCompleted:
			out.Counts.Completed++
		case StatusCanceled:
			out.Counts.Canceled++
		}
		if item.IsOverdue {
			out.Counts.Overdue++
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

func (m *memCareTaskRepo) GetTaskDetail(_ context.Context, taskID string, _ time.Time) (*CareTask, *Handoff, []TaskEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, nil, nil, ErrNotFound
	}
	cp := *t
	var pending *Handoff
	for _, h := range m.handoffs {
		if h.TaskID == taskID && h.Status == HandoffPending {
			hcp := *h
			pending = &hcp
			break
		}
	}
	evs := make([]TaskEvent, len(m.events[taskID]))
	copy(evs, m.events[taskID])
	return &cp, pending, evs, nil
}

func (m *memCareTaskRepo) CreateTaskTx(_ context.Context, task CareTask, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if raw, hit, err := m.checkOp(task.ProfileOwnerID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if !m.grants[task.ProfileID+"|"+*task.InvitedAssigneeAccountID] {
		return nil, ErrAssigneeNotEligible
	}
	task.Status = StatusPendingAcceptance
	task.Version = 1
	task.CreatedAt = now
	task.UpdatedAt = now
	cp := task
	m.tasks[task.ID] = &cp
	ownerID := task.ProfileOwnerID
	m.addEvent(task.ID, EventTaskCreated, &ownerID, task.InvitedAssigneeAccountID, 1, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(cp, now)}
	m.saveOp(ownerID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) invalidatePending(taskID string, ver int, actor string, now time.Time) {
	for _, h := range m.handoffs {
		if h.TaskID == taskID && h.Status == HandoffPending {
			h.Status = HandoffInvalidated
			h.ResolvedAt = &now
			m.addEvent(taskID, EventHandoffInvalidated, &actor, nil, ver, now)
		}
	}
}

func (m *memCareTaskRepo) UpdateTaskTx(_ context.Context, ownerID, taskID string, expVer int, title, note *string, dueAt *time.Time, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	if t.ProfileOwnerID != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(ownerID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.Status == StatusCompleted || t.Status == StatusCanceled {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	material := false
	if title != nil && *title != t.Title {
		t.Title = *title
		material = true
	}
	if dueAt != nil && !dueAt.Equal(t.DueAt) {
		t.DueAt = dueAt.UTC()
		material = true
	}
	if note != nil {
		t.Note = *note
	}
	if material && t.Status == StatusAssigned && t.CurrentAssigneeAccountID != nil {
		t.InvitedAssigneeAccountID = t.CurrentAssigneeAccountID
		t.CurrentAssigneeAccountID = nil
		t.Status = StatusPendingAcceptance
	}
	t.Version++
	t.UpdatedAt = now
	if material {
		m.invalidatePending(t.ID, t.Version, ownerID, now)
	}
	m.addEvent(t.ID, EventTaskUpdated, &ownerID, nil, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now)}
	m.saveOp(ownerID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) AcceptTaskTx(_ context.Context, actorID, taskID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.InvitedAssigneeAccountID == nil || *t.InvitedAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusPendingAcceptance {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	if !m.grants[t.ProfileID+"|"+actorID] {
		return nil, ErrAccessDenied
	}
	t.Status = StatusAssigned
	t.CurrentAssigneeAccountID = &actorID
	t.InvitedAssigneeAccountID = nil
	t.Version++
	t.UpdatedAt = now
	m.addEvent(t.ID, EventTaskAccepted, &actorID, &actorID, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now)}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) DeclineTaskTx(_ context.Context, actorID, taskID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.InvitedAssigneeAccountID == nil || *t.InvitedAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusPendingAcceptance {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	t.Status = StatusNeedsReassignment
	t.InvitedAssigneeAccountID = nil
	t.CurrentAssigneeAccountID = nil
	t.Version++
	t.UpdatedAt = now
	m.addEvent(t.ID, EventTaskDeclined, &actorID, nil, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now)}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) ReassignTaskTx(_ context.Context, ownerID, taskID, invitedID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	if t.ProfileOwnerID != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(ownerID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.Status != StatusNeedsReassignment && t.Status != StatusPendingAcceptance {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	if !m.grants[t.ProfileID+"|"+invitedID] {
		return nil, ErrAssigneeNotEligible
	}
	t.Status = StatusPendingAcceptance
	t.InvitedAssigneeAccountID = &invitedID
	t.CurrentAssigneeAccountID = nil
	t.Version++
	t.UpdatedAt = now
	m.addEvent(t.ID, EventTaskReassigned, &ownerID, &invitedID, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now)}
	m.saveOp(ownerID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) CompleteTaskTx(_ context.Context, actorID, taskID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.CurrentAssigneeAccountID == nil || *t.CurrentAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusAssigned {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	if !m.grants[t.ProfileID+"|"+actorID] {
		return nil, ErrAccessDenied
	}
	t.Status = StatusCompleted
	t.ResolvedAt = &now
	t.Version++
	t.UpdatedAt = now
	m.invalidatePending(t.ID, t.Version, actorID, now)
	m.addEvent(t.ID, EventTaskCompleted, &actorID, nil, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now)}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) CancelTaskTx(_ context.Context, ownerID, taskID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	if t.ProfileOwnerID != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(ownerID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.Status == StatusCompleted || t.Status == StatusCanceled {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	t.Status = StatusCanceled
	t.ResolvedAt = &now
	t.Version++
	t.UpdatedAt = now
	m.invalidatePending(t.ID, t.Version, ownerID, now)
	m.addEvent(t.ID, EventTaskCanceled, &ownerID, nil, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now)}
	m.saveOp(ownerID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) CreateHandoffTx(_ context.Context, actorID, taskID, toID, note string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if t.CurrentAssigneeAccountID == nil || *t.CurrentAssigneeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if t.Status != StatusAssigned {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	if toID == actorID || !m.grants[t.ProfileID+"|"+toID] {
		return nil, ErrAssigneeNotEligible
	}
	for _, h := range m.handoffs {
		if h.TaskID == taskID && h.Status == HandoffPending {
			return nil, ErrHandoffAlreadyPending
		}
	}
	h := &Handoff{ID: id.NewUUID(), TaskID: taskID, TaskVersionAtRequest: t.Version, FromAccountID: &actorID, ToAccountID: &toID, Note: note, Status: HandoffPending, CreatedAt: now}
	m.handoffs[h.ID] = h
	m.addEvent(taskID, EventHandoffRequested, &actorID, &toID, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	hcp := *h
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now), Handoff: &hcp}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) AcceptHandoffTx(_ context.Context, actorID, taskID, handoffID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	h, ok := m.handoffs[handoffID]
	if !ok || h.TaskID != taskID {
		return nil, ErrNotFound
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if h.ToAccountID == nil || *h.ToAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if h.Status != HandoffPending || t.Status != StatusAssigned {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	if !m.grants[t.ProfileID+"|"+actorID] {
		return nil, ErrAccessDenied
	}
	h.Status = HandoffAccepted
	h.ResolvedAt = &now
	t.CurrentAssigneeAccountID = &actorID
	t.Version++
	t.UpdatedAt = now
	m.addEvent(taskID, EventHandoffAccepted, &actorID, &actorID, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	hcp := *h
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now), Handoff: &hcp}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) resolveHandoff(actorID, taskID, handoffID, status, evType string, expectSender bool, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[taskID]
	if !ok {
		return nil, ErrNotFound
	}
	h, ok := m.handoffs[handoffID]
	if !ok || h.TaskID != taskID {
		return nil, ErrNotFound
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedResp(raw); ok {
			return cached, nil
		}
	}
	if expectSender && (h.FromAccountID == nil || *h.FromAccountID != actorID) {
		return nil, ErrAccessDenied
	}
	if !expectSender && (h.ToAccountID == nil || *h.ToAccountID != actorID) {
		return nil, ErrAccessDenied
	}
	if h.Status != HandoffPending {
		return nil, ErrResourceStateConflict
	}
	if t.Version != expVer {
		return nil, ErrVersionConflict
	}
	h.Status = status
	h.ResolvedAt = &now
	m.addEvent(taskID, evType, &actorID, nil, t.Version, now)
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	hcp := *h
	resp := &TaskActionResponse{OperationID: opID, Task: toTaskItem(*t, now), Handoff: &hcp}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memCareTaskRepo) DeclineHandoffTx(_ context.Context, actorID, taskID, handoffID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	return m.resolveHandoff(actorID, taskID, handoffID, HandoffDeclined, EventHandoffDeclined, false, expVer, key, hash, now)
}

func (m *memCareTaskRepo) CancelHandoffTx(_ context.Context, actorID, taskID, handoffID string, expVer int, key, hash string, now time.Time) (*TaskActionResponse, error) {
	return m.resolveHandoff(actorID, taskID, handoffID, HandoffCanceled, EventHandoffCanceled, true, expVer, key, hash, now)
}

func (m *memCareTaskRepo) GetReminderPreferences(_ context.Context, accountID string) (*ReminderPreferences, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.prefs[accountID]; ok {
		return &p, nil
	}
	return &ReminderPreferences{AccountID: accountID, InviteEnabled: true, DueEnabled: true, HandoffEnabled: true}, nil
}

func (m *memCareTaskRepo) UpsertReminderPreferences(_ context.Context, prefs ReminderPreferences) (*ReminderPreferences, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.prefs[prefs.AccountID]
	prefs.Version = prev.Version + 1
	m.prefs[prefs.AccountID] = prefs
	return &prefs, nil
}

type stubCareAuthz struct {
	repo *memCareTaskRepo
}

func (a *stubCareAuthz) AuthorizeProfile(ctx context.Context, actorID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
}

func (a *stubCareAuthz) AuthorizeProfileScope(_ context.Context, actorID, profileID string, required authz.Scope) (*authz.ProfileAccess, error) {
	owner, ok := a.repo.profiles[profileID]
	if !ok {
		return nil, authz.ErrProfileNotFound
	}
	if owner == actorID {
		return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: owner, Timezone: authz.DefaultProfileTimezone, IsOwner: true, Scopes: authz.AllScopes()}, nil
	}
	if required == authz.ScopeAnyRead && a.repo.grants[profileID+"|"+actorID] {
		return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: owner, Timezone: authz.DefaultProfileTimezone, IsOwner: false, Scopes: authz.GrantScopes{Schedule: true}}, nil
	}
	return nil, authz.ErrProfileForbidden
}

func setupCareTaskTest() (Service, *memCareTaskRepo, string, string, string, string, string) {
	repo := newMemCareTaskRepo()
	ownerID := "11111111-1111-4111-8111-111111111111"
	cg1 := "22222222-2222-4222-8222-222222222222"
	cg2 := "33333333-3333-4333-8333-333333333333"
	stranger := "44444444-4444-4444-8444-444444444444"
	profileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

	repo.profiles[profileID] = ownerID
	repo.grants[profileID+"|"+cg1] = true
	repo.grants[profileID+"|"+cg2] = true

	svc := NewService(repo, &stubCareAuthz{repo: repo})
	return svc, repo, ownerID, cg1, cg2, stranger, profileID
}

func TestCareTask_FullLifecycleHandoffAndMaterialEdit(t *testing.T) {
	svc, _, ownerID, cg1, cg2, stranger, profileID := setupCareTaskTest()
	ctx := context.Background()
	due := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)

	// Cannot invite non-connected stranger
	if _, err := svc.CreateTask(ctx, ownerID, profileID, "k-stranger", CreateTaskRequest{
		Title: "Call mom", DueAt: due, InvitedAssigneeAccountID: stranger,
	}); !errors.Is(err, ErrAssigneeNotEligible) {
		t.Fatalf("expected ErrAssigneeNotEligible for stranger, got %v", err)
	}

	// Owner creates task inviting cg1 -> PENDING_ACCEPTANCE (current assignee is NULL)
	created, err := svc.CreateTask(ctx, ownerID, profileID, "k-create", CreateTaskRequest{
		Title: "Gọi hỏi thăm mẹ", Note: "Buổi sáng", DueAt: due, InvitedAssigneeAccountID: cg1,
	})
	if err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	tID := created.Task.TaskID
	if created.Task.Status != StatusPendingAcceptance || created.Task.CurrentAssigneeAccountID != nil {
		t.Fatalf("unexpected created task: %+v", created.Task)
	}

	// cg2 cannot accept cg1's invite
	if _, err := svc.AcceptTask(ctx, cg2, tID, "k-bad-acc", VersionedActionRequest{ExpectedVersion: 1}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for wrong invitee, got %v", err)
	}

	// cg1 accepts -> ASSIGNED (v2)
	acc, err := svc.AcceptTask(ctx, cg1, tID, "k-acc-1", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil || acc.Task.Status != StatusAssigned || *acc.Task.CurrentAssigneeAccountID != cg1 {
		t.Fatalf("unexpected accept result: %+v err=%v", acc, err)
	}

	// cg1 requests handoff to cg2 -> cg1 REMAINS current assignee while PENDING!
	ho, err := svc.CreateHandoff(ctx, cg1, tID, "k-ho-1", CreateHandoffRequest{
		ExpectedVersion: 2, ToAccountID: cg2, Note: "Bận họp",
	})
	if err != nil || ho.Handoff == nil || ho.Handoff.Status != HandoffPending || *ho.Task.CurrentAssigneeAccountID != cg1 {
		t.Fatalf("unexpected handoff create: %+v err=%v", ho, err)
	}

	// Duplicate pending handoff blocked (409 HANDOFF_ALREADY_PENDING)
	if _, err := svc.CreateHandoff(ctx, cg1, tID, "k-ho-dup", CreateHandoffRequest{
		ExpectedVersion: 2, ToAccountID: cg2, Note: "dup",
	}); !errors.Is(err, ErrHandoffAlreadyPending) {
		t.Fatalf("expected ErrHandoffAlreadyPending, got %v", err)
	}

	// Material edit (title change) invalidates pending handoff and forces re-confirmation!
	newTitle := "Đưa mẹ tái khám"
	upd, err := svc.UpdateTask(ctx, ownerID, tID, "k-upd-1", UpdateTaskRequest{
		ExpectedVersion: 2, Title: &newTitle,
	})
	if err != nil || upd.Task.Status != StatusPendingAcceptance || upd.Task.CurrentAssigneeAccountID != nil {
		t.Fatalf("expected material edit to reset to PENDING_ACCEPTANCE, got %+v err=%v", upd, err)
	}
	if _, err := svc.AcceptHandoff(ctx, cg2, tID, ho.Handoff.ID, "k-ho-stale", VersionedActionRequest{ExpectedVersion: 3}); !errors.Is(err, ErrResourceStateConflict) {
		t.Fatalf("expected ErrResourceStateConflict on invalidated handoff, got %v", err)
	}

	// Verify i18n dynamic event summary localization (vi vs en)
	viDet, err := svc.GetTaskDetail(ctx, ownerID, tID, "vi")
	if err != nil || len(viDet.Events) == 0 || viDet.Events[0].Summary == "" {
		t.Fatalf("expected localized VI event summary, got %+v err=%v", viDet, err)
	}
	enDet, err := svc.GetTaskDetail(ctx, ownerID, tID, "en")
	if err != nil || enDet.Events[0].Summary == viDet.Events[0].Summary {
		t.Fatalf("expected EN summary to differ from VI summary, vi=%q en=%q", viDet.Events[0].Summary, enDet.Events[0].Summary)
	}

	// cg1 re-accepts (v4), hands off, cg2 declines -> cg1 remains assignee
	_, _ = svc.AcceptTask(ctx, cg1, tID, "k-reacc", VersionedActionRequest{ExpectedVersion: 3})
	hoDec, _ := svc.CreateHandoff(ctx, cg1, tID, "k-ho-dec", CreateHandoffRequest{ExpectedVersion: 4, ToAccountID: cg2})
	decRes, err := svc.DeclineHandoff(ctx, cg2, tID, hoDec.Handoff.ID, "k-ho-dec-2", VersionedActionRequest{ExpectedVersion: 4})
	if err != nil || decRes.Handoff.Status != HandoffDeclined || *decRes.Task.CurrentAssigneeAccountID != cg1 {
		t.Fatalf("expected cg1 to remain assignee after handoff decline, got %+v err=%v", decRes, err)
	}

	// cg1 hands off again, cancels -> cg1 remains assignee
	hoCan, _ := svc.CreateHandoff(ctx, cg1, tID, "k-ho-can", CreateHandoffRequest{ExpectedVersion: 4, ToAccountID: cg2})
	canRes, err := svc.CancelHandoff(ctx, cg1, tID, hoCan.Handoff.ID, "k-ho-can-2", VersionedActionRequest{ExpectedVersion: 4})
	if err != nil || canRes.Handoff.Status != HandoffCanceled || *canRes.Task.CurrentAssigneeAccountID != cg1 {
		t.Fatalf("expected cg1 to remain assignee after handoff cancel, got %+v err=%v", canRes, err)
	}

	// cg1 hands off to cg2, cg2 accepts -> atomic transfer to cg2 (v5)
	ho2, err := svc.CreateHandoff(ctx, cg1, tID, "k-ho-2", CreateHandoffRequest{ExpectedVersion: 4, ToAccountID: cg2})
	if err != nil {
		t.Fatalf("handoff 2 failed: %v", err)
	}
	accHO, err := svc.AcceptHandoff(ctx, cg2, tID, ho2.Handoff.ID, "k-ho-acc-2", VersionedActionRequest{ExpectedVersion: 4})
	if err != nil || *accHO.Task.CurrentAssigneeAccountID != cg2 || accHO.Task.Version != 5 {
		t.Fatalf("expected atomic transfer to cg2 v5, got %+v err=%v", accHO, err)
	}

	// Old assignee cg1 can no longer complete
	if _, err := svc.CompleteTask(ctx, cg1, tID, "k-comp-old", VersionedActionRequest{ExpectedVersion: 5}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied when old assignee tries to complete, got %v", err)
	}

	// New assignee cg2 completes -> COMPLETED (v6) with resolved_at; idempotent replay returns same op
	comp, err := svc.CompleteTask(ctx, cg2, tID, "k-comp-2", VersionedActionRequest{ExpectedVersion: 5})
	if err != nil || comp.Task.Status != StatusCompleted || comp.Task.ResolvedAt == nil || comp.Task.Version != 6 {
		t.Fatalf("unexpected complete result: %+v err=%v", comp, err)
	}
	replay, err := svc.CompleteTask(ctx, cg2, tID, "k-comp-2", VersionedActionRequest{ExpectedVersion: 5})
	if err != nil || replay.OperationID != comp.OperationID {
		t.Fatalf("expected idempotent replay, got %+v err=%v", replay, err)
	}
}

func TestCareTask_DeclineReassignCancelBoardCaregiverAndPrefs(t *testing.T) {
	svc, _, ownerID, cg1, cg2, stranger, profileID := setupCareTaskTest()
	ctx := context.Background()
	pastDue := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)

	created, _ := svc.CreateTask(ctx, ownerID, profileID, "k-p1", CreateTaskRequest{
		Title: "Overdue check", DueAt: pastDue, InvitedAssigneeAccountID: cg1,
	})
	if !created.Task.IsOverdue || created.Task.Status != StatusPendingAcceptance {
		t.Fatalf("expected overdue label without changing status, got %+v", created.Task)
	}

	dec, err := svc.DeclineTask(ctx, cg1, created.Task.TaskID, "k-dec", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil || dec.Task.Status != StatusNeedsReassignment {
		t.Fatalf("expected NEEDS_REASSIGNMENT after decline, got %+v err=%v", dec, err)
	}

	re, err := svc.ReassignTask(ctx, ownerID, created.Task.TaskID, "k-re", ReassignTaskRequest{
		ExpectedVersion: 2, InvitedAssigneeAccountID: cg2,
	})
	if err != nil || re.Task.Status != StatusPendingAcceptance || *re.Task.InvitedAssigneeAccountID != cg2 {
		t.Fatalf("unexpected reassign result: %+v err=%v", re, err)
	}

	// Both owner and active caregiver can view s44 board; stranger gets 403
	boardOwner, err := svc.GetBoard(ctx, ownerID, profileID)
	if err != nil || boardOwner.Counts.PendingAcceptance != 1 || boardOwner.Counts.Overdue != 1 {
		t.Fatalf("unexpected owner board counts: %+v err=%v", boardOwner, err)
	}
	if _, err := svc.GetBoard(ctx, cg1, profileID); err != nil {
		t.Fatalf("expected active caregiver allowed to view s44 board, got %v", err)
	}
	if _, err := svc.GetBoard(ctx, stranger, profileID); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected stranger blocked from s44 board, got %v", err)
	}

	// Owner cancels task -> CANCELED with resolved_at
	canceled, err := svc.CancelTask(ctx, ownerID, created.Task.TaskID, "k-cancel", VersionedActionRequest{ExpectedVersion: 3})
	if err != nil || canceled.Task.Status != StatusCanceled || canceled.Task.ResolvedAt == nil {
		t.Fatalf("unexpected cancel result: %+v err=%v", canceled, err)
	}

	badTime := "25:99"
	if _, err := svc.UpdateReminderPreferences(ctx, cg1, UpdateReminderPreferencesRequest{QuietHoursStart: &badTime}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for bad HH:MM, got %v", err)
	}
	qStart := "22:00"
	qEnd := "06:30"
	prefs, err := svc.UpdateReminderPreferences(ctx, cg1, UpdateReminderPreferencesRequest{
		InviteEnabled: true, DueEnabled: true, HandoffEnabled: false, QuietHoursStart: &qStart, QuietHoursEnd: &qEnd,
	})
	if err != nil || prefs.HandoffEnabled || *prefs.QuietHoursStart != "22:00" {
		t.Fatalf("unexpected saved reminder prefs: %+v err=%v", prefs, err)
	}
}
