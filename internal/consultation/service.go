package consultation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"healthmata/internal/config"
	"healthmata/pkg/authz"
	"healthmata/pkg/id"
	"healthmata/pkg/locale"
)

// Service defines business operations for Flows 14 & 15.
type Service interface {
	ListDoctors(ctx context.Context, query, loc string) (*DoctorListResponse, error)
	GetDoctorDetail(ctx context.Context, doctorID, loc string) (*DoctorItem, error)
	GetDoctorSlots(ctx context.Context, doctorID, dateStr string) (*DoctorSlotsResponse, error)

	CreateHold(ctx context.Context, actorID, idempotencyKey string, req CreateHoldRequest) (*BookingActionResponse, error)
	ListBookings(ctx context.Context, actorID string, limit int) (*BookingListResponse, error)
	GetBookingDetail(ctx context.Context, actorID, bookingID string) (*BookingActionResponse, error)

	CreateCheckout(ctx context.Context, actorID, bookingID string) (*CheckoutResponse, error)
	SandboxPay(ctx context.Context, actorID, bookingID string, req SandboxPayRequest) (*PaymentResultResponse, error)
	HandleStripeWebhook(ctx context.Context, headers http.Header, body []byte) (*WebhookResultResponse, error)

	GetChangePreview(ctx context.Context, actorID, bookingID string) (*ChangePreviewResponse, error)
	RescheduleBooking(ctx context.Context, actorID, bookingID, idempotencyKey string, req RescheduleRequest) (*BookingActionResponse, error)
	CancelBooking(ctx context.Context, actorID, bookingID, idempotencyKey string, req CancelBookingRequest) (*BookingActionResponse, error)
	RequestRefund(ctx context.Context, actorID, bookingID string, req RequestRefundRequest) (*BookingActionResponse, error)
	GetRefund(ctx context.Context, actorID, bookingID string, advanceSandbox bool) (*RefundView, error)

	// Flow 16 — Packets, 1-to-1 Video Sessions, Service Confirmation & Documents
	ListDoctorBookings(ctx context.Context, actorID string, limit int) (*DoctorBookingListResponse, error)
	SharePacket(ctx context.Context, actorID, bookingID string, req SharePacketRequest) (*PacketResponse, error)
	GetPacket(ctx context.Context, actorID, bookingID string) (*PacketResponse, error)
	RevokePacket(ctx context.Context, actorID, bookingID string) (*PacketResponse, error)
	JoinSession(ctx context.Context, actorID, bookingID string) (*JoinSessionResponse, error)
	GetSessionStatus(ctx context.Context, actorID, bookingID string) (*SessionStatusResponse, error)
	EndSession(ctx context.Context, actorID, bookingID string) (*SessionStatusResponse, error)
	ConfirmService(ctx context.Context, actorID, bookingID string) (*SessionStatusResponse, error)
	SaveDocumentDraft(ctx context.Context, actorID, bookingID string, req SaveDocumentDraftRequest) (*DocumentResponse, error)
	PublishDocument(ctx context.Context, actorID, bookingID string, req PublishDocumentRequest) (*DocumentResponse, error)
	GetDocument(ctx context.Context, actorID, bookingID string) (*DocumentResponse, error)
	DownloadDocumentHTML(ctx context.Context, actorID, bookingID string) (filename string, htmlBody string, err error)
}

type serviceImpl struct {
	repo    Repository
	author  authz.ProfileAuthorizer
	gateway PaymentGateway
	room    RoomProvider
	nowFn   func() time.Time
}

// NewService constructs a consultation Service with default SandboxRoomProvider.
func NewService(repo Repository, author authz.ProfileAuthorizer, gateway PaymentGateway) Service {
	return NewServiceWithRoom(repo, author, gateway, NewSandboxRoomProvider(""))
}

// NewServiceWithRoom constructs a consultation Service with an explicit RoomProvider (LiveKit or Sandbox).
func NewServiceWithRoom(repo Repository, author authz.ProfileAuthorizer, gateway PaymentGateway, room RoomProvider) Service {
	if room == nil {
		room = NewSandboxRoomProvider("")
	}
	return &serviceImpl{
		repo:    repo,
		author:  author,
		gateway: gateway,
		room:    room,
		nowFn:   func() time.Time { return time.Now().UTC() },
	}
}

func mapAuthzError(err error) error {
	switch {
	case errors.Is(err, authz.ErrAuthRequired):
		return ErrAuthRequired
	case errors.Is(err, authz.ErrInvalidProfileID), errors.Is(err, authz.ErrProfileNotFound):
		return ErrNotFound
	case errors.Is(err, authz.ErrProfileForbidden):
		return ErrAccessDenied
	default:
		return err
	}
}

func validateKey(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > config.MaxIdempotencyKeyLength {
		return "", fmt.Errorf("%w: Idempotency-Key exceeds %d characters", ErrValidationFailed, config.MaxIdempotencyKeyLength)
	}
	return trimmed, nil
}

func hashPayload(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func toDoctorItem(d Doctor, normLoc string) DoctorItem {
	spec := d.SpecialtyI18n[normLoc]
	if spec == "" {
		spec = d.SpecialtyI18n[locale.LocaleVI]
	}
	bio := d.BioI18n[normLoc]
	if bio == "" {
		bio = d.BioI18n[locale.LocaleVI]
	}
	return DoctorItem{
		DoctorID:             d.ID,
		FullName:             d.FullName,
		Specialty:            spec,
		Bio:                  bio,
		ExperienceYears:      d.ExperienceYears,
		Languages:            d.Languages,
		Timezone:             d.Timezone,
		SlotDurationMinutes:  d.SlotDurationMinutes,
		ConsultationFeeMinor: d.ConsultationFeeMinor,
		Currency:             d.Currency,
		Status:               d.Status,
	}
}

func (s *serviceImpl) ListDoctors(ctx context.Context, query, loc string) (*DoctorListResponse, error) {
	normLoc := locale.Normalize(loc)
	docs, err := s.repo.ListActiveDoctors(ctx, query)
	if err != nil {
		return nil, err
	}
	items := make([]DoctorItem, 0, len(docs))
	for _, d := range docs {
		items = append(items, toDoctorItem(d, normLoc))
	}
	return &DoctorListResponse{Items: items}, nil
}

func (s *serviceImpl) GetDoctorDetail(ctx context.Context, doctorID, loc string) (*DoctorItem, error) {
	if !id.IsValidUUID(strings.TrimSpace(doctorID)) {
		return nil, fmt.Errorf("%w: doctor_id must be a valid UUID", ErrValidationFailed)
	}
	d, err := s.repo.GetDoctorByID(ctx, strings.TrimSpace(doctorID))
	if err != nil {
		return nil, err
	}
	item := toDoctorItem(*d, locale.Normalize(loc))
	return &item, nil
}

func (s *serviceImpl) GetDoctorSlots(ctx context.Context, doctorID, dateStr string) (*DoctorSlotsResponse, error) {
	if !id.IsValidUUID(strings.TrimSpace(doctorID)) {
		return nil, fmt.Errorf("%w: doctor_id must be a valid UUID", ErrValidationFailed)
	}
	d, err := s.repo.GetDoctorByID(ctx, strings.TrimSpace(doctorID))
	if err != nil {
		return nil, err
	}
	if d.Status != DoctorStatusActive {
		return nil, fmt.Errorf("%w: doctor is not accepting bookings", ErrResourceState)
	}
	loc, err := time.LoadLocation(d.Timezone)
	if err != nil {
		loc = time.UTC
	}
	nowUTC := s.nowFn()
	if strings.TrimSpace(dateStr) == "" {
		dateStr = nowUTC.In(loc).Format("2006-01-02")
	}
	dayLocal, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(dateStr), loc)
	if err != nil {
		return nil, fmt.Errorf("%w: date must use YYYY-MM-DD format", ErrValidationFailed)
	}
	nextDay := dayLocal.AddDate(0, 0, 1)
	occupied, err := s.repo.ListOccupiedSlotStarts(ctx, d.ID, dayLocal.UTC(), nextDay.UTC(), nowUTC)
	if err != nil {
		return nil, err
	}
	occSet := make(map[int64]bool, len(occupied))
	for _, ts := range occupied {
		occSet[ts.Unix()] = true
	}

	dur := time.Duration(d.SlotDurationMinutes) * time.Minute
	slots := make([]SlotItem, 0, len(d.DailySlots))
	for _, hhmm := range d.DailySlots {
		tLocal, err := time.ParseInLocation("2006-01-02 15:04", dateStr+" "+hhmm, loc)
		if err != nil {
			continue
		}
		startUTC := tLocal.UTC()
		avail := startUTC.After(nowUTC) && !occSet[startUTC.Unix()]
		slots = append(slots, SlotItem{
			LocalTime:   hhmm,
			SlotStartAt: startUTC,
			SlotEndAt:   startUTC.Add(dur),
			Available:   avail,
		})
	}
	return &DoctorSlotsResponse{
		DoctorID:            d.ID,
		Date:                dateStr,
		Timezone:            d.Timezone,
		SlotDurationMinutes: d.SlotDurationMinutes,
		Slots:               slots,
		ServerTime:          nowUTC,
	}, nil
}

func canReadBooking(b Booking, actorID string) bool {
	if b.BookerAccountID != nil && *b.BookerAccountID == actorID {
		return true
	}
	return b.PatientOwnerID != nil && *b.PatientOwnerID == actorID
}

func validateSlotOnDoctorGrid(doc *Doctor, slotStartUTC time.Time) error {
	loc, err := time.LoadLocation(doc.Timezone)
	if err != nil {
		loc = time.UTC
	}
	local := slotStartUTC.In(loc)
	if local.Second() != 0 || local.Nanosecond() != 0 {
		return fmt.Errorf("%w: slot_start_at must align to whole minutes", ErrValidationFailed)
	}
	hhmm := local.Format("15:04")
	for _, allowed := range doc.DailySlots {
		if strings.TrimSpace(allowed) == hhmm {
			return nil
		}
	}
	return fmt.Errorf("%w: slot_start_at (%s %s) is not on the doctor's schedule", ErrValidationFailed, hhmm, doc.Timezone)
}

func (s *serviceImpl) submitGatewayRefund(ctx context.Context, bookingID string, rv *RefundView, nowUTC time.Time) (*RefundView, error) {
	if rv == nil || s.gateway == nil {
		return rv, nil
	}
	charge, err := s.repo.GetLatestVerifiedChargeTx(ctx, bookingID)
	if err != nil || charge.ExternalTxID == nil || strings.TrimSpace(*charge.ExternalTxID) == "" {
		return rv, nil
	}
	out, err := s.gateway.CreateRefund(ctx, RefundInput{
		ReferenceCode:   rv.ReferenceCode,
		PaymentIntentID: *charge.ExternalTxID,
		BookingID:       bookingID,
		AmountMinor:     rv.AmountMinor,
	})
	if err != nil {
		return rv, err
	}
	updated, err := s.repo.AttachRefundResult(ctx, bookingID, rv.ReferenceCode, out.ExternalTxID, out.Status, nowUTC)
	if err != nil {
		return rv, err
	}
	return updated, nil
}

func (s *serviceImpl) CreateHold(ctx context.Context, actorID, idempotencyKey string, req CreateHoldRequest) (*BookingActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	if !req.ConfirmPatient {
		return nil, fmt.Errorf("%w: confirm_patient must be true", ErrValidationFailed)
	}
	if !id.IsValidUUID(strings.TrimSpace(req.DoctorID)) {
		return nil, fmt.Errorf("%w: doctor_id must be a valid UUID", ErrValidationFailed)
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > config.ConsultationMaxReasonRunes {
		return nil, fmt.Errorf("%w: reason exceeds %d characters", ErrValidationFailed, config.ConsultationMaxReasonRunes)
	}

	// Owner can always book for self; caregiver requires active health write grant on the patient profile.
	access, err := s.author.AuthorizeProfileScope(ctx, actorID, strings.TrimSpace(req.PatientProfileID), authz.ScopeWriteHealth)
	if err != nil {
		return nil, mapAuthzError(err)
	}
	doc, err := s.repo.GetDoctorByID(ctx, strings.TrimSpace(req.DoctorID))
	if err != nil {
		return nil, err
	}
	if doc.Status != DoctorStatusActive {
		return nil, fmt.Errorf("%w: doctor is currently unavailable", ErrResourceState)
	}

	nowUTC := s.nowFn()
	startUTC := req.SlotStartAt.UTC()
	if !startUTC.After(nowUTC) {
		return nil, fmt.Errorf("%w: slot_start_at must be in the future", ErrValidationFailed)
	}
	if startUTC.After(nowUTC.AddDate(0, 0, config.ConsultationMaxBookingDaysAhead)) {
		return nil, fmt.Errorf("%w: slot_start_at exceeds %d days ahead", ErrValidationFailed, config.ConsultationMaxBookingDaysAhead)
	}
	if err := validateSlotOnDoctorGrid(doc, startUTC); err != nil {
		return nil, err
	}

	endUTC := startUTC.Add(time.Duration(doc.SlotDurationMinutes) * time.Minute)
	bookingCode := config.ConsultationBookingCodePrefix + nowUTC.Format("0201") + "-" + strings.ToUpper(strings.ReplaceAll(id.NewUUID(), "-", "")[:5])
	profileID := access.ProfileID
	b := Booking{
		ID:                  id.NewUUID(),
		BookingCode:         bookingCode,
		DoctorID:            doc.ID,
		DoctorName:          doc.FullName,
		DoctorTimezone:      doc.Timezone,
		SlotDurationMinutes: doc.SlotDurationMinutes,
		PatientProfileID:    &profileID,
		BookerAccountID:     &actorID,
		SlotStartAt:         startUTC,
		SlotEndAt:           endUTC,
		Reason:              reason,
		HoldExpiresAt:       nowUTC.Add(config.ConsultationHoldDuration),
		QuoteAmountMinor:    doc.ConsultationFeeMinor,
		PlatformFeeMinor:    doc.PlatformFeeMinor,
		Currency:            doc.Currency,
		CancelCutoffHours:   config.ConsultationDefaultCancelCutoffHrs,
	}
	payloadHash := hashPayload(struct {
		Action    string    `json:"action"`
		DoctorID  string    `json:"doctor_id"`
		ProfileID string    `json:"patient_profile_id"`
		SlotStart time.Time `json:"slot_start_at"`
	}{CommandCreateHold, doc.ID, profileID, startUTC})

	return s.repo.CreateHoldTx(ctx, b, key, payloadHash, nowUTC)
}

func (s *serviceImpl) ListBookings(ctx context.Context, actorID string, limit int) (*BookingListResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	items, err := s.repo.ListBookingsByBooker(ctx, actorID, limit, s.nowFn())
	if err != nil {
		return nil, err
	}
	return &BookingListResponse{Items: items}, nil
}

func (s *serviceImpl) GetBookingDetail(ctx context.Context, actorID, bookingID string) (*BookingActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, payStatus, rf, err := s.repo.GetBookingDetail(ctx, strings.TrimSpace(bookingID))
	if err != nil {
		return nil, err
	}
	if !canReadBooking(*b, actorID) {
		return nil, ErrAccessDenied
	}
	resp := &BookingActionResponse{
		Booking: toBookingView(*b, payStatus, s.nowFn()),
	}
	if rf != nil {
		rv := toRefundView(*rf, b.Currency)
		resp.Refund = &rv
	}
	return resp, nil
}

func (s *serviceImpl) CreateCheckout(ctx context.Context, actorID, bookingID string) (*CheckoutResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	nowUTC := s.nowFn()
	refCode := config.ConsultationPaymentRefPrefix + strings.ToUpper(strings.ReplaceAll(id.NewUUID(), "-", "")[:10])
	b, charge, _, err := s.repo.CreateOrGetPendingChargeTx(ctx, actorID, strings.TrimSpace(bookingID), refCode, nowUTC)
	if err != nil {
		return nil, err
	}
	instr, err := s.gateway.CreateCheckout(ctx, CheckoutInput{
		ReferenceCode: charge.ReferenceCode,
		AmountMinor:   charge.AmountMinor,
		Currency:      b.Currency,
		BookingCode:   b.BookingCode,
	})
	if err != nil {
		return nil, err
	}
	if instr.ExternalTxID != "" {
		_ = s.repo.AttachChargeExternalID(ctx, charge.ID, instr.ExternalTxID, nowUTC)
	}
	return &CheckoutResponse{
		BookingID:     b.ID,
		ActionType:    instr.ActionType,
		ReferenceCode: charge.ReferenceCode,
		AmountMinor:   charge.AmountMinor,
		Currency:      b.Currency,
		ClientSecret:  instr.ClientSecret,
		HoldExpiresAt: b.HoldExpiresAt,
	}, nil
}

func (s *serviceImpl) SandboxPay(ctx context.Context, actorID, bookingID string, req SandboxPayRequest) (*PaymentResultResponse, error) {
	if !s.gateway.IsSandbox() {
		return nil, ErrGatewayUnconfigured
	}
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	outcome := strings.ToUpper(strings.TrimSpace(req.Outcome))
	if outcome == "" {
		outcome = SandboxPayConfirmed
	}
	if outcome != SandboxPayConfirmed && outcome != SandboxPayLateAfterExpiry {
		return nil, fmt.Errorf("%w: outcome must be CONFIRMED or LATE_AFTER_EXPIRY", ErrValidationFailed)
	}

	nowUTC := s.nowFn()
	refCode := config.ConsultationPaymentRefPrefix + strings.ToUpper(strings.ReplaceAll(id.NewUUID(), "-", "")[:10])
	_, charge, _, err := s.repo.CreateOrGetPendingChargeTx(ctx, actorID, strings.TrimSpace(bookingID), refCode, nowUTC)
	if err != nil {
		return nil, err
	}
	return s.repo.ApplyPaymentVerifiedTx(ctx, charge.ReferenceCode, "pi_sbx_"+strings.ToLower(charge.ReferenceCode), charge.AmountMinor, outcome == SandboxPayLateAfterExpiry, nowUTC)
}

func (s *serviceImpl) HandleStripeWebhook(ctx context.Context, headers http.Header, body []byte) (*WebhookResultResponse, error) {
	ev, err := s.gateway.ParseWebhook(ctx, headers, body)
	if err != nil {
		return nil, err
	}
	nowUTC := s.nowFn()
	switch ev.EventType {
	case StripeEventPaymentIntentSucceeded:
		if ev.ReferenceCode == "" {
			return &WebhookResultResponse{EventType: ev.EventType, Result: WebhookResultIgnored}, nil
		}
		if _, err := s.repo.ApplyPaymentVerifiedTx(ctx, ev.ReferenceCode, ev.ExternalTxID, ev.AmountMinor, false, nowUTC); err != nil {
			return nil, err
		}
		return &WebhookResultResponse{EventType: ev.EventType, Result: WebhookResultProcessed}, nil
	case StripeEventChargeRefunded, StripeEventRefundUpdated:
		if ev.EventType == StripeEventRefundUpdated && ev.RefundStatus != "" && ev.RefundStatus != "succeeded" {
			return &WebhookResultResponse{EventType: ev.EventType, Result: WebhookResultIgnored}, nil
		}
		if ev.ReferenceCode == "" && ev.PaymentIntentID == "" {
			return &WebhookResultResponse{EventType: ev.EventType, Result: WebhookResultIgnored}, nil
		}
		if err := s.repo.ApplyRefundSucceededTx(ctx, ev.ReferenceCode, ev.PaymentIntentID, ev.ExternalTxID, nowUTC); err != nil {
			return nil, err
		}
		return &WebhookResultResponse{EventType: ev.EventType, Result: WebhookResultProcessed}, nil
	default:
		return &WebhookResultResponse{EventType: ev.EventType, Result: WebhookResultIgnored}, nil
	}
}

func (s *serviceImpl) GetChangePreview(ctx context.Context, actorID, bookingID string) (*ChangePreviewResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	b, payStatus, _, err := s.repo.GetBookingDetail(ctx, strings.TrimSpace(bookingID))
	if err != nil {
		return nil, err
	}
	if b.BookerAccountID == nil || *b.BookerAccountID != actorID {
		return nil, ErrAccessDenied
	}
	nowUTC := s.nowFn()
	within := CanModifyWithinCutoff(*b, nowUTC)
	estRefund := int64(0)
	if within && payStatus == TxStatusVerified {
		estRefund = b.QuoteAmountMinor
	}
	return &ChangePreviewResponse{
		BookingID:             b.ID,
		Version:               b.Version,
		CurrentStatus:         EffectiveBookingStatus(*b, nowUTC),
		SlotStartAt:           b.SlotStartAt,
		CancelCutoffHours:     b.CancelCutoffHours,
		CanReschedule:         within,
		CanCancel:             b.Status == StatusConfirmed || b.Status == StatusHeld,
		EligibleForFullRefund: within && payStatus == TxStatusVerified,
		EstimatedRefundMinor:  estRefund,
		Currency:              b.Currency,
		ServerTime:            nowUTC,
	}, nil
}

func (s *serviceImpl) RescheduleBooking(ctx context.Context, actorID, bookingID, idempotencyKey string, req RescheduleRequest) (*BookingActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	if req.ExpectedVersion < 1 {
		return nil, fmt.Errorf("%w: expected_version must be >= 1", ErrValidationFailed)
	}
	nowUTC := s.nowFn()
	newStart := req.NewSlotStartAt.UTC()
	if !newStart.After(nowUTC) {
		return nil, fmt.Errorf("%w: new_slot_start_at must be in the future", ErrValidationFailed)
	}
	b, _, _, err := s.repo.GetBookingDetail(ctx, strings.TrimSpace(bookingID))
	if err != nil {
		return nil, err
	}
	if newStart.Equal(b.SlotStartAt.UTC()) {
		return nil, fmt.Errorf("%w: new_slot_start_at must differ from current slot", ErrValidationFailed)
	}
	doc, err := s.repo.GetDoctorByID(ctx, b.DoctorID)
	if err != nil {
		return nil, err
	}
	if err := validateSlotOnDoctorGrid(doc, newStart); err != nil {
		return nil, err
	}
	newEnd := newStart.Add(time.Duration(b.SlotDurationMinutes) * time.Minute)
	payloadHash := hashPayload(struct {
		Action          string    `json:"action"`
		BookingID       string    `json:"booking_id"`
		NewSlotStartAt  time.Time `json:"new_slot_start_at"`
		ExpectedVersion int       `json:"expected_version"`
	}{CommandRescheduleBooking, b.ID, newStart, req.ExpectedVersion})
	return s.repo.RescheduleBookingTx(ctx, actorID, b.ID, newStart, newEnd, req.ExpectedVersion, key, payloadHash, nowUTC)
}

func (s *serviceImpl) CancelBooking(ctx context.Context, actorID, bookingID, idempotencyKey string, req CancelBookingRequest) (*BookingActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	key, err := validateKey(idempotencyKey)
	if err != nil {
		return nil, err
	}
	if req.ExpectedVersion < 1 {
		return nil, fmt.Errorf("%w: expected_version must be >= 1", ErrValidationFailed)
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > config.ConsultationMaxCancelReasonRunes {
		return nil, fmt.Errorf("%w: reason exceeds %d characters", ErrValidationFailed, config.ConsultationMaxCancelReasonRunes)
	}
	payloadHash := hashPayload(struct {
		Action          string `json:"action"`
		BookingID       string `json:"booking_id"`
		Reason          string `json:"reason"`
		ExpectedVersion int    `json:"expected_version"`
	}{CommandCancelBooking, strings.TrimSpace(bookingID), reason, req.ExpectedVersion})
	nowUTC := s.nowFn()
	resp, err := s.repo.CancelBookingTx(ctx, actorID, strings.TrimSpace(bookingID), reason, req.ExpectedVersion, key, payloadHash, nowUTC)
	if err != nil {
		return nil, err
	}
	if resp.Refund != nil && resp.Refund.Status == TxStatusPending {
		if updated, gErr := s.submitGatewayRefund(ctx, resp.Booking.BookingID, resp.Refund, nowUTC); gErr == nil {
			resp.Refund = updated
		}
	}
	return resp, nil
}

func (s *serviceImpl) RequestRefund(ctx context.Context, actorID, bookingID string, req RequestRefundRequest) (*BookingActionResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > config.ConsultationMaxCancelReasonRunes {
		return nil, fmt.Errorf("%w: reason exceeds %d characters", ErrValidationFailed, config.ConsultationMaxCancelReasonRunes)
	}
	nowUTC := s.nowFn()
	resp, err := s.repo.RequestRefundForUnconfirmedTx(ctx, actorID, strings.TrimSpace(bookingID), reason, nowUTC)
	if err != nil {
		return nil, err
	}
	if resp.Refund != nil && resp.Refund.Status == TxStatusPending {
		if updated, gErr := s.submitGatewayRefund(ctx, resp.Booking.BookingID, resp.Refund, nowUTC); gErr == nil {
			resp.Refund = updated
		}
	}
	return resp, nil
}

func (s *serviceImpl) GetRefund(ctx context.Context, actorID, bookingID string, advanceSandbox bool) (*RefundView, error) {
	if strings.TrimSpace(actorID) == "" {
		return nil, ErrAuthRequired
	}
	if !id.IsValidUUID(strings.TrimSpace(bookingID)) {
		return nil, fmt.Errorf("%w: booking_id must be a valid UUID", ErrValidationFailed)
	}
	return s.repo.PollOrAdvanceRefundTx(ctx, actorID, strings.TrimSpace(bookingID), advanceSandbox && s.gateway.IsSandbox(), s.nowFn())
}
