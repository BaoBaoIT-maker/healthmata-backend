package consultation

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"healthmata/internal/config"
	"healthmata/pkg/id"
)

// Stub Flow 16 methods on memConsultationRepo so existing Flow 14/15 unit tests satisfy Repository cleanly.
func (m *memConsultationRepo) GetBookingAccess(_ context.Context, bookingID string) (*Booking, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bookings[bookingID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *b
	if d, ok := m.doctors[cp.DoctorID]; ok {
		cp.DoctorAccountID = d.AccountID
		cp.DoctorStatus = d.Status
	}
	return &cp, nil
}

func (m *memConsultationRepo) GetDoctorByAccountID(_ context.Context, accountID string) (*Doctor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.doctors {
		if d.AccountID != nil && *d.AccountID == accountID {
			cp := d
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *memConsultationRepo) ListDoctorBookings(_ context.Context, doctorID string, _ int, nowUTC time.Time) ([]BookingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []BookingView{}
	for _, b := range m.bookings {
		if b.DoctorID == doctorID && (b.Status == StatusConfirmed || b.Status == StatusCompleted) {
			out = append(out, toBookingView(*b, TxStatusVerified, nowUTC))
		}
	}
	return out, nil
}

type memFlow16Repo struct {
	*memConsultationRepo
	packets  map[string]*ConsultationPacket
	sessions map[string]*ConsultationSession
	docs     []ConsultationDocument
}

func newMemFlow16Repo(docID, doctorAccID string) *memFlow16Repo {
	base := newMemConsultationRepo()
	d := base.doctors[docID]
	d.AccountID = &doctorAccID
	base.doctors[docID] = d
	return &memFlow16Repo{
		memConsultationRepo: base,
		packets:             map[string]*ConsultationPacket{},
		sessions:            map[string]*ConsultationSession{},
		docs:                []ConsultationDocument{},
	}
}

func (m *memConsultationRepo) SharePacketTx(context.Context, string, string, []string, time.Time) (*ConsultationPacket, error) {
	return nil, ErrNotFound
}
func (m *memConsultationRepo) GetActivePacket(context.Context, string, time.Time) (*ConsultationPacket, error) {
	return nil, nil
}
func (m *memConsultationRepo) RevokePacketTx(context.Context, string, string, time.Time) (*ConsultationPacket, error) {
	return nil, ErrNotFound
}
func (m *memConsultationRepo) UpsertSessionOnJoinTx(context.Context, string, string, string, string, time.Time) (*ConsultationSession, error) {
	return nil, ErrNotFound
}
func (m *memConsultationRepo) GetSessionSummary(context.Context, string, time.Time) (*SessionSummary, error) {
	return &SessionSummary{}, nil
}
func (m *memConsultationRepo) EndSessionTx(context.Context, string, string, time.Time) (*ConsultationSession, error) {
	return nil, ErrNotFound
}
func (m *memConsultationRepo) ConfirmServiceTx(context.Context, string, string, time.Time) (*ConsultationSession, error) {
	return nil, ErrNotFound
}
func (m *memConsultationRepo) UpsertDocumentDraftTx(context.Context, string, string, string, string, time.Time) (*ConsultationDocument, error) {
	return nil, ErrNotFound
}
func (m *memConsultationRepo) PublishDocumentTx(context.Context, string, string, string, string, string, time.Time) (*ConsultationDocument, error) {
	return nil, ErrNotFound
}
func (m *memConsultationRepo) ListBookingDocuments(context.Context, string, bool) ([]ConsultationDocument, error) {
	return []ConsultationDocument{}, nil
}

func (r *memFlow16Repo) SharePacketTx(_ context.Context, bookingID, actorID string, scopes []string, nowUTC time.Time) (*ConsultationPacket, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.bookings[bookingID]
	if !ok {
		return nil, ErrNotFound
	}
	if !isPatientOwner(*b, actorID) {
		return nil, ErrAccessDenied
	}
	if b.Status != StatusConfirmed {
		return nil, ErrResourceState
	}
	ver := 1
	if prev, ok := r.packets[bookingID]; ok {
		prev.Status = PacketRevoked
		ver = prev.Version + 1
	}
	p := &ConsultationPacket{
		ID: id.NewUUID(), BookingID: bookingID, SharedByAccountID: &actorID,
		Version: ver, Scopes: scopes, SnapshotData: map[string]any{"captured_at": nowUTC.Format(time.RFC3339)},
		Status: PacketActive, ExpiresAt: b.SlotEndAt.Add(config.ConsultationPacketExpiryAfterSlot),
		CreatedAt: nowUTC, UpdatedAt: nowUTC,
	}
	r.packets[bookingID] = p
	cp := *p
	return &cp, nil
}

func (r *memFlow16Repo) GetActivePacket(_ context.Context, bookingID string, nowUTC time.Time) (*ConsultationPacket, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.packets[bookingID]
	if !ok || p.Status != PacketActive || !nowUTC.Before(p.ExpiresAt) {
		return nil, nil
	}
	cp := *p
	return &cp, nil
}

func (r *memFlow16Repo) RevokePacketTx(_ context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationPacket, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.bookings[bookingID]
	if !isPatientOwner(*b, actorID) {
		return nil, ErrAccessDenied
	}
	p, ok := r.packets[bookingID]
	if !ok || p.Status != PacketActive {
		return nil, ErrNotFound
	}
	p.Status = PacketRevoked
	p.RevokedAt = &nowUTC
	cp := *p
	return &cp, nil
}

func (r *memFlow16Repo) UpsertSessionOnJoinTx(_ context.Context, bookingID, channel, roomName, role string, nowUTC time.Time) (*ConsultationSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[bookingID]
	if !ok {
		s = &ConsultationSession{
			ID: id.NewUUID(), BookingID: bookingID, Channel: channel, RoomName: roomName,
			Status: SessionConnected, Version: 1, CreatedAt: nowUTC, UpdatedAt: nowUTC,
		}
		r.sessions[bookingID] = s
	} else {
		if s.Status == SessionEnded {
			return nil, ErrSessionEnded
		}
		s.Status = SessionConnected
		s.Version++
	}
	if role == RolePatient && s.PatientJoinedAt == nil {
		s.PatientJoinedAt = &nowUTC
	}
	if role == RoleDoctor && s.DoctorJoinedAt == nil {
		s.DoctorJoinedAt = &nowUTC
	}
	cp := *s
	return &cp, nil
}

func (r *memFlow16Repo) GetSessionSummary(_ context.Context, bookingID string, nowUTC time.Time) (*SessionSummary, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sum := &SessionSummary{}
	if s, ok := r.sessions[bookingID]; ok {
		cp := *s
		sum.Session = &cp
	}
	for _, d := range r.docs {
		if d.BookingID == bookingID && d.Status == DocPublished && d.Version != nil && *d.Version > sum.PublishedDocumentVersion {
			sum.PublishedDocumentVersion = *d.Version
		}
	}
	if p, ok := r.packets[bookingID]; ok && p.Status == PacketActive && nowUTC.Before(p.ExpiresAt) {
		sum.HasActivePacket = true
	}
	return sum, nil
}

func (r *memFlow16Repo) EndSessionTx(_ context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[bookingID]
	if !ok {
		return nil, ErrNotFound
	}
	s.Status = SessionEnded
	s.EndedAt = &nowUTC
	s.EndedByAccountID = &actorID
	s.Version++
	cp := *s
	return &cp, nil
}

func (r *memFlow16Repo) ConfirmServiceTx(_ context.Context, bookingID, actorID string, nowUTC time.Time) (*ConsultationSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[bookingID]
	if !ok {
		return nil, ErrResourceState
	}
	s.ServiceConfirmedAt = &nowUTC
	s.ServiceConfirmedByAccountID = &actorID
	s.Version++
	cp := *s
	return &cp, nil
}

func (r *memFlow16Repo) UpsertDocumentDraftTx(_ context.Context, bookingID, authorID, title, body string, nowUTC time.Time) (*ConsultationDocument, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.docs {
		if r.docs[i].BookingID == bookingID && r.docs[i].Status == DocDraft {
			r.docs[i].Title = title
			r.docs[i].Body = body
			r.docs[i].UpdatedAt = nowUTC
			cp := r.docs[i]
			return &cp, nil
		}
	}
	d := ConsultationDocument{
		ID: id.NewUUID(), BookingID: bookingID, AuthorAccountID: &authorID,
		Status: DocDraft, Title: title, Body: body, CreatedAt: nowUTC, UpdatedAt: nowUTC,
	}
	r.docs = append(r.docs, d)
	return &d, nil
}

func (r *memFlow16Repo) PublishDocumentTx(_ context.Context, bookingID, authorID, title, body, amendmentReason string, nowUTC time.Time) (*ConsultationDocument, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	maxVer := 0
	draftIdx := -1
	for i, d := range r.docs {
		if d.BookingID != bookingID {
			continue
		}
		if d.Status == DocDraft {
			draftIdx = i
		} else if d.Version != nil && *d.Version > maxVer {
			maxVer = *d.Version
		}
	}
	if maxVer > 0 && amendmentReason == "" {
		return nil, ErrValidationFailed
	}
	if (title == "" || body == "") && draftIdx >= 0 {
		if title == "" {
			title = r.docs[draftIdx].Title
		}
		if body == "" {
			body = r.docs[draftIdx].Body
		}
	}
	if title == "" || body == "" {
		return nil, ErrValidationFailed
	}
	ver := maxVer + 1
	pub := ConsultationDocument{
		ID: id.NewUUID(), BookingID: bookingID, AuthorAccountID: &authorID,
		Status: DocPublished, Version: &ver, Title: title, Body: body,
		AmendmentReason: amendmentReason, PublishedAt: &nowUTC, CreatedAt: nowUTC, UpdatedAt: nowUTC,
	}
	if draftIdx >= 0 {
		r.docs = append(r.docs[:draftIdx], r.docs[draftIdx+1:]...)
	}
	r.docs = append(r.docs, pub)
	return &pub, nil
}

func (r *memFlow16Repo) ListBookingDocuments(_ context.Context, bookingID string, includeDraft bool) ([]ConsultationDocument, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var drafts, pubs []ConsultationDocument
	for _, d := range r.docs {
		if d.BookingID != bookingID {
			continue
		}
		if d.Status == DocDraft {
			if includeDraft {
				drafts = append(drafts, d)
			}
		} else {
			pubs = append(pubs, d)
		}
	}
	// reverse pubs so latest version is first
	for i, j := 0, len(pubs)-1; i < j; i, j = i+1, j-1 {
		pubs[i], pubs[j] = pubs[j], pubs[i]
	}
	return append(drafts, pubs...), nil
}

func TestLiveKitRoomProvider_MintsValidHS256JWT(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	unconf := NewLiveKitRoomProvider(config.RoomConfig{Provider: config.RoomProviderLiveKit})
	if _, err := unconf.MintJoinToken(JoinTokenInput{RoomName: "hm-room-1", Identity: "u1", NowUTC: now}); !errors.Is(err, ErrRoomUnconfigured) {
		t.Fatalf("expected ErrRoomUnconfigured, got %v", err)
	}

	lk := NewLiveKitRoomProvider(config.RoomConfig{
		Provider:         config.RoomProviderLiveKit,
		LiveKitURL:       "wss://test.livekit.cloud",
		LiveKitAPIKey:    "APIkey123",
		LiveKitAPISecret: "super-secret-value-for-testing",
	})
	out, err := lk.MintJoinToken(JoinTokenInput{
		RoomName: "hm-room-abc-v1", Identity: "user-1", DisplayName: "BS. Cindy", Role: RoleDoctor,
		NowUTC: now, TTL: 15 * time.Minute,
	})
	if err != nil {
		t.Fatalf("MintJoinToken failed: %v", err)
	}
	parts := strings.Split(out.Token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT parts, got %d", len(parts))
	}
	mac := hmac.New(sha256.New, []byte("super-secret-value-for-testing"))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expectedSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if parts[2] != expectedSig {
		t.Fatalf("JWT signature mismatch")
	}
	payloadBytes, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Iss   string         `json:"iss"`
		Sub   string         `json:"sub"`
		Video map[string]any `json:"video"`
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		t.Fatalf("unmarshal JWT claims: %v", err)
	}
	if claims.Iss != "APIkey123" || claims.Sub != "user-1" || claims.Video["room"] != "hm-room-abc-v1" || claims.Video["roomJoin"] != true {
		t.Fatalf("unexpected LiveKit claims: %+v", claims)
	}
}

func TestFlow16_PacketSessionDocumentGatesAndHTMLDownload(t *testing.T) {
	ownerID := "11111111-1111-4111-8111-111111111111"
	payerID := "22222222-2222-4222-8222-222222222222"
	doctorAccID := "33333333-3333-4333-8333-333333333333"
	docID := "d0000000-0000-4000-8000-000000000001"
	bookingID := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	profileID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

	repo := newMemFlow16Repo(docID, doctorAccID)
	nowUTC := time.Now().UTC()
	repo.bookings[bookingID] = &Booking{
		ID: bookingID, BookingCode: "HM-1601", DoctorID: docID, DoctorName: "BS. Cindy Hoa",
		PatientProfileID: &profileID, PatientOwnerID: &ownerID, BookerAccountID: &payerID,
		SlotStartAt: nowUTC.Add(5 * time.Minute), SlotEndAt: nowUTC.Add(35 * time.Minute),
		Status: StatusConfirmed, Version: 1,
	}

	svc := NewServiceWithRoom(repo, stubConsultAuthz{ownerID: ownerID}, NewSandboxGateway(), NewSandboxRoomProvider("test-jwt-secret-key")).(*serviceImpl)
	svc.nowFn = func() time.Time { return nowUTC }
	ctx := context.Background()

	// 0. SandboxRoomProvider derives secret from JWT_SECRET (no hard-coded secret)
	if DeriveSandboxRoomSecret("secret-a") == DeriveSandboxRoomSecret("secret-b") {
		t.Fatalf("sandbox room secret must depend on jwtSecret")
	}

	// 1. Payer (non-owner) MUST be blocked from sharing packet, joining room, or reading doc (TC 16-04 / 16-06)
	if _, err := svc.SharePacket(ctx, payerID, bookingID, SharePacketRequest{Scopes: []string{ScopeHealth}}); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("payer must not share packet, got %v", err)
	}
	if _, err := svc.JoinSession(ctx, payerID, bookingID); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("payer must not join session, got %v", err)
	}

	// 2. Owner shares packet -> doctor reads -> owner revokes -> doctor sees shared=false (TC 16-02 / 16-13)
	shared, err := svc.SharePacket(ctx, ownerID, bookingID, SharePacketRequest{Scopes: []string{ScopeMedicine, ScopeHealth}})
	if err != nil || !shared.Shared || shared.Packet.Version != 1 {
		t.Fatalf("share packet failed: %+v err=%v", shared, err)
	}
	docView, err := svc.GetPacket(ctx, doctorAccID, bookingID)
	if err != nil || !docView.Shared || docView.CanRevoke {
		t.Fatalf("doctor should read active packet without revoke permission: %+v err=%v", docView, err)
	}
	revResp, err := svc.RevokePacket(ctx, ownerID, bookingID)
	if err != nil || revResp.Shared || revResp.Packet != nil {
		t.Fatalf("revoke packet must return nil Packet (no snapshot echoed): %+v err=%v", revResp, err)
	}
	afterRev, _ := svc.GetPacket(ctx, doctorAccID, bookingID)
	if afterRev.Shared {
		t.Fatalf("expected packet hidden after revoke")
	}

	// 3. Join -> End -> Rejoin blocked with 409 SESSION_ENDED (TC 16-15); ServiceConfirm is independent
	jp, err := svc.JoinSession(ctx, ownerID, bookingID)
	if err != nil || jp.Role != RolePatient {
		t.Fatalf("patient join failed: %+v err=%v", jp, err)
	}
	jd, err := svc.JoinSession(ctx, doctorAccID, bookingID)
	if err != nil || jd.Role != RoleDoctor || jd.RoomName != jp.RoomName {
		t.Fatalf("doctor must join exact same room: %+v err=%v", jd, err)
	}
	ended, err := svc.EndSession(ctx, doctorAccID, bookingID)
	if err != nil || ended.SessionStatus != SessionEnded || ended.ServiceConfirmed {
		t.Fatalf("ending session must NOT auto-confirm service: %+v err=%v", ended, err)
	}
	if _, err := svc.JoinSession(ctx, ownerID, bookingID); !errors.Is(err, ErrSessionEnded) {
		t.Fatalf("rejoin after ENDED must return ErrSessionEnded, got %v", err)
	}
	conf, err := svc.ConfirmService(ctx, doctorAccID, bookingID)
	if err != nil || !conf.ServiceConfirmed {
		t.Fatalf("ConfirmService failed: %+v err=%v", conf, err)
	}

	// 4. Draft rejected on non-CONFIRMED booking; Draft invisible to patient; Publish v1; Amend v2 requires amendment_reason; HTML download works
	heldID := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	repo.bookings[heldID] = &Booking{
		ID: heldID, BookingCode: "HM-HELD", DoctorID: docID, DoctorName: "BS. Cindy Hoa",
		PatientProfileID: &profileID, PatientOwnerID: &ownerID, Status: StatusHeld, Version: 1,
	}
	if _, err := svc.SaveDocumentDraft(ctx, doctorAccID, heldID, SaveDocumentDraftRequest{Title: "Bad", Body: "Unpaid"}); !errors.Is(err, ErrResourceState) {
		t.Fatalf("expected ErrResourceState saving draft for HELD booking, got %v", err)
	}
	if _, err := svc.PublishDocument(ctx, doctorAccID, heldID, PublishDocumentRequest{Title: "Bad", Body: "Unpaid"}); !errors.Is(err, ErrResourceState) {
		t.Fatalf("expected ErrResourceState publishing doc for HELD booking, got %v", err)
	}
	if _, err := svc.SaveDocumentDraft(ctx, doctorAccID, bookingID, SaveDocumentDraftRequest{Title: "Summary", Body: "Draft text"}); err != nil {
		t.Fatalf("save draft failed: %v", err)
	}
	patDoc, _ := svc.GetDocument(ctx, ownerID, bookingID)
	if patDoc.Draft != nil || patDoc.Published != nil || patDoc.Status != "NOT_PUBLISHED" {
		t.Fatalf("patient must never see draft: %+v", patDoc)
	}
	pub1, err := svc.PublishDocument(ctx, doctorAccID, bookingID, PublishDocumentRequest{})
	if err != nil || pub1.Status != DocPublished || *pub1.Published.Version != 1 {
		t.Fatalf("publish v1 failed: %+v err=%v", pub1, err)
	}
	if _, err := svc.PublishDocument(ctx, doctorAccID, bookingID, PublishDocumentRequest{Title: "Updated", Body: "v2"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("expected ErrValidationFailed without amendment_reason, got %v", err)
	}
	pub2, err := svc.PublishDocument(ctx, doctorAccID, bookingID, PublishDocumentRequest{
		Title: "Updated", Body: "v2 guidance\nline 2", AmendmentReason: "Added hydration note",
	})
	if err != nil || pub2.Status != "AMENDED" || *pub2.Published.Version != 2 || len(pub2.Amendments) != 1 {
		t.Fatalf("amendment v2 failed: %+v err=%v", pub2, err)
	}

	// 5. HTTP HTML download check
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r, NewHandler(svc), func(c *gin.Context) { c.Set(ContextKeyUserID, ownerID); c.Next() }, true)
	req := httptest.NewRequest(http.MethodGet, "/bookings/"+bookingID+"/document/download", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "text/html") || !bytes.Contains(w.Body.Bytes(), []byte("v2 guidance")) {
		t.Fatalf("unexpected HTML download: code=%d ct=%s body=%s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
}
