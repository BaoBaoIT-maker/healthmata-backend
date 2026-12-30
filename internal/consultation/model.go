package consultation

import "time"

const (
	DoctorStatusPendingReview = "PENDING_REVIEW"
	DoctorStatusActive        = "ACTIVE"
	DoctorStatusSuspended     = "SUSPENDED"

	StatusHeld            = "HELD"
	StatusHoldExpired     = "HOLD_EXPIRED"
	StatusPaidUnconfirmed = "PAID_UNCONFIRMED"
	StatusConfirmed       = "CONFIRMED"
	StatusCanceled        = "CANCELED"
	StatusCompleted       = "COMPLETED"

	TxKindCharge = "CHARGE"
	TxKindRefund = "REFUND"

	TxStatusPending    = "PENDING"
	TxStatusProcessing = "PROCESSING"
	TxStatusVerified   = "VERIFIED"
	TxStatusFailed     = "FAILED"

	ActionTypeSandbox            = "SANDBOX"
	ActionTypeStripePaymentSheet = "STRIPE_PAYMENT_SHEET"

	SandboxPayConfirmed       = "CONFIRMED"
	SandboxPayLateAfterExpiry = "LATE_AFTER_EXPIRY"

	PaymentUnpaid   = "UNPAID"
	PaymentPending  = "PENDING"
	PaymentVerified = "VERIFIED"

	OperationScopeConsultation = "CONSULTATION"
	OpStatusSucceeded          = "SUCCEEDED"
	CommandCreateHold          = "CREATE_BOOKING_HOLD"
	CommandRescheduleBooking   = "RESCHEDULE_BOOKING"
	CommandCancelBooking       = "CANCEL_BOOKING"

	StripeEventPaymentIntentSucceeded = "payment_intent.succeeded"
	StripeEventChargeRefunded         = "charge.refunded"
	StripeEventRefundUpdated          = "refund.updated"
	WebhookResultProcessed            = "PROCESSED"
	WebhookResultIgnored              = "IGNORED"

	CancelReasonAccountDeleted = "ACCOUNT_DELETED"

	ContextKeyUserID     = "userID"
	HeaderIdempotencyKey = "Idempotency-Key"
	HeaderStripeSig      = "Stripe-Signature"
)

// Doctor represents a published practitioner row in doctors.
type Doctor struct {
	ID                   string            `json:"doctor_id"`
	AccountID            *string           `json:"-"`
	FullName             string            `json:"full_name"`
	SpecialtyI18n        map[string]string `json:"-"`
	BioI18n              map[string]string `json:"-"`
	ExperienceYears      int               `json:"experience_years"`
	Languages            []string          `json:"languages"`
	Timezone             string            `json:"timezone"`
	SlotDurationMinutes  int               `json:"slot_duration_minutes"`
	DailySlots           []string          `json:"-"`
	ConsultationFeeMinor int64             `json:"consultation_fee_minor"`
	PlatformFeeMinor     int64             `json:"platform_fee_minor"`
	Currency             string            `json:"currency"`
	Status               string            `json:"status"`
	Version              int               `json:"version"`
	UpdatedAt            time.Time         `json:"updated_at"`
}

// Booking represents a row in consultation_bookings joined with doctor metadata.
type Booking struct {
	ID                  string     `json:"booking_id"`
	BookingCode         string     `json:"booking_code"`
	DoctorID            string     `json:"doctor_id"`
	DoctorName          string     `json:"doctor_name"`
	DoctorTimezone      string     `json:"timezone"`
	SlotDurationMinutes int        `json:"slot_duration_minutes"`
	PatientProfileID    *string    `json:"patient_profile_id,omitempty"`
	PatientOwnerID      *string    `json:"-"`
	BookerAccountID     *string    `json:"booker_account_id,omitempty"`
	SlotStartAt         time.Time  `json:"slot_start_at"`
	SlotEndAt           time.Time  `json:"slot_end_at"`
	Reason              string     `json:"reason"`
	Status              string     `json:"status"`
	HoldExpiresAt       time.Time  `json:"hold_expires_at"`
	QuoteAmountMinor    int64      `json:"quote_amount_minor"`
	PlatformFeeMinor    int64      `json:"platform_fee_minor"`
	Currency            string     `json:"currency"`
	CancelCutoffHours   int        `json:"cancel_cutoff_hours"`
	ResolvedAt          *time.Time `json:"resolved_at,omitempty"`
	CanceledByAccountID *string    `json:"canceled_by_account_id,omitempty"`
	CancelReason        string     `json:"cancel_reason,omitempty"`
	Version             int        `json:"version"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// BookingTransaction represents a unified CHARGE or REFUND row in booking_transactions (strict 3NF).
type BookingTransaction struct {
	ID             string     `json:"transaction_id"`
	BookingID      string     `json:"booking_id"`
	ActorAccountID *string    `json:"actor_account_id,omitempty"`
	Kind           string     `json:"kind"`
	ReferenceCode  string     `json:"reference_code"`
	ExternalTxID   *string    `json:"external_tx_id,omitempty"`
	AmountMinor    int64      `json:"amount_minor"`
	Status         string     `json:"status"`
	Note           string     `json:"note,omitempty"`
	VerifiedAt     *time.Time `json:"verified_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// EffectiveBookingStatus computes time-aware hold expiration without any background cron.
func EffectiveBookingStatus(b Booking, nowUTC time.Time) string {
	if b.Status == StatusHeld && !nowUTC.Before(b.HoldExpiresAt) {
		return StatusHoldExpired
	}
	return b.Status
}

// CanModifyWithinCutoff checks server-side whether slot_start_at - nowUTC >= cancel_cutoff_hours.
func CanModifyWithinCutoff(b Booking, nowUTC time.Time) bool {
	if b.Status != StatusConfirmed {
		return false
	}
	cutoff := b.SlotStartAt.Add(-time.Duration(b.CancelCutoffHours) * time.Hour)
	return !nowUTC.After(cutoff)
}
