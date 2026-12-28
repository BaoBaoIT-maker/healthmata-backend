package family

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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

type memFamilyRepo struct {
	mu          sync.Mutex
	accounts    map[string]AccountIdentity
	profiles    map[string]struct{ owner, name string }
	invitations map[string]*Invitation
	grants      map[string]*AccessGrant
	revisions   map[string][]GrantRevision
	ops         map[string]memOp
	// optional test hook to simulate invite code unique constraint collisions
	collisionsRemaining int
}

func newMemFamilyRepo() *memFamilyRepo {
	return &memFamilyRepo{
		accounts:    map[string]AccountIdentity{},
		profiles:    map[string]struct{ owner, name string }{},
		invitations: map[string]*Invitation{},
		grants:      map[string]*AccessGrant{},
		revisions:   map[string][]GrantRevision{},
		ops:         map[string]memOp{},
	}
}

func (m *memFamilyRepo) GetAccountIdentity(_ context.Context, accountID string) (*AccountIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.accounts[accountID]
	if !ok {
		return nil, ErrAuthRequired
	}
	cp := a
	return &cp, nil
}

func (m *memFamilyRepo) GetOverview(_ context.Context, actorID, actorEmail string, nowUTC time.Time) (*OverviewResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := &OverviewResponse{
		SharedByMe:          []GrantItem{},
		SharedWithMe:        []GrantItem{},
		SentInvitations:     []InvitationItem{},
		ReceivedInvitations: []InvitationItem{},
	}
	for _, g := range m.grants {
		if g.Status != GrantStatusActive {
			continue
		}
		if g.OwnerAccountID == actorID {
			out.SharedByMe = append(out.SharedByMe, toGrantItem(*g, DirectionOutgoing))
		} else if g.GranteeAccountID == actorID {
			out.SharedWithMe = append(out.SharedWithMe, toGrantItem(*g, DirectionIncoming))
		}
	}
	em := strings.ToLower(strings.TrimSpace(actorEmail))
	for _, inv := range m.invitations {
		if (inv.Status != InvitationStatusPending && inv.Status != InvitationStatusAccepted) || !nowUTC.Before(inv.ExpiresAt) {
			continue
		}
		if inv.InviterAccountID == actorID {
			out.SentInvitations = append(out.SentInvitations, toInvitationItem(*inv, DirectionOutgoing))
		} else if em != "" && inv.RecipientEmail == em {
			out.ReceivedInvitations = append(out.ReceivedInvitations, toInvitationItem(*inv, DirectionIncoming))
		}
	}
	return out, nil
}

func (m *memFamilyRepo) checkOp(actorID, key, hash string) ([]byte, bool, error) {
	if key == "" {
		return nil, false, nil
	}
	op, ok := m.ops[actorID+"|"+key]
	if !ok {
		return nil, false, nil
	}
	if op.hash != hash {
		return nil, true, ErrOperationKeyReused
	}
	return op.raw, true, nil
}

func (m *memFamilyRepo) saveOp(actorID, key, hash string, v any) {
	if key == "" {
		return
	}
	b, _ := json.Marshal(v)
	m.ops[actorID+"|"+key] = memOp{hash: hash, raw: b}
}

func (m *memFamilyRepo) CreateInvitationTx(_ context.Context, inv Invitation, key, hash string) (*InvitationActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if raw, hit, err := m.checkOp(inv.InviterAccountID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}
	if m.collisionsRemaining > 0 {
		m.collisionsRemaining--
		return nil, errInviteCodeCollision
	}
	for _, old := range m.invitations {
		if old.ProfileID == inv.ProfileID && old.RecipientEmail == inv.RecipientEmail &&
			(old.Status == InvitationStatusPending || old.Status == InvitationStatusAccepted) {
			old.Status = InvitationStatusCanceled
			old.Version++
		}
	}
	inv.Status = InvitationStatusPending
	inv.Version = 1
	inv.ProfileName = m.profiles[inv.ProfileID].name
	cp := inv
	m.invitations[inv.ID] = &cp
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{OperationID: opID, Invitation: toInvitationItem(cp, DirectionOutgoing)}
	m.saveOp(inv.InviterAccountID, key, hash, resp)
	return resp, nil
}

func (m *memFamilyRepo) GetInvitationByCode(_ context.Context, code string) (*Invitation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inv := range m.invitations {
		if inv.InviteCode == code {
			cp := *inv
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memFamilyRepo) AcceptInvitationTx(_ context.Context, actorID, actorEmail, invID string, expVer int, key, hash string, now time.Time) (*InvitationActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invitations[invID]
	if !ok {
		return nil, ErrNotFound
	}
	em := strings.ToLower(strings.TrimSpace(actorEmail))
	if inv.RecipientEmail != em {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}
	if inv.Status != InvitationStatusPending {
		return nil, ErrResourceStateConflict
	}
	if !now.Before(inv.ExpiresAt) {
		inv.Status = InvitationStatusExpired
		return nil, ErrInvitationExpired
	}
	if inv.Version != expVer {
		return nil, ErrVersionConflict
	}
	inv.Status = InvitationStatusAccepted
	inv.Version++
	inv.AcceptedAt = &now
	inv.UpdatedAt = now
	claimed := actorID
	inv.ClaimedByAccountID = &claimed
	inv.ClaimedByName = m.accounts[actorID].FullName
	inv.ClaimedByEmail = em
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{OperationID: opID, Invitation: toInvitationItem(*inv, DirectionIncoming)}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memFamilyRepo) DeclineInvitationTx(_ context.Context, actorID, actorEmail, invID string, expVer int, key, hash string, now time.Time) (*InvitationActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invitations[invID]
	if !ok {
		return nil, ErrNotFound
	}
	if inv.RecipientEmail != strings.ToLower(strings.TrimSpace(actorEmail)) {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}
	if inv.Status != InvitationStatusPending && inv.Status != InvitationStatusAccepted {
		return nil, ErrResourceStateConflict
	}
	if inv.Version != expVer {
		return nil, ErrVersionConflict
	}
	inv.Status = InvitationStatusDeclined
	inv.Version++
	inv.ResolvedAt = &now
	inv.UpdatedAt = now
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{OperationID: opID, Invitation: toInvitationItem(*inv, DirectionIncoming)}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memFamilyRepo) ActivateInvitationTx(_ context.Context, ownerID, invID string, expVer int, key, hash string, now time.Time) (*InvitationActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invitations[invID]
	if !ok {
		return nil, ErrNotFound
	}
	if m.profiles[inv.ProfileID].owner != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(ownerID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}
	if inv.Status != InvitationStatusAccepted || inv.ClaimedByAccountID == nil {
		return nil, ErrResourceStateConflict
	}
	if !now.Before(inv.ExpiresAt) {
		inv.Status = InvitationStatusExpired
		return nil, ErrInvitationExpired
	}
	if inv.Version != expVer {
		return nil, ErrVersionConflict
	}
	grantee := *inv.ClaimedByAccountID
	var g *AccessGrant
	for _, existing := range m.grants {
		if existing.ProfileID == inv.ProfileID && existing.GranteeAccountID == grantee && existing.Status == GrantStatusActive {
			prev := existing.Scopes
			existing.Scopes = inv.Scopes
			existing.Version++
			existing.UpdatedAt = now
			m.revisions[existing.ID] = append(m.revisions[existing.ID], GrantRevision{
				ID: id.NewUUID(), GrantID: existing.ID, Version: existing.Version, Action: GrantActionUpdated,
				ActorAccountID: ownerID, PreviousScopes: &prev, NewScopes: existing.Scopes, CreatedAt: now,
			})
			g = existing
			break
		}
	}
	if g == nil {
		g = &AccessGrant{
			ID: id.NewUUID(), ProfileID: inv.ProfileID, ProfileName: inv.ProfileName,
			OwnerAccountID: ownerID, GranteeAccountID: grantee, GranteeName: inv.ClaimedByName, GranteeEmail: inv.ClaimedByEmail,
			Scopes: inv.Scopes, Status: GrantStatusActive, Version: 1, ActivatedAt: now, UpdatedAt: now,
		}
		m.grants[g.ID] = g
		m.revisions[g.ID] = append(m.revisions[g.ID], GrantRevision{
			ID: id.NewUUID(), GrantID: g.ID, Version: 1, Action: GrantActionActivated,
			ActorAccountID: ownerID, NewScopes: g.Scopes, CreatedAt: now,
		})
	}
	inv.Status = InvitationStatusActivated
	inv.Version++
	inv.ResolvedAt = &now
	inv.UpdatedAt = now
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	gi := toGrantItem(*g, DirectionOutgoing)
	resp := &InvitationActionResponse{OperationID: opID, Invitation: toInvitationItem(*inv, DirectionOutgoing), Grant: &gi}
	m.saveOp(ownerID, key, hash, resp)
	return resp, nil
}

func (m *memFamilyRepo) CancelInvitationTx(_ context.Context, ownerID, invID string, expVer int, key, hash string, now time.Time) (*InvitationActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inv, ok := m.invitations[invID]
	if !ok {
		return nil, ErrNotFound
	}
	if m.profiles[inv.ProfileID].owner != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(ownerID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedInviteResp(raw); ok {
			return cached, nil
		}
	}
	if inv.Status != InvitationStatusPending && inv.Status != InvitationStatusAccepted {
		return nil, ErrResourceStateConflict
	}
	if inv.Version != expVer {
		return nil, ErrVersionConflict
	}
	inv.Status = InvitationStatusCanceled
	inv.Version++
	inv.ResolvedAt = &now
	inv.UpdatedAt = now
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &InvitationActionResponse{OperationID: opID, Invitation: toInvitationItem(*inv, DirectionOutgoing)}
	m.saveOp(ownerID, key, hash, resp)
	return resp, nil
}

func (m *memFamilyRepo) GetGrantDetail(_ context.Context, grantID string) (*AccessGrant, []GrantRevision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.grants[grantID]
	if !ok {
		return nil, nil, ErrNotFound
	}
	cp := *g
	return &cp, m.revisions[grantID], nil
}

func (m *memFamilyRepo) ReduceGrantTx(_ context.Context, ownerID, grantID string, expVer int, next authz.GrantScopes, key, hash string, now time.Time) (*GrantActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.grants[grantID]
	if !ok {
		return nil, ErrNotFound
	}
	if g.OwnerAccountID != ownerID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(ownerID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedGrantResp(raw); ok {
			return cached, nil
		}
	}
	if g.Status != GrantStatusActive {
		return nil, ErrResourceStateConflict
	}
	if g.Version != expVer {
		return nil, ErrVersionConflict
	}
	if !next.IsSubsetOf(g.Scopes) {
		return nil, ErrValidationFailed
	}
	if err := next.Validate(); err != nil {
		return nil, ErrValidationFailed
	}
	prev := g.Scopes
	g.Scopes = next
	g.Version++
	g.UpdatedAt = now
	m.revisions[g.ID] = append(m.revisions[g.ID], GrantRevision{
		ID: id.NewUUID(), GrantID: g.ID, Version: g.Version, Action: GrantActionReduced,
		ActorAccountID: ownerID, PreviousScopes: &prev, NewScopes: next, CreatedAt: now,
	})
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &GrantActionResponse{OperationID: opID, Grant: toGrantItem(*g, DirectionOutgoing)}
	m.saveOp(ownerID, key, hash, resp)
	return resp, nil
}

func (m *memFamilyRepo) endGrant(actorID, grantID, status, action string, requireOwner bool, expVer int, key, hash string, now time.Time) (*GrantActionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	g, ok := m.grants[grantID]
	if !ok {
		return nil, ErrNotFound
	}
	if requireOwner && g.OwnerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if !requireOwner && g.GranteeAccountID != actorID {
		return nil, ErrAccessDenied
	}
	if raw, hit, err := m.checkOp(actorID, key, hash); err != nil {
		return nil, err
	} else if hit {
		if cached, ok := decodeCachedGrantResp(raw); ok {
			return cached, nil
		}
	}
	if g.Status != GrantStatusActive {
		return nil, ErrResourceStateConflict
	}
	if g.Version != expVer {
		return nil, ErrVersionConflict
	}
	prev := g.Scopes
	g.Scopes = authz.GrantScopes{}
	g.Status = status
	g.Version++
	g.RevokedAt = &now
	g.UpdatedAt = now
	m.revisions[g.ID] = append(m.revisions[g.ID], GrantRevision{
		ID: id.NewUUID(), GrantID: g.ID, Version: g.Version, Action: action,
		ActorAccountID: actorID, PreviousScopes: &prev, NewScopes: g.Scopes, CreatedAt: now,
	})
	dir := DirectionOutgoing
	if !requireOwner {
		dir = DirectionIncoming
	}
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	resp := &GrantActionResponse{OperationID: opID, Grant: toGrantItem(*g, dir)}
	m.saveOp(actorID, key, hash, resp)
	return resp, nil
}

func (m *memFamilyRepo) RevokeGrantTx(_ context.Context, ownerID, grantID string, expVer int, key, hash string, now time.Time) (*GrantActionResponse, error) {
	return m.endGrant(ownerID, grantID, GrantStatusRevoked, GrantActionRevoked, true, expVer, key, hash, now)
}

func (m *memFamilyRepo) LeaveGrantTx(_ context.Context, granteeID, grantID string, expVer int, key, hash string, now time.Time) (*GrantActionResponse, error) {
	return m.endGrant(granteeID, grantID, GrantStatusLeft, GrantActionLeft, false, expVer, key, hash, now)
}

type stubFamilyAuthz struct {
	repo *memFamilyRepo
}

func (a *stubFamilyAuthz) AuthorizeProfile(ctx context.Context, actorID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
}

func (a *stubFamilyAuthz) AuthorizeProfileScope(_ context.Context, actorID, profileID string, _ authz.Scope) (*authz.ProfileAccess, error) {
	p, ok := a.repo.profiles[profileID]
	if !ok {
		return nil, authz.ErrProfileNotFound
	}
	if p.owner != actorID {
		return nil, authz.ErrProfileForbidden
	}
	return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: p.owner, IsOwner: true, Scopes: authz.AllScopes()}, nil
}

func setupFamilyTest() (Service, *memFamilyRepo, string, string, string, string) {
	repo := newMemFamilyRepo()
	maiID := "11111111-1111-4111-8111-111111111111"
	minhID := "22222222-2222-4222-8222-222222222222"
	lanID := "33333333-3333-4333-8333-333333333333"
	maiProfileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

	repo.accounts[maiID] = AccountIdentity{ID: maiID, Email: "mai@example.com", FullName: "Ngọc Mai"}
	repo.accounts[minhID] = AccountIdentity{ID: minhID, Email: "minh@example.com", FullName: "Minh"}
	repo.accounts[lanID] = AccountIdentity{ID: lanID, Email: "lan@example.com", FullName: "Lan"}
	repo.profiles[maiProfileID] = struct{ owner, name string }{owner: maiID, name: "Ngọc Mai"}

	svc := NewService(repo, &stubFamilyAuthz{repo: repo})
	return svc, repo, maiID, minhID, lanID, maiProfileID
}

func TestMaskEmail(t *testing.T) {
	if got := MaskEmail("minh@example.com"); got != "m***@example.com" {
		t.Fatalf("unexpected mask: %q", got)
	}
	if got := MaskEmail("a@example.com"); got != "a***@example.com" {
		t.Fatalf("unexpected single-char mask: %q", got)
	}
}

func TestFamilyDTOValidationAndCodeCollisionRetry(t *testing.T) {
	svc, repo, maiID, _, _, maiProfileID := setupFamilyTest()
	ctx := context.Background()

	badEmails := []string{
		"Minh <minh@example.com>",
		"minh@localhost",
		"minh@",
		strings.Repeat("a", 250) + "@example.com",
	}
	for _, em := range badEmails {
		if _, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-bad-em", CreateInvitationRequest{
			RecipientName: "Minh", RecipientEmail: em, Scopes: authz.GrantScopes{Medicine: true},
		}); !errors.Is(err, ErrValidationFailed) {
			t.Errorf("expected ErrValidationFailed for email %q, got %v", em, err)
		}
	}

	if _, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-ctrl-name", CreateInvitationRequest{
		RecipientName: "Minh\nEvil", RecipientEmail: "minh@example.com", Scopes: authz.GrantScopes{Medicine: true},
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for control chars in name, got %v", err)
	}

	if _, err := svc.AcceptInvitation(ctx, maiID, id.NewUUID(), "k-bad-ver", VersionedActionRequest{ExpectedVersion: 0}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for expected_version=0, got %v", err)
	}

	// Simulate 2 invite code collisions before succeeding on attempt 3
	repo.collisionsRemaining = 2
	created, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-retry-ok", CreateInvitationRequest{
		RecipientName: "Minh", RecipientEmail: "minh@example.com", Scopes: authz.GrantScopes{Medicine: true},
	})
	if err != nil {
		t.Fatalf("expected collision retry to succeed, got %v", err)
	}
	if created.Invitation.Status != InvitationStatusPending {
		t.Fatalf("unexpected status: %s", created.Invitation.Status)
	}
}

func TestFamilyFlow05_TwoStepHandshakeAndThirdPartyIsolation(t *testing.T) {
	svc, _, maiID, minhID, lanID, maiProfileID := setupFamilyTest()
	ctx := context.Background()

	// Self-invite rejected
	if _, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-self", CreateInvitationRequest{
		RecipientName: "Self", RecipientEmail: "mai@example.com", Scopes: authz.GrantScopes{Medicine: true},
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for self-invite, got %v", err)
	}

	// Empty scopes & invalid dependency rejected
	if _, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-empty", CreateInvitationRequest{
		RecipientName: "Minh", RecipientEmail: "minh@example.com", Scopes: authz.GrantScopes{},
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for empty scopes, got %v", err)
	}
	if _, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-dep", CreateInvitationRequest{
		RecipientName: "Minh", RecipientEmail: "minh@example.com", Scopes: authz.GrantScopes{Schedule: true, Write: true},
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for write without med/health, got %v", err)
	}

	// Step 1: Mai creates invitation -> PENDING
	created, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-create-1", CreateInvitationRequest{
		RecipientName: "Minh", RecipientEmail: "MINH@example.com",
		Scopes: authz.GrantScopes{Schedule: true, Medicine: true, Health: true, Write: true, Edit: false},
	})
	if err != nil {
		t.Fatalf("CreateInvitation failed: %v", err)
	}
	if created.Invitation.Status != InvitationStatusPending || !strings.HasPrefix(created.Invitation.InviteCode, "HM-") {
		t.Fatalf("unexpected created invitation: %+v", created.Invitation)
	}
	if created.Invitation.RecipientEmailMask != "m***@example.com" {
		t.Fatalf("expected masked email, got %q", created.Invitation.RecipientEmailMask)
	}

	// Third party Lan cannot preview or accept
	if _, err := svc.GetInvitationByCode(ctx, lanID, created.Invitation.InviteCode); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for Lan preview, got %v", err)
	}
	if _, err := svc.AcceptInvitation(ctx, lanID, created.Invitation.InvitationID, "k-lan", VersionedActionRequest{ExpectedVersion: 1}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for Lan accept, got %v", err)
	}

	// Step 2: Minh previews by code (read-only) and accepts -> ACCEPTED (grant STILL NOT active)
	if _, err := svc.GetInvitationByCode(ctx, minhID, created.Invitation.InviteCode); err != nil {
		t.Fatalf("Minh preview failed: %v", err)
	}
	accepted, err := svc.AcceptInvitation(ctx, minhID, created.Invitation.InvitationID, "k-acc-1", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil {
		t.Fatalf("Minh accept failed: %v", err)
	}
	if accepted.Invitation.Status != InvitationStatusAccepted || accepted.Invitation.ClaimedByName != "Minh" || accepted.Invitation.ClaimedByEmailMask != "m***@example.com" {
		t.Fatalf("expected ACCEPTED with s09 claimant identity, got %+v", accepted.Invitation)
	}
	overview, _ := svc.GetOverview(ctx, minhID)
	if len(overview.SharedWithMe) != 0 {
		t.Fatalf("ACCEPTED invitation must not expose any active grant yet")
	}

	// Owner overview exposes s09 claimant identity before activation
	maiOverviewPending, _ := svc.GetOverview(ctx, maiID)
	if len(maiOverviewPending.SentInvitations) != 1 || maiOverviewPending.SentInvitations[0].ClaimedByName != "Minh" {
		t.Fatalf("expected owner s06/s09 to see claimed_by_name, got %+v", maiOverviewPending.SentInvitations)
	}

	// Step 3: Mai confirms and activates -> ACTIVE grant
	activated, err := svc.ActivateInvitation(ctx, maiID, created.Invitation.InvitationID, "k-act-1", VersionedActionRequest{ExpectedVersion: 2})
	if err != nil {
		t.Fatalf("Mai activate failed: %v", err)
	}
	if activated.Grant == nil || activated.Grant.Status != GrantStatusActive || activated.Grant.Version != 1 {
		t.Fatalf("unexpected activated grant: %+v", activated.Grant)
	}

	// Idempotent replay of Accept AFTER Activate MUST still return the original ACCEPTED (v2) receipt!
	acceptReplay, err := svc.AcceptInvitation(ctx, minhID, created.Invitation.InvitationID, "k-acc-1", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil || acceptReplay.Invitation.Status != InvitationStatusAccepted || acceptReplay.Invitation.Version != 2 {
		t.Fatalf("expected idempotent replay to return ACCEPTED v2 receipt, got %+v err=%v", acceptReplay, err)
	}

	// Cancel after activate -> 409 conflict
	if _, err := svc.CancelInvitation(ctx, maiID, created.Invitation.InvitationID, "k-cancel-late", VersionedActionRequest{ExpectedVersion: 3}); !errors.Is(err, ErrResourceStateConflict) {
		t.Fatalf("expected ErrResourceStateConflict canceling activated invite, got %v", err)
	}

	// Unidirectional check: Mai must NOT see Minh's profile in SharedWithMe
	maiOverview, _ := svc.GetOverview(ctx, maiID)
	if len(maiOverview.SharedByMe) != 1 || len(maiOverview.SharedWithMe) != 0 {
		t.Fatalf("expected unidirectional grant Mai -> Minh only, got %+v", maiOverview)
	}
}

func TestFamilyFlow07_ReduceRevokeLeaveDeclineUpgradeAndExpiry(t *testing.T) {
	svc, repo, maiID, minhID, lanID, maiProfileID := setupFamilyTest()
	minhProfileID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	repo.profiles[minhProfileID] = struct{ owner, name string }{owner: minhID, name: "Minh"}
	ctx := context.Background()

	// Create invite for non-existent email (no enumeration)
	newEmail := "future-user@example.com"
	invRes, err := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-future", CreateInvitationRequest{
		RecipientName: "Future", RecipientEmail: newEmail, Scopes: authz.GrantScopes{Health: true},
	})
	if err != nil {
		t.Fatalf("expected inviting non-existent email to succeed silently, got %v", err)
	}
	// Simulate expiry -> filtered from s06 overview, code lookup & accept fail with 410 ErrInvitationExpired
	impl := svc.(*serviceImpl)
	impl.nowFn = func() time.Time { return time.Now().UTC().Add(100 * time.Hour) }
	expOverview, _ := svc.GetOverview(ctx, maiID)
	if len(expOverview.SentInvitations) != 0 {
		t.Fatalf("expected expired invitations filtered from s06 overview, got %+v", expOverview.SentInvitations)
	}
	if _, err := svc.GetInvitationByCode(ctx, maiID, invRes.Invitation.InviteCode); !errors.Is(err, ErrInvitationExpired) {
		t.Fatalf("expected ErrInvitationExpired on previewing expired code, got %v", err)
	}
	if _, err := svc.AcceptInvitation(ctx, minhID, invRes.Invitation.InvitationID, "k-exp", VersionedActionRequest{ExpectedVersion: 1}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for wrong email, got %v", err)
	}
	futureID := "44444444-4444-4444-8444-444444444444"
	repo.accounts[futureID] = AccountIdentity{ID: futureID, Email: newEmail, FullName: "Future"}
	if _, err := svc.AcceptInvitation(ctx, futureID, invRes.Invitation.InvitationID, "k-exp2", VersionedActionRequest{ExpectedVersion: 1}); !errors.Is(err, ErrInvitationExpired) {
		t.Fatalf("expected ErrInvitationExpired, got %v", err)
	}

	// Reset clock; test Decline + idempotency
	impl.nowFn = func() time.Time { return time.Now().UTC() }
	toDecline, _ := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-dec-c", CreateInvitationRequest{
		RecipientName: "Minh", RecipientEmail: "minh@example.com", Scopes: authz.GrantScopes{Schedule: true},
	})
	dec1, err := svc.DeclineInvitation(ctx, minhID, toDecline.Invitation.InvitationID, "k-dec-1", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil || dec1.Invitation.Status != InvitationStatusDeclined {
		t.Fatalf("unexpected decline result: %+v err=%v", dec1, err)
	}
	decReplay, err := svc.DeclineInvitation(ctx, minhID, toDecline.Invitation.InvitationID, "k-dec-1", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil || decReplay.OperationID != dec1.OperationID {
		t.Fatalf("expected idempotent decline replay, got %+v err=%v", decReplay, err)
	}

	// Test bidirectional independence: Mai -> Minh and Minh -> Mai
	c1, _ := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-c1", CreateInvitationRequest{
		RecipientName: "Minh", RecipientEmail: "minh@example.com",
		Scopes: authz.GrantScopes{Schedule: true, Medicine: true, Health: true, Write: true, Edit: false},
	})
	a1, _ := svc.AcceptInvitation(ctx, minhID, c1.Invitation.InvitationID, "k-a1", VersionedActionRequest{ExpectedVersion: 1})
	act1, _ := svc.ActivateInvitation(ctx, maiID, a1.Invitation.InvitationID, "k-act1", VersionedActionRequest{ExpectedVersion: 2})
	gMaiToMinh := act1.Grant.GrantID

	cRev, _ := svc.CreateInvitation(ctx, minhID, minhProfileID, "k-crev", CreateInvitationRequest{
		RecipientName: "Mai", RecipientEmail: "mai@example.com",
		Scopes: authz.GrantScopes{Schedule: true},
	})
	aRev, _ := svc.AcceptInvitation(ctx, maiID, cRev.Invitation.InvitationID, "k-arev", VersionedActionRequest{ExpectedVersion: 1})
	actRev, _ := svc.ActivateInvitation(ctx, minhID, aRev.Invitation.InvitationID, "k-actrev", VersionedActionRequest{ExpectedVersion: 2})
	gMinhToMai := actRev.Grant.GrantID

	// Re-invite upgrade on existing ACTIVE grant (old grant stays ACTIVE while new invite is PENDING)
	upInv, _ := svc.CreateInvitation(ctx, maiID, maiProfileID, "k-up-c", CreateInvitationRequest{
		RecipientName: "Minh", RecipientEmail: "minh@example.com",
		Scopes: authz.GrantScopes{Schedule: true, Medicine: true, Health: true, Write: true, Edit: true},
	})
	detBefore, _ := svc.GetGrantDetail(ctx, maiID, gMaiToMinh)
	if detBefore.Grant.Status != GrantStatusActive || detBefore.Grant.Scopes.Edit {
		t.Fatalf("existing grant must remain unchanged while upgrade invite is PENDING: %+v", detBefore)
	}
	_, _ = svc.AcceptInvitation(ctx, minhID, upInv.Invitation.InvitationID, "k-up-a", VersionedActionRequest{ExpectedVersion: 1})
	upAct, err := svc.ActivateInvitation(ctx, maiID, upInv.Invitation.InvitationID, "k-up-act", VersionedActionRequest{ExpectedVersion: 2})
	if err != nil || upAct.Grant.GrantID != gMaiToMinh || upAct.Grant.Version != 2 || !upAct.Grant.Scopes.Edit {
		t.Fatalf("expected in-place grant upgrade to v2 with Edit=true, got %+v err=%v", upAct, err)
	}

	// Third party Lan blocked from GetGrantDetail
	if _, err := svc.GetGrantDetail(ctx, lanID, gMaiToMinh); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for 3rd party GetGrantDetail, got %v", err)
	}

	// Attempt to increase via ReduceGrant (after reducing) -> 422
	red, err := svc.ReduceGrant(ctx, maiID, gMaiToMinh, "k-red", ReduceGrantRequest{
		ExpectedVersion: 2,
		Scopes:          authz.GrantScopes{Schedule: true, Medicine: true},
	})
	if err != nil || red.Grant.Version != 3 || red.Grant.Scopes.Health || red.Grant.Scopes.Write {
		t.Fatalf("unexpected reduce result: %+v err=%v", red, err)
	}
	redReplay, err := svc.ReduceGrant(ctx, maiID, gMaiToMinh, "k-red", ReduceGrantRequest{
		ExpectedVersion: 2,
		Scopes:          authz.GrantScopes{Schedule: true, Medicine: true},
	})
	if err != nil || redReplay.OperationID != red.OperationID || redReplay.Grant.Version != 3 {
		t.Fatalf("expected idempotent reduce replay, got %+v err=%v", redReplay, err)
	}
	if _, err := svc.ReduceGrant(ctx, maiID, gMaiToMinh, "k-bad-inc", ReduceGrantRequest{
		ExpectedVersion: 3,
		Scopes:          authz.GrantScopes{Schedule: true, Medicine: true, Health: true},
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed when trying to elevate scope via reduce, got %v", err)
	}

	// Stale version conflict
	if _, err := svc.RevokeGrant(ctx, maiID, gMaiToMinh, "k-rev-stale", VersionedActionRequest{ExpectedVersion: 1}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict on stale revoke, got %v", err)
	}

	// Revoke Mai -> Minh leaves Minh -> Mai ACTIVE
	revoked, err := svc.RevokeGrant(ctx, maiID, gMaiToMinh, "k-rev-ok", VersionedActionRequest{ExpectedVersion: 3})
	if err != nil || revoked.Grant.Status != GrantStatusRevoked || revoked.Grant.Version != 4 {
		t.Fatalf("unexpected revoke result: %+v err=%v", revoked, err)
	}
	otherDir, err := svc.GetGrantDetail(ctx, minhID, gMinhToMai)
	if err != nil || otherDir.Grant.Status != GrantStatusActive {
		t.Fatalf("revoking A->B must not affect B->A grant, got %+v err=%v", otherDir, err)
	}

	// Mai leaves Minh -> Mai; idempotent replay returns same op even after replay
	left, err := svc.LeaveGrant(ctx, maiID, gMinhToMai, "k-leave", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil || left.Grant.Status != GrantStatusLeft || left.Grant.Version != 2 {
		t.Fatalf("unexpected leave result: %+v err=%v", left, err)
	}
	leftReplay, err := svc.LeaveGrant(ctx, maiID, gMinhToMai, "k-leave", VersionedActionRequest{ExpectedVersion: 1})
	if err != nil || leftReplay.OperationID != left.OperationID {
		t.Fatalf("expected idempotent leave replay, got %+v err=%v", leftReplay, err)
	}
	// Key reuse with different payload -> 409
	if _, err := svc.LeaveGrant(ctx, maiID, gMinhToMai, "k-leave", VersionedActionRequest{ExpectedVersion: 99}); !errors.Is(err, ErrOperationKeyReused) {
		t.Fatalf("expected ErrOperationKeyReused, got %v", err)
	}
}
