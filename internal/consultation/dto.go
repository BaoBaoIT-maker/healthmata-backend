package consultation

import "time"

// DoctorItem is the localized practitioner card/profile returned on s49 and s50 (no fake ratings).
type DoctorItem struct {
	DoctorID             string   `json:"doctor_id"`
	FullName             string   `json:"full_name"`
	Specialty            string   `json:"specialty"`
	Bio                  string   `json:"bio"`
	ExperienceYears      int      `json:"experience_years"`
	Languages            []string `json:"languages"`
	Timezone             string   `json:"timezone"`
	SlotDurationMinutes  int      `json:"slot_duration_minutes"`
	ConsultationFeeMinor int64    `json:"consultation_fee_minor"`
	Currency             string   `json:"currency"`
	Status               string   `json:"status"`
}

// DoctorListResponse wraps s49 practitioner directory results.
type DoctorListResponse struct {
	Items []DoctorItem `json:"items"`
}

// SlotItem represents one bookable time window on s51 / s51-change.
type SlotItem struct {
	LocalTime   string    `json:"local_time"`
	SlotStartAt time.Time `json:"slot_start_at"`
	SlotEndAt   time.Time `json:"slot_end_at"`
	Available   bool      `json:"available"`
}

// DoctorSlotsResponse returns server-authoritative availability for a given date.
type DoctorSlotsResponse struct {
	DoctorID            string     `json:"doctor_id"`
	Date                string     `json:"date"`
	Timezone            string     `json:"timezone"`
	SlotDurationMinutes int        `json:"slot_duration_minutes"`
	Slots               []SlotItem `json:"slots"`
	ServerTime          time.Time  `json:"server_time"`
}

// CreateHoldRequest creates a 5-minute HELD booking & server quote (s51 -> s52).
type CreateHoldRequest struct {
	DoctorID         string    `json:"doctor_id"`
	PatientProfileID string    `json:"patient_profile_id"`
	SlotStartAt      time.Time `json:"slot_start_at"`
	Reason           string    `json:"reason"`
	ConfirmPatient   bool      `json:"confirm_patient"`
}

// BookingView exposes booking, payment, and policy state separately (never collapsing paid == confirmed).
type BookingView struct {
	BookingID           string     `json:"booking_id"`
	BookingCode         string     `json:"booking_code"`
	DoctorID            string     `json:"doctor_id"`
	DoctorName          string     `json:"doctor_name"`
	PatientProfileID    *string    `json:"patient_profile_id,omitempty"`
	Timezone            string     `json:"timezone"`
	SlotStartAt         time.Time  `json:"slot_start_at"`
	SlotEndAt           time.Time  `json:"slot_end_at"`
	SlotDurationMinutes int        `json:"slot_duration_minutes"`
	Reason              string     `json:"reason"`
	Status              string     `json:"status"`
	PaymentStatus       string     `json:"payment_status"`
	HoldExpiresAt       time.Time  `json:"hold_expires_at"`
	QuoteAmountMinor    int64      `json:"quote_amount_minor"`
	Currency            string     `json:"currency"`
	CancelCutoffHours   int        `json:"cancel_cutoff_hours"`
	Version             int        `json:"version"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	ResolvedAt          *time.Time `json:"resolved_at,omitempty"`
}

// BookingActionResponse wraps hold, reschedule, and cancel mutations.
type BookingActionResponse struct {
	OperationID string      `json:"operation_id"`
	Booking     BookingView `json:"booking"`
	Refund      *RefundView `json:"refund,omitempty"`
}

// BookingListResponse wraps s55 booking list.
type BookingListResponse struct {
	Items []BookingView `json:"items"`
}

// CheckoutResponse returns Stripe PaymentSheet client_secret or SANDBOX checkout instruction (s53).
type CheckoutResponse struct {
	BookingID     string    `json:"booking_id"`
	ActionType    string    `json:"action_type"` // SANDBOX or STRIPE_PAYMENT_SHEET
	ReferenceCode string    `json:"reference_code"`
	AmountMinor   int64     `json:"amount_minor"`
	Currency      string    `json:"currency"`
	ClientSecret  string    `json:"client_secret,omitempty"`
	HoldExpiresAt time.Time `json:"hold_expires_at"`
}

// SandboxPayRequest simulates Stripe webhook confirmation when PAYMENT_GATEWAY=SANDBOX.
type SandboxPayRequest struct {
	Outcome string `json:"outcome"` // CONFIRMED (default) or LATE_AFTER_EXPIRY
}

// PaymentResultResponse separates payment verification from booking confirmation (s54).
type PaymentResultResponse struct {
	PaymentReference string      `json:"payment_reference"`
	PaymentStatus    string      `json:"payment_status"`
	Booking          BookingView `json:"booking"`
	NeedsRefund      bool        `json:"needs_refund"`
}

// ChangePreviewResponse shows server-authoritative reschedule/cancel eligibility and refund estimate (s57).
type ChangePreviewResponse struct {
	BookingID            string    `json:"booking_id"`
	Version              int       `json:"version"`
	CurrentStatus        string    `json:"current_status"`
	SlotStartAt          time.Time `json:"slot_start_at"`
	CancelCutoffHours    int       `json:"cancel_cutoff_hours"`
	CanReschedule        bool      `json:"can_reschedule"`
	CanCancel            bool      `json:"can_cancel"`
	EligibleForFullRefund bool     `json:"eligible_for_full_refund"`
	EstimatedRefundMinor int64     `json:"estimated_refund_minor"`
	Currency             string    `json:"currency"`
	ServerTime           time.Time `json:"server_time"`
}

// RescheduleRequest commits an atomic slot swap (s52-change).
type RescheduleRequest struct {
	NewSlotStartAt  time.Time `json:"new_slot_start_at"`
	ExpectedVersion int       `json:"expected_version"`
}

// CancelBookingRequest cancels a booking after POP18 confirmation.
type CancelBookingRequest struct {
	Reason          string `json:"reason"`
	ExpectedVersion int    `json:"expected_version"`
}

// RequestRefundRequest initiates refund tracking for PAID_UNCONFIRMED bookings (s54 -> s58).
type RequestRefundRequest struct {
	Reason string `json:"reason"`
}

// RefundView exposes s58 refund status separately from booking cancellation.
type RefundView struct {
	RefundID      string     `json:"refund_id"`
	BookingID     string     `json:"booking_id"`
	ReferenceCode string     `json:"reference_code"`
	AmountMinor   int64      `json:"amount_minor"`
	Currency      string     `json:"currency"`
	Status        string     `json:"status"` // PENDING, PROCESSING, VERIFIED, FAILED
	Note          string     `json:"note,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	VerifiedAt    *time.Time `json:"verified_at,omitempty"`
}

// WebhookResultResponse is returned to Stripe webhooks.
type WebhookResultResponse struct {
	EventType string `json:"event_type"`
	Result    string `json:"result"`
}

// --- Flow 16 DTOs ---

// SharePacketRequest specifies which server-side source scopes to snapshot for the assigned doctor (s59 / POP19).
type SharePacketRequest struct {
	Scopes []string `json:"scopes"`
}

// PacketResponse exposes active packet status and snapshot for s59 & DOC05.
type PacketResponse struct {
	BookingID string              `json:"booking_id"`
	Shared    bool                `json:"shared"`
	CanRevoke bool                `json:"can_revoke"`
	Packet    *ConsultationPacket `json:"packet,omitempty"`
}

// JoinSessionResponse returns the short-lived LiveKit or Sandbox room token after server Gate checks (s60/s61/DOC06).
type JoinSessionResponse struct {
	BookingID string               `json:"booking_id"`
	RoomName  string               `json:"room_name"`
	Channel   string               `json:"channel"`
	WSURL     string               `json:"ws_url"`
	Token     string               `json:"token"`
	ExpiresAt time.Time            `json:"expires_at"`
	Role      string               `json:"role"`
	Session   *ConsultationSession `json:"session"`
}

// SessionStatusResponse exposes the 3 independent post-session layers on s62 (connection ≠ service ≠ document).
type SessionStatusResponse struct {
	BookingID                string               `json:"booking_id"`
	BookingStatus            string               `json:"booking_status"`
	SessionStatus            string               `json:"session_status"`
	ServiceConfirmed         bool                 `json:"service_confirmed"`
	DocumentStatus           string               `json:"document_status"` // NOT_PUBLISHED, PUBLISHED, AMENDED
	PublishedDocumentVersion int                  `json:"published_document_version"`
	HasActivePacket          bool                 `json:"has_active_packet"`
	Session                  *ConsultationSession `json:"session,omitempty"`
	ServerTime               time.Time            `json:"server_time"`
}

// SaveDocumentDraftRequest creates or updates the single mutable DRAFT for DOC07 (never visible to patient).
type SaveDocumentDraftRequest struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// PublishDocumentRequest publishes a draft or creates an immutable amendment (DOC07 / POP20).
type PublishDocumentRequest struct {
	Title           string `json:"title"`
	Body            string `json:"body"`
	AmendmentReason string `json:"amendment_reason"`
}

// DocumentResponse returns published document + amendments (and mutable draft ONLY for the assigned doctor).
type DocumentResponse struct {
	BookingID  string                 `json:"booking_id"`
	Status     string                 `json:"status"` // NOT_PUBLISHED, DRAFT, PUBLISHED, AMENDED
	Draft      *ConsultationDocument  `json:"draft,omitempty"`
	Published  *ConsultationDocument  `json:"published,omitempty"`
	Amendments []ConsultationDocument `json:"amendments"`
}

// DoctorBookingListResponse wraps DOC03 assigned consultations for the authenticated doctor.
type DoctorBookingListResponse struct {
	DoctorID string        `json:"doctor_id"`
	Items    []BookingView `json:"items"`
}

func toBookingView(b Booking, paymentStatus string, nowUTC time.Time) BookingView {
	if paymentStatus == "" {
		paymentStatus = PaymentUnpaid
	}
	return BookingView{
		BookingID:           b.ID,
		BookingCode:         b.BookingCode,
		DoctorID:            b.DoctorID,
		DoctorName:          b.DoctorName,
		PatientProfileID:    b.PatientProfileID,
		Timezone:            b.DoctorTimezone,
		SlotStartAt:         b.SlotStartAt,
		SlotEndAt:           b.SlotEndAt,
		SlotDurationMinutes: b.SlotDurationMinutes,
		Reason:              b.Reason,
		Status:              EffectiveBookingStatus(b, nowUTC),
		PaymentStatus:       paymentStatus,
		HoldExpiresAt:       b.HoldExpiresAt,
		QuoteAmountMinor:    b.QuoteAmountMinor,
		Currency:            b.Currency,
		CancelCutoffHours:   b.CancelCutoffHours,
		Version:             b.Version,
		CreatedAt:           b.CreatedAt,
		UpdatedAt:           b.UpdatedAt,
		ResolvedAt:          b.ResolvedAt,
	}
}

func toRefundView(tx BookingTransaction, currency string) RefundView {
	return RefundView{
		RefundID:      tx.ID,
		BookingID:     tx.BookingID,
		ReferenceCode: tx.ReferenceCode,
		AmountMinor:   tx.AmountMinor,
		Currency:      currency,
		Status:        tx.Status,
		Note:          tx.Note,
		CreatedAt:     tx.CreatedAt,
		UpdatedAt:     tx.UpdatedAt,
		VerifiedAt:    tx.VerifiedAt,
	}
}
