package privacy

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
)

type memOp struct {
	hash string
	raw  []byte
}

type memPrivacyRepo struct {
	mu          sync.Mutex
	users       map[string]UserAuthInfo
	profiles    map[string]string // profileID -> ownerID
	exports     map[string]*ExportJob
	artifacts   map[string][]byte
	deletions   map[string]*DeletionRequest
	ops         map[string]memOp
	purgedUsers map[string]bool
}

func newMemPrivacyRepo() *memPrivacyRepo {
	return &memPrivacyRepo{
		users:       map[string]UserAuthInfo{},
		profiles:    map[string]string{},
		exports:     map[string]*ExportJob{},
		artifacts:   map[string][]byte{},
		deletions:   map[string]*DeletionRequest{},
		ops:         map[string]memOp{},
		purgedUsers: map[string]bool{},
	}
}

func (m *memPrivacyRepo) GetUserAuthInfo(_ context.Context, accountID string) (*UserAuthInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[accountID]
	if !ok {
		return nil, ErrAuthRequired
	}
	return &u, nil
}

func (m *memPrivacyRepo) CreateExportJobTx(_ context.Context, job ExportJob, key, hash string) (*ExportItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u := m.users[job.AccountID]; u.Status != UserStatusActive {
		return nil, ErrAccessDenied
	}
	if key != "" {
		if op, ok := m.ops[job.AccountID+"|"+key]; ok {
			if op.hash != hash {
				return nil, ErrOperationKeyReused
			}
			var cached ExportItem
			_ = json.Unmarshal(op.raw, &cached)
			return &cached, nil
		}
	}
	open := 0
	for _, e := range m.exports {
		if m.profiles[e.ProfileID] == job.AccountID && (e.Status == ExportStatusQueued || e.Status == ExportStatusProcessing) {
			open++
		}
	}
	if open >= config.PrivacyMaxConcurrentExports {
		return nil, ErrConcurrentExportLimit
	}
	job.Status = ExportStatusQueued
	cp := job
	m.exports[job.ID] = &cp
	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	item := toExportItem(cp, opID)
	if key != "" {
		b, _ := json.Marshal(item)
		m.ops[job.AccountID+"|"+key] = memOp{hash: hash, raw: b}
	}
	return &item, nil
}

func (m *memPrivacyRepo) ListExports(_ context.Context, accountID string) ([]ExportJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ExportJob, 0)
	for _, e := range m.exports {
		if m.profiles[e.ProfileID] == accountID {
			out = append(out, *e)
		}
	}
	return out, nil
}

func (m *memPrivacyRepo) GetExportByID(_ context.Context, exportID string) (*ExportJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exports[exportID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *e
	cp.AccountID = m.profiles[e.ProfileID]
	return &cp, nil
}

func (m *memPrivacyRepo) GetExportArtifact(_ context.Context, exportID string) (*ExportJob, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exports[exportID]
	if !ok {
		return nil, nil, ErrNotFound
	}
	cp := *e
	cp.AccountID = m.profiles[e.ProfileID]
	return &cp, m.artifacts[exportID], nil
}

func (m *memPrivacyRepo) ClaimExportJob(_ context.Context, exportID string, staleBefore, nowUTC time.Time) (*ExportJob, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exports[exportID]
	if !ok {
		return nil, false, nil
	}
	if e.Status != ExportStatusQueued && !(e.Status == ExportStatusProcessing && e.UpdatedAt.Before(staleBefore)) {
		return nil, false, nil
	}
	e.Status = ExportStatusProcessing
	e.UpdatedAt = nowUTC
	cp := *e
	cp.AccountID = m.profiles[e.ProfileID]
	return &cp, true, nil
}

func (m *memPrivacyRepo) ListStaleOrQueuedExports(_ context.Context, staleBefore time.Time, limit int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0)
	for _, e := range m.exports {
		if e.Status == ExportStatusQueued || (e.Status == ExportStatusProcessing && e.UpdatedAt.Before(staleBefore)) {
			out = append(out, e.ID)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *memPrivacyRepo) ListStaleOrPendingDeletions(_ context.Context, staleBefore time.Time, limit int) ([]DeletionRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]DeletionRequest, 0)
	for _, d := range m.deletions {
		if d.AccountID != nil && (d.Status == DeletionStatusReceived || (d.Status == DeletionStatusProcessing && d.UpdatedAt.Before(staleBefore))) {
			out = append(out, *d)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *memPrivacyRepo) BuildExportBundle(_ context.Context, job ExportJob) (*ExportBundle, error) {
	return &ExportBundle{
		Manifest: ExportManifest{
			SchemaVersion:       ExportSchemaVersion,
			ExportID:            job.ID,
			OwnerProfileID:      job.ProfileID,
			Scope:               job.Scope,
			Format:              job.Format,
			Locale:              job.Locale,
			FromDate:            job.FromDate,
			ToDate:              job.ToDate,
			Timezone:            job.Timezone,
			CutoffAt:            job.CutoffAt,
			CheckinAnswerCount:  1,
			HealthRevisionCount: 1,
			Notes:               LocalizeExportDisclaimer(job.Locale),
		},
		Medications:     []ExportedMedication{},
		DoseEvents:      []ExportedDoseEvent{},
		HealthRecords:   []ExportedHealthRecord{},
		CheckinAnswers:  []ExportedCheckinAnswer{{SessionID: "s1", QuestionID: "feeling", Provenance: "USER", AuthoredByRole: RoleOwner}},
		HealthRevisions: []ExportedHealthRevision{{RevisionID: "r1", HealthRecordID: "hr1", Version: 2, AuthoredByRole: RoleCaregiver}},
	}, nil
}

func (m *memPrivacyRepo) SaveExportReadyTx(_ context.Context, exportID string, _ *ExportBundle, rawJSON []byte, shaHex string, expiresAt, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.exports[exportID]
	if !ok {
		return ErrNotFound
	}
	if m.users[m.profiles[e.ProfileID]].Status != UserStatusActive {
		e.Status = ExportStatusRevoked
		delete(m.artifacts, exportID)
		return nil
	}
	e.Status = ExportStatusReady
	e.ArtifactSHA256 = shaHex
	e.ExpiresAt = &expiresAt
	e.CompletedAt = &nowUTC
	e.UpdatedAt = nowUTC
	m.artifacts[exportID] = rawJSON
	return nil
}

func (m *memPrivacyRepo) MarkExportFailed(_ context.Context, exportID, errCode, errMsg string, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.exports[exportID]; ok {
		e.Status = ExportStatusFailed
		e.ErrorCode = errCode
		e.ErrorMessage = errMsg
		e.UpdatedAt = nowUTC
	}
	return nil
}

func (m *memPrivacyRepo) GetDeletionImpact(_ context.Context, accountID string) (*DeletionImpact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.users[accountID]
	profs := 0
	for _, owner := range m.profiles {
		if owner == accountID {
			profs++
		}
	}
	return &DeletionImpact{
		OwnedProfilesCount:  profs,
		RequiresPassword:    u.PasswordHash != "",
		ConfirmPhraseNeeded: u.PasswordHash == "",
		UnsyncedWarning:     true,
	}, nil
}

func (m *memPrivacyRepo) CreateDeletionRequestTx(_ context.Context, req DeletionRequest, key, hash string, nowUTC time.Time) (*DeletionReceiptResponse, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	accID := *req.AccountID
	if key != "" {
		if op, ok := m.ops[accID+"|"+key]; ok {
			if op.hash != hash {
				return nil, false, ErrOperationKeyReused
			}
			var cached DeletionReceiptResponse
			_ = json.Unmarshal(op.raw, &cached)
			return &cached, true, nil
		}
	}
	for _, d := range m.deletions {
		if d.AccountID != nil && *d.AccountID == accID && (d.Status == DeletionStatusReceived || d.Status == DeletionStatusProcessing) {
			return nil, false, ErrDeletionAlreadyExists
		}
	}
	req.Status = DeletionStatusReceived
	req.StoreAccountStatus = StoreStatusProcessed
	req.StoreHealthStatus = StoreStatusPending
	req.StoreFilesStatus = StoreStatusProcessed
	req.UpdatedAt = nowUTC
	cp := req
	m.deletions[req.ID] = &cp

	u := m.users[accID]
	u.Status = UserStatusDisabled
	m.users[accID] = u
	for _, e := range m.exports {
		if m.profiles[e.ProfileID] == accID {
			e.Status = ExportStatusRevoked
			delete(m.artifacts, e.ID)
		}
	}

	opID := key
	if opID == "" {
		opID = id.NewUUID()
	}
	receipt := &DeletionReceiptResponse{
		OperationID:  opID,
		RequestID:    req.ID,
		TrackingCode: req.TrackingCode,
		Status:       DeletionStatusReceived,
		Stores:       StoreStatusView{Account: StoreStatusProcessed, Health: StoreStatusPending, Files: StoreStatusProcessed},
		RequestedAt:  nowUTC,
	}
	if key != "" {
		b, _ := json.Marshal(receipt)
		m.ops[accID+"|"+key] = memOp{hash: hash, raw: b}
	}
	return receipt, false, nil
}

func (m *memPrivacyRepo) LookupDeletionByTrackingCode(_ context.Context, code string) (*DeletionRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.deletions {
		if d.TrackingCode == code {
			cp := *d
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memPrivacyRepo) ExecuteAccountPurge(_ context.Context, requestID, accountID string, nowUTC time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.deletions[requestID]
	if !ok {
		return ErrNotFound
	}
	d.Status = DeletionStatusCompleted
	d.StoreAccountStatus = StoreStatusProcessed
	d.StoreHealthStatus = StoreStatusProcessed
	d.StoreFilesStatus = StoreStatusProcessed
	d.CompletedAt = &nowUTC
	d.UpdatedAt = nowUTC
	u := m.users[accountID]
	u.Status = UserStatusDeleted
	u.PasswordHash = ""
	m.users[accountID] = u
	m.purgedUsers[accountID] = true
	return nil
}

type stubPrivacyAuthz struct {
	repo *memPrivacyRepo
}

func (a *stubPrivacyAuthz) AuthorizeProfile(ctx context.Context, actorID, profileID string) (*authz.ProfileAccess, error) {
	return a.AuthorizeProfileScope(ctx, actorID, profileID, authz.ScopeOwnerOnly)
}

func (a *stubPrivacyAuthz) AuthorizeProfileScope(_ context.Context, actorID, profileID string, _ authz.Scope) (*authz.ProfileAccess, error) {
	owner, ok := a.repo.profiles[profileID]
	if !ok {
		return nil, authz.ErrProfileNotFound
	}
	if owner != actorID {
		return nil, authz.ErrProfileForbidden
	}
	return &authz.ProfileAccess{ProfileID: profileID, OwnerAccountID: owner, Timezone: authz.DefaultProfileTimezone, IsOwner: true, Scopes: authz.AllScopes()}, nil
}

func setupPrivacyTest() (*serviceImpl, *memPrivacyRepo, *BoundedWorker, *[]string, string, string, string) {
	repo := newMemPrivacyRepo()
	ownerID := "11111111-1111-4111-8111-111111111111"
	googleID := "22222222-2222-4222-8222-222222222222"
	profileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	pwHash, _ := bcrypt.GenerateFromPassword([]byte("StrongPass123!"), bcrypt.MinCost)

	repo.users[ownerID] = UserAuthInfo{ID: ownerID, Status: UserStatusActive, PasswordHash: string(pwHash)}
	repo.users[googleID] = UserAuthInfo{ID: googleID, Status: UserStatusActive, PasswordHash: ""}
	repo.profiles[profileID] = ownerID

	worker := NewBoundedWorker(repo, 2)
	invalidated := []string{}
	svc := NewService(repo, &stubPrivacyAuthz{repo: repo}, nil, func(uid string) {
		invalidated = append(invalidated, uid)
	}).(*serviceImpl)
	return svc, repo, worker, &invalidated, ownerID, googleID, profileID
}

func TestPrivacy_ExportLifecycleLocaleAnswersRevisionsAndExpiry(t *testing.T) {
	svc, repo, worker, _, ownerID, otherID, profileID := setupPrivacyTest()
	ctx := context.Background()
	today := time.Now().UTC().Format("2006-01-02")

	// Caregiver / other account blocked from exporting owner profile (403)
	if _, err := svc.CreateExport(ctx, otherID, "k-bad-cg", CreateExportRequest{
		ProfileID: profileID, Scope: ExportScopeAll, Format: ExportFormatJSON, FromDate: today, ToDate: today,
	}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for non-owner export, got %v", err)
	}

	// CSV format rejected (not approved in Prototype)
	if _, err := svc.CreateExport(ctx, ownerID, "k-csv", CreateExportRequest{
		ProfileID: profileID, Scope: ExportScopeAll, Format: "CSV", FromDate: today, ToDate: today,
	}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for unsupported CSV format, got %v", err)
	}

	// Queue 2 exports (one VI, one EN) -> 3rd hits concurrent limit (409)
	exp1, err := svc.CreateExport(ctx, ownerID, "k-exp-1", CreateExportRequest{
		ProfileID: profileID, Scope: ExportScopeAll, Format: ExportFormatJSON, Locale: "vi", FromDate: today, ToDate: today,
	})
	if err != nil {
		t.Fatalf("exp1 failed: %v", err)
	}
	if _, err := svc.CreateExport(ctx, ownerID, "k-exp-2", CreateExportRequest{
		ProfileID: profileID, Scope: ExportScopeHealth, Format: ExportFormatJSON, Locale: "en", FromDate: today, ToDate: today,
	}); err != nil {
		t.Fatalf("exp2 failed: %v", err)
	}
	if _, err := svc.CreateExport(ctx, ownerID, "k-exp-3", CreateExportRequest{
		ProfileID: profileID, Scope: ExportScopeAll, Format: ExportFormatJSON, FromDate: today, ToDate: today,
	}); !errors.Is(err, ErrConcurrentExportLimit) {
		t.Fatalf("expected ErrConcurrentExportLimit, got %v", err)
	}

	// List & Detail metadata views + cross-account 403
	list, err := svc.ListExports(ctx, ownerID)
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("expected 2 export jobs, got %+v err=%v", list, err)
	}
	if _, err := svc.GetExportDetail(ctx, otherID, exp1.ExportID); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("expected ErrAccessDenied for stranger GetExportDetail, got %v", err)
	}

	// Downloading before READY -> 409 EXPORT_NOT_READY
	if _, _, err := svc.DownloadExport(ctx, ownerID, exp1.ExportID); !errors.Is(err, ErrExportNotReady) {
		t.Fatalf("expected ErrExportNotReady, got %v", err)
	}

	// Worker builds VI JSON artifact with answers & revisions -> READY & downloadable
	worker.ProcessExportJob(ctx, exp1.ExportID)
	item, raw, err := svc.DownloadExport(ctx, ownerID, exp1.ExportID)
	if err != nil || item.Status != ExportStatusReady || len(raw) == 0 {
		t.Fatalf("expected downloadable READY export, got err=%v status=%s", err, item.Status)
	}
	var bundle ExportBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatalf("invalid export bundle JSON: %v", err)
	}
	if bundle.Manifest.Locale != "vi" || bundle.Manifest.Notes != ExportDisclaimerVI {
		t.Fatalf("expected VI manifest disclaimer, got locale=%s notes=%q", bundle.Manifest.Locale, bundle.Manifest.Notes)
	}
	if len(bundle.CheckinAnswers) != 1 || len(bundle.HealthRevisions) != 1 {
		t.Fatalf("expected checkin answers and health revisions in export bundle, got %+v", bundle)
	}

	// Expired export -> 410 Gone
	svc.nowFn = func() time.Time { return time.Now().UTC().Add(config.PrivacyExportTTL + time.Hour) }
	if _, _, err := svc.DownloadExport(ctx, ownerID, exp1.ExportID); !errors.Is(err, ErrExportExpired) {
		t.Fatalf("expected ErrExportExpired after TTL, got %v", err)
	}

	// Export-vs-Delete race guard: if account disabled mid-flight, worker revokes instead of READY
	u := repo.users[ownerID]
	u.Status = UserStatusDisabled
	repo.users[ownerID] = u
	expRace := &ExportJob{ID: id.NewUUID(), AccountID: ownerID, ProfileID: profileID, Scope: ExportScopeAll, Format: ExportFormatJSON, Locale: "en", FromDate: today, ToDate: today, Timezone: "Asia/Ho_Chi_Minh", CutoffAt: time.Now().UTC(), Status: ExportStatusQueued}
	repo.exports[expRace.ID] = expRace
	worker.ProcessExportJob(ctx, expRace.ID)
	if repo.exports[expRace.ID].Status != ExportStatusRevoked {
		t.Fatalf("expected export revoked when account disabled mid-flight, got %s", repo.exports[expRace.ID].Status)
	}
}

func TestPrivacy_DeletionImpactReauthInvalidationTrackingAndPurge(t *testing.T) {
	svc, repo, _, invalidated, ownerID, googleID, _ := setupPrivacyTest()
	ctx := context.Background()

	// Preview deletion impact distinguishes password vs Google-only accounts
	impOwner, err := svc.GetDeletionImpact(ctx, ownerID)
	if err != nil || impOwner.OwnedProfilesCount != 1 || !impOwner.RequiresPassword {
		t.Fatalf("unexpected owner deletion impact: %+v err=%v", impOwner, err)
	}
	impGoogle, err := svc.GetDeletionImpact(ctx, googleID)
	if err != nil || !impGoogle.ConfirmPhraseNeeded {
		t.Fatalf("unexpected google deletion impact: %+v err=%v", impGoogle, err)
	}

	// Password user wrong password -> 401 REAUTH_FAILED
	if _, err := svc.CreateDeletionRequest(ctx, ownerID, "k-del-bad", CreateDeletionRequest{Password: "WrongPassword"}); !errors.Is(err, ErrReauthFailed) {
		t.Fatalf("expected ErrReauthFailed, got %v", err)
	}

	// Google-only user wrong confirm phrase -> 422
	if _, err := svc.CreateDeletionRequest(ctx, googleID, "k-del-gbad", CreateDeletionRequest{ConfirmPhrase: "NO"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed for bad confirm_phrase, got %v", err)
	}

	// Password user valid deletion -> locks account, evicts cache 0ms, returns 1-time tracking token
	receipt, err := svc.CreateDeletionRequest(ctx, ownerID, "k-del-ok", CreateDeletionRequest{Password: "StrongPass123!"})
	if err != nil {
		t.Fatalf("CreateDeletionRequest failed: %v", err)
	}
	if receipt.TrackingCode == "" || receipt.TrackingToken == "" || receipt.Status != DeletionStatusReceived {
		t.Fatalf("unexpected deletion receipt: %+v", receipt)
	}
	if len(*invalidated) != 1 || (*invalidated)[0] != ownerID {
		t.Fatalf("expected immediate UserStatusCache invalidation for %s, got %+v", ownerID, *invalidated)
	}

	// Wrong tracking token returns 404 (prevents tracking_code enumeration)
	if _, err := svc.LookupDeletionStatus(ctx, DeletionStatusLookupRequest{TrackingCode: receipt.TrackingCode, TrackingToken: "bad-token"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for bad tracking token, got %v", err)
	}

	// Valid tracking token shows RECEIVED before purge, COMPLETED after purge (zero PII)
	st1, err := svc.LookupDeletionStatus(ctx, DeletionStatusLookupRequest{TrackingCode: receipt.TrackingCode, TrackingToken: receipt.TrackingToken})
	if err != nil || st1.Status != DeletionStatusReceived || st1.Stores.Health != StoreStatusPending {
		t.Fatalf("unexpected pre-purge status: %+v err=%v", st1, err)
	}
	if err := repo.ExecuteAccountPurge(ctx, receipt.RequestID, ownerID, time.Now().UTC()); err != nil {
		t.Fatalf("ExecuteAccountPurge failed: %v", err)
	}
	st2, err := svc.LookupDeletionStatus(ctx, DeletionStatusLookupRequest{TrackingCode: receipt.TrackingCode, TrackingToken: receipt.TrackingToken})
	if err != nil || st2.Status != DeletionStatusCompleted || st2.Stores.Health != StoreStatusProcessed {
		t.Fatalf("unexpected post-purge status: %+v err=%v", st2, err)
	}
}

func TestPrivacy_RecoverStaleJobs(t *testing.T) {
	_, repo, worker, _, ownerID, googleID, profileID := setupPrivacyTest()
	staleAt := time.Now().UTC().Add(-config.PrivacyStaleJobTimeout - time.Minute)
	today := time.Now().UTC().Format("2006-01-02")

	expID := id.NewUUID()
	repo.exports[expID] = &ExportJob{
		ID: expID, AccountID: ownerID, ProfileID: profileID,
		Scope: ExportScopeAll, Format: ExportFormatJSON, Locale: "vi",
		FromDate: today, ToDate: today, Timezone: "Asia/Ho_Chi_Minh",
		CutoffAt: time.Now().UTC(), Status: ExportStatusProcessing, UpdatedAt: staleAt,
	}

	delID := id.NewUUID()
	repo.deletions[delID] = &DeletionRequest{
		ID: delID, AccountID: &googleID, TrackingCode: "DEL-REC12345",
		Status: DeletionStatusProcessing, UpdatedAt: staleAt,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	worker.RecoverStaleJobs(ctx)
	if err := worker.Shutdown(ctx); err != nil {
		t.Fatalf("worker shutdown failed: %v", err)
	}

	if got := repo.exports[expID].Status; got != ExportStatusReady {
		t.Fatalf("expected stale export recovered to READY, got %s", got)
	}
	if got := repo.deletions[delID].Status; got != DeletionStatusCompleted {
		t.Fatalf("expected stale deletion recovered to COMPLETED, got %s", got)
	}
	if !repo.purgedUsers[googleID] {
		t.Fatalf("expected user %s to be purged during recovery", googleID)
	}
}
