package consultation

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"
	"unicode/utf8"

	"healthmata/internal/config"
	"healthmata/pkg/id"
)

func normalizeScopes(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: at least one scope (MEDICINE, HEALTH, REPORT) is required", ErrValidationFailed)
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		u := strings.ToUpper(strings.TrimSpace(s))
		switch u {
		case ScopeMedicine, ScopeHealth, ScopeReport:
			if !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		default:
			return nil, fmt.Errorf("%w: unsupported packet scope %q", ErrValidationFailed, s)
		}
	}
	return out, nil
}

func isPatientOwner(b Booking, actorID string) bool {
	return b.PatientOwnerID != nil && *b.PatientOwnerID == actorID
}

func isAssignedActiveDoctorOnBooking(b Booking, actorID string) bool {
	return b.DoctorStatus == DoctorStatusActive && b.DoctorAccountID != nil && *b.DoctorAccountID == actorID
}

// resolveSessionParticipant checks strict 1-to-1 access using data already loaded in GetBookingAccess (0 extra SQL queries).
// Payers/caregivers who are not the profile owner are always blocked with 403 ACCESS_DENIED (TC 16-04, TC 16-06).
func resolveSessionParticipant(actorID string, b Booking) (role string, displayName string, err error) {
	if isPatientOwner(b, actorID) {
		return RolePatient, RoleDisplayPatient, nil
	}
	if isAssignedActiveDoctorOnBooking(b, actorID) {
		return RoleDoctor, b.DoctorName, nil
	}
	return "", "", ErrAccessDenied
}

func isActiveConsultationState(status string) bool {
	return status == StatusConfirmed || status == StatusCompleted
}

func buildRoomName(b Booking) string {
	return fmt.Sprintf("%s%s-v%d", config.ConsultationRoomNamePrefix, b.ID, b.Version)
}

func toSessionStatusResponse(b Booking, sum *SessionSummary, nowUTC time.Time) *SessionStatusResponse {
	sessStatus := SessionWaiting
	serviceConfirmed := false
	if sum != nil && sum.Session != nil {
		sessStatus = sum.Session.Status
		serviceConfirmed = sum.Session.ServiceConfirmedAt != nil
	}
	docVer := 0
	hasPacket := false
	if sum != nil {
		docVer = sum.PublishedDocumentVersion
		hasPacket = sum.HasActivePacket
	}
	docStatus := DocNotPublished
	if docVer > 1 {
		docStatus = DocAmended
	} else if docVer == 1 {
		docStatus = DocPublished
	}
	var sessPtr *ConsultationSession
	if sum != nil {
		sessPtr = sum.Session
	}
	return &SessionStatusResponse{
		BookingID:                b.ID,
		BookingStatus:            EffectiveBookingStatus(b, nowUTC),
		SessionStatus:            sessStatus,
		ServiceConfirmed:         serviceConfirmed,
		DocumentStatus:           docStatus,
		PublishedDocumentVersion: docVer,
		HasActivePacket:          hasPacket,
		Session:                  sessPtr,
		ServerTime:               nowUTC,
	}
}

func buildDocumentResponse(bookingID string, docs []ConsultationDocument, includeDraft bool) *DocumentResponse {
	resp := &DocumentResponse{
		BookingID:  bookingID,
		Status:     DocNotPublished,
		Amendments: make([]ConsultationDocument, 0),
	}
	for _, d := range docs {
		cp := d
		if d.Status == DocDraft {
			if includeDraft {
				resp.Draft = &cp
			}
			continue
		}
		if resp.Published == nil {
			resp.Published = &cp
		} else {
			resp.Amendments = append(resp.Amendments, cp)
		}
	}
	if resp.Published != nil {
		if len(resp.Amendments) > 0 {
			resp.Status = DocAmended
		} else {
			resp.Status = DocPublished
		}
	} else if resp.Draft != nil {
		resp.Status = DocDraft
	}
	return resp
}

func (s *serviceImpl) ListDoctorBookings(ctx context.Context, actorID string, limit int) (*DoctorBookingListResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	doc, err := s.repo.GetDoctorByAccountID(ctx, actorID)
	if err != nil {
		return nil, ErrAccessDenied
	}
	if doc.Status != DoctorStatusActive {
		return nil, fmt.Errorf("%w: doctor account is not active", ErrAccessDenied)
	}
	items, err := s.repo.ListDoctorBookings(ctx, doc.ID, limit, s.nowFn())
	if err != nil {
		return nil, err
	}
	return &DoctorBookingListResponse{DoctorID: doc.ID, Items: items}, nil
}

func (s *serviceImpl) SharePacket(ctx context.Context, actorID, bookingID string, req SharePacketRequest) (*PacketResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	scopes, err := normalizeScopes(req.Scopes)
	if err != nil {
		return nil, err
	}
	p, err := s.repo.SharePacketTx(ctx, bid, actorID, scopes, s.nowFn())
	if err != nil {
		return nil, err
	}
	return &PacketResponse{BookingID: bid, Shared: true, CanRevoke: true, Packet: p}, nil
}

func (s *serviceImpl) GetPacket(ctx context.Context, actorID, bookingID string) (*PacketResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	role, _, err := resolveSessionParticipant(actorID, *b)
	if err != nil {
		return nil, err
	}
	if !isActiveConsultationState(b.Status) {
		return &PacketResponse{BookingID: bid, Shared: false, CanRevoke: false, Packet: nil}, nil
	}
	p, err := s.repo.GetActivePacket(ctx, bid, s.nowFn())
	if err != nil {
		return nil, err
	}
	return &PacketResponse{
		BookingID: bid,
		Shared:    p != nil,
		CanRevoke: p != nil && role == RolePatient,
		Packet:    p,
	}, nil
}

func (s *serviceImpl) RevokePacket(ctx context.Context, actorID, bookingID string) (*PacketResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	if _, err := s.repo.RevokePacketTx(ctx, bid, actorID, s.nowFn()); err != nil {
		return nil, err
	}
	// Do not echo heavy snapshot_data back over the network after revocation.
	return &PacketResponse{BookingID: bid, Shared: false, CanRevoke: false, Packet: nil}, nil
}

func (s *serviceImpl) JoinSession(ctx context.Context, actorID, bookingID string) (*JoinSessionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	role, displayName, err := resolveSessionParticipant(actorID, *b)
	if err != nil {
		return nil, err
	}
	if b.Status != StatusConfirmed {
		return nil, fmt.Errorf("%w: booking must be CONFIRMED to join session", ErrResourceState)
	}

	nowUTC := s.nowFn()
	// Enforce booking window when using real LiveKit; Sandbox allows immediate FE/QA testing.
	if !s.room.IsSandbox() {
		earliest := b.SlotStartAt.Add(-config.ConsultationJoinEarlyWindow)
		latest := b.SlotEndAt.Add(config.ConsultationJoinLateWindow)
		if nowUTC.Before(earliest) || nowUTC.After(latest) {
			return nil, fmt.Errorf("%w: outside allowed consultation join window", ErrResourceState)
		}
	}

	roomName := buildRoomName(*b)
	tokOut, err := s.room.MintJoinToken(JoinTokenInput{
		RoomName:    roomName,
		Identity:    actorID,
		DisplayName: displayName,
		Role:        role,
		NowUTC:      nowUTC,
		TTL:         config.ConsultationJoinTokenTTL,
	})
	if err != nil {
		return nil, err
	}
	sess, err := s.repo.UpsertSessionOnJoinTx(ctx, bid, tokOut.Channel, roomName, role, nowUTC)
	if err != nil {
		return nil, err
	}
	return &JoinSessionResponse{
		BookingID: bid,
		RoomName:  roomName,
		Channel:   tokOut.Channel,
		WSURL:     tokOut.WSURL,
		Token:     tokOut.Token,
		ExpiresAt: tokOut.ExpiresAt,
		Role:      role,
		Session:   sess,
	}, nil
}

func (s *serviceImpl) GetSessionStatus(ctx context.Context, actorID, bookingID string) (*SessionStatusResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	if _, _, err := resolveSessionParticipant(actorID, *b); err != nil {
		return nil, err
	}
	nowUTC := s.nowFn()
	sum, err := s.repo.GetSessionSummary(ctx, bid, nowUTC)
	if err != nil {
		return nil, err
	}
	return toSessionStatusResponse(*b, sum, nowUTC), nil
}

func (s *serviceImpl) EndSession(ctx context.Context, actorID, bookingID string) (*SessionStatusResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	if _, _, err := resolveSessionParticipant(actorID, *b); err != nil {
		return nil, err
	}
	nowUTC := s.nowFn()
	if _, err := s.repo.EndSessionTx(ctx, bid, actorID, nowUTC); err != nil {
		return nil, err
	}
	sum, err := s.repo.GetSessionSummary(ctx, bid, nowUTC)
	if err != nil {
		return nil, err
	}
	return toSessionStatusResponse(*b, sum, nowUTC), nil
}

func (s *serviceImpl) ConfirmService(ctx context.Context, actorID, bookingID string) (*SessionStatusResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	if !isAssignedActiveDoctorOnBooking(*b, actorID) {
		return nil, ErrAccessDenied
	}
	nowUTC := s.nowFn()
	if _, err := s.repo.ConfirmServiceTx(ctx, bid, actorID, nowUTC); err != nil {
		return nil, err
	}
	sum, err := s.repo.GetSessionSummary(ctx, bid, nowUTC)
	if err != nil {
		return nil, err
	}
	return toSessionStatusResponse(*b, sum, nowUTC), nil
}

func (s *serviceImpl) SaveDocumentDraft(ctx context.Context, actorID, bookingID string, req SaveDocumentDraftRequest) (*DocumentResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	title := strings.TrimSpace(req.Title)
	body := strings.TrimSpace(req.Body)
	if title == "" || body == "" {
		return nil, fmt.Errorf("%w: title and body are required", ErrValidationFailed)
	}
	if utf8.RuneCountInString(title) > config.ConsultationDocMaxTitleRunes {
		return nil, fmt.Errorf("%w: title exceeds %d characters", ErrValidationFailed, config.ConsultationDocMaxTitleRunes)
	}
	if utf8.RuneCountInString(body) > config.ConsultationDocMaxBodyRunes {
		return nil, fmt.Errorf("%w: body exceeds %d characters", ErrValidationFailed, config.ConsultationDocMaxBodyRunes)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	if !isAssignedActiveDoctorOnBooking(*b, actorID) {
		return nil, ErrAccessDenied
	}
	if !isActiveConsultationState(b.Status) {
		return nil, fmt.Errorf("%w: document draft requires CONFIRMED or COMPLETED booking", ErrResourceState)
	}
	if _, err := s.repo.UpsertDocumentDraftTx(ctx, bid, actorID, title, body, s.nowFn()); err != nil {
		return nil, err
	}
	docs, err := s.repo.ListBookingDocuments(ctx, bid, true)
	if err != nil {
		return nil, err
	}
	return buildDocumentResponse(bid, docs, true), nil
}

func (s *serviceImpl) PublishDocument(ctx context.Context, actorID, bookingID string, req PublishDocumentRequest) (*DocumentResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	title := strings.TrimSpace(req.Title)
	body := strings.TrimSpace(req.Body)
	reason := strings.TrimSpace(req.AmendmentReason)
	if utf8.RuneCountInString(title) > config.ConsultationDocMaxTitleRunes {
		return nil, fmt.Errorf("%w: title exceeds %d characters", ErrValidationFailed, config.ConsultationDocMaxTitleRunes)
	}
	if utf8.RuneCountInString(body) > config.ConsultationDocMaxBodyRunes {
		return nil, fmt.Errorf("%w: body exceeds %d characters", ErrValidationFailed, config.ConsultationDocMaxBodyRunes)
	}
	if utf8.RuneCountInString(reason) > config.ConsultationDocMaxAmendmentReasonRunes {
		return nil, fmt.Errorf("%w: amendment_reason exceeds %d characters", ErrValidationFailed, config.ConsultationDocMaxAmendmentReasonRunes)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	if !isAssignedActiveDoctorOnBooking(*b, actorID) {
		return nil, ErrAccessDenied
	}
	if !isActiveConsultationState(b.Status) {
		return nil, fmt.Errorf("%w: document publish requires CONFIRMED or COMPLETED booking", ErrResourceState)
	}
	if _, err := s.repo.PublishDocumentTx(ctx, bid, actorID, title, body, reason, s.nowFn()); err != nil {
		return nil, err
	}
	docs, err := s.repo.ListBookingDocuments(ctx, bid, true)
	if err != nil {
		return nil, err
	}
	return buildDocumentResponse(bid, docs, true), nil
}

func (s *serviceImpl) GetDocument(ctx context.Context, actorID, bookingID string) (*DocumentResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return nil, err
	}
	role, _, err := resolveSessionParticipant(actorID, *b)
	if err != nil {
		return nil, err
	}
	includeDraft := role == RoleDoctor
	docs, err := s.repo.ListBookingDocuments(ctx, bid, includeDraft)
	if err != nil {
		return nil, err
	}
	return buildDocumentResponse(bid, docs, includeDraft), nil
}

func (s *serviceImpl) DownloadDocumentHTML(ctx context.Context, actorID, bookingID string) (string, string, error) {
	if strings.TrimSpace(actorID) == "" {
		return "", "", ErrAuthRequired
	}
	bid := strings.TrimSpace(bookingID)
	if !id.IsValidUUID(bid) {
		return "", "", fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, err := s.repo.GetBookingAccess(ctx, bid)
	if err != nil {
		return "", "", err
	}
	if _, _, err := resolveSessionParticipant(actorID, *b); err != nil {
		return "", "", err
	}
	docs, err := s.repo.ListBookingDocuments(ctx, bid, false)
	if err != nil {
		return "", "", err
	}
	if len(docs) == 0 {
		return "", "", ErrNotFound
	}
	pub := docs[0]
	ver := 1
	if pub.Version != nil {
		ver = *pub.Version
	}
	pubTime := ""
	if pub.PublishedAt != nil {
		pubTime = pub.PublishedAt.UTC().Format(time.RFC3339)
	}
	filename := fmt.Sprintf("HealMata-%s-v%d.html", b.BookingCode, ver)
	bodyHTML := strings.ReplaceAll(html.EscapeString(pub.Body), "\n", "<br>")
	docHTML := fmt.Sprintf(
		`<!doctype html><html lang="vi"><head><meta charset="utf-8"><title>%s</title></head><body style="font:16px/1.6 Arial,sans-serif;max-width:720px;margin:40px auto;padding:0 16px"><h1>%s</h1><p><strong>Phiên bản:</strong> v%d &middot; <strong>Bác sĩ:</strong> %s &middot; <strong>Lịch:</strong> %s &middot; <strong>Công bố:</strong> %s</p><hr><div>%s</div></body></html>`,
		html.EscapeString(pub.Title),
		html.EscapeString(pub.Title),
		ver,
		html.EscapeString(b.DoctorName),
		html.EscapeString(b.BookingCode),
		html.EscapeString(pubTime),
		bodyHTML,
	)
	return filename, docHTML, nil
}
