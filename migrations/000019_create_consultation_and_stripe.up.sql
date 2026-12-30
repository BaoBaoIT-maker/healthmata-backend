-- Phase 5.2: Flow 14 & Flow 15 (Consultation Doctors, Bookings, Holds, Reschedule, Cancel, Unified Transactions)
-- and widen billing_subscriptions.channel to support STRIPE (unified global Credit/Debit Card gateway).
-- Strict 3NF:
--   - 3 tables only: doctors, consultation_bookings, booking_transactions.
--   - No is_sandbox, no psp_channel, no fake rating, no redundant timezone/payer_account_id/currency columns.

ALTER TABLE billing_subscriptions DROP CONSTRAINT IF EXISTS billing_subscriptions_channel_check;
ALTER TABLE billing_subscriptions
    ADD CONSTRAINT billing_subscriptions_channel_check
    CHECK (channel IN ('STRIPE', 'APPLE_APP_STORE', 'GOOGLE_PLAY', 'SANDBOX_SIMULATOR'));

CREATE TABLE IF NOT EXISTS doctors (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NULL UNIQUE,
    full_name VARCHAR(160) NOT NULL,
    specialty_i18n JSONB NOT NULL,
    bio_i18n JSONB NOT NULL,
    experience_years INT NOT NULL CHECK (experience_years >= 0),
    languages JSONB NOT NULL DEFAULT '["vi","en"]'::jsonb,
    timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Ho_Chi_Minh',
    slot_duration_minutes INT NOT NULL DEFAULT 30 CHECK (slot_duration_minutes > 0),
    daily_slots JSONB NOT NULL DEFAULT '["09:00","14:30","16:00"]'::jsonb,
    consultation_fee_minor BIGINT NOT NULL CHECK (consultation_fee_minor > 0),
    platform_fee_minor BIGINT NOT NULL DEFAULT 0 CHECK (platform_fee_minor >= 0 AND platform_fee_minor < consultation_fee_minor),
    currency VARCHAR(3) NOT NULL DEFAULT 'VND',
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('PENDING_REVIEW', 'ACTIVE', 'SUSPENDED')),
    version INT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_doctors_account FOREIGN KEY (account_id) REFERENCES users (id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS consultation_bookings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_code VARCHAR(24) NOT NULL,
    doctor_id UUID NOT NULL,
    patient_profile_id UUID NULL,
    booker_account_id UUID NULL,
    slot_start_at TIMESTAMPTZ NOT NULL,
    slot_end_at TIMESTAMPTZ NOT NULL,
    reason VARCHAR(500) NOT NULL DEFAULT '',
    status VARCHAR(24) NOT NULL CHECK (status IN (
        'HELD',
        'HOLD_EXPIRED',
        'PAID_UNCONFIRMED',
        'CONFIRMED',
        'CANCELED',
        'COMPLETED'
    )),
    hold_expires_at TIMESTAMPTZ NOT NULL,
    quote_amount_minor BIGINT NOT NULL CHECK (quote_amount_minor > 0),
    platform_fee_minor BIGINT NOT NULL DEFAULT 0 CHECK (platform_fee_minor >= 0),
    currency VARCHAR(3) NOT NULL,
    cancel_cutoff_hours INT NOT NULL DEFAULT 2 CHECK (cancel_cutoff_hours >= 0),
    resolved_at TIMESTAMPTZ NULL,
    canceled_by_account_id UUID NULL,
    cancel_reason VARCHAR(255) NOT NULL DEFAULT '',
    version INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_consultation_bookings_code UNIQUE (booking_code),
    CONSTRAINT fk_consultation_bookings_doctor FOREIGN KEY (doctor_id) REFERENCES doctors (id) ON DELETE RESTRICT,
    CONSTRAINT fk_consultation_bookings_profile FOREIGN KEY (patient_profile_id) REFERENCES profiles (id) ON DELETE SET NULL,
    CONSTRAINT fk_consultation_bookings_booker FOREIGN KEY (booker_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_consultation_bookings_canceled_by FOREIGN KEY (canceled_by_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT chk_consultation_bookings_slot CHECK (slot_end_at > slot_start_at)
);

-- Enforce zero double-booking at the database level (lazy-expire stale HELD rows inside transaction).
CREATE UNIQUE INDEX IF NOT EXISTS uq_consultation_bookings_doctor_slot_active
    ON consultation_bookings (doctor_id, slot_start_at)
    WHERE status IN ('HELD', 'CONFIRMED');

CREATE INDEX IF NOT EXISTS idx_consultation_bookings_booker_created
    ON consultation_bookings (booker_account_id, created_at DESC)
    WHERE booker_account_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_consultation_bookings_doctor_start
    ON consultation_bookings (doctor_id, slot_start_at ASC);

CREATE TABLE IF NOT EXISTS booking_transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id UUID NOT NULL,
    actor_account_id UUID NULL,
    kind VARCHAR(16) NOT NULL CHECK (kind IN ('CHARGE', 'REFUND')),
    reference_code VARCHAR(64) NOT NULL,
    external_tx_id VARCHAR(128) NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    status VARCHAR(20) NOT NULL CHECK (status IN ('PENDING', 'PROCESSING', 'VERIFIED', 'FAILED')),
    note VARCHAR(255) NOT NULL DEFAULT '',
    verified_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_booking_transactions_reference UNIQUE (reference_code),
    CONSTRAINT fk_booking_transactions_booking FOREIGN KEY (booking_id) REFERENCES consultation_bookings (id) ON DELETE RESTRICT,
    CONSTRAINT fk_booking_transactions_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_booking_transactions_verified_charge
    ON booking_transactions (booking_id)
    WHERE kind = 'CHARGE' AND status = 'VERIFIED';

CREATE UNIQUE INDEX IF NOT EXISTS uq_booking_transactions_active_refund
    ON booking_transactions (booking_id)
    WHERE kind = 'REFUND' AND status IN ('PENDING', 'PROCESSING', 'VERIFIED');

CREATE INDEX IF NOT EXISTS idx_booking_transactions_booking_kind
    ON booking_transactions (booking_id, kind, created_at DESC);

-- Seed 3 prototype doctors (no fake rating stats).
INSERT INTO doctors (
    id, full_name, specialty_i18n, bio_i18n, experience_years, languages,
    timezone, slot_duration_minutes, daily_slots, consultation_fee_minor, platform_fee_minor, currency, status
) VALUES
(
    'd0000000-0000-4000-8000-000000000001'::uuid,
    'BS. Cindy Hoa',
    '{"vi":"Nội tổng quát","en":"Internal Medicine"}'::jsonb,
    '{"vi":"Hỗ trợ trao đổi về các vấn đề sức khỏe thông thường và hướng dẫn chăm sóc phù hợp trong phạm vi chuyên môn.","en":"Supports consultations on general health concerns and appropriate care guidance within clinical scope."}'::jsonb,
    15,
    '["vi","en"]'::jsonb,
    'Asia/Ho_Chi_Minh',
    30,
    '["09:00","14:30","16:00"]'::jsonb,
    240000,
    40000,
    'VND',
    'ACTIVE'
),
(
    'd0000000-0000-4000-8000-000000000002'::uuid,
    'BS. Laura Kim',
    '{"vi":"Chăm sóc ban đầu","en":"Primary Care"}'::jsonb,
    '{"vi":"Đồng hành theo dõi sức khỏe hằng ngày, giải đáp chỉ số đo và chuẩn bị câu hỏi thăm khám.","en":"Guides daily health tracking, reviews logged measurements, and helps prepare for in-person visits."}'::jsonb,
    9,
    '["vi","en"]'::jsonb,
    'Asia/Ho_Chi_Minh',
    30,
    '["09:00","14:30","16:00"]'::jsonb,
    240000,
    40000,
    'VND',
    'ACTIVE'
),
(
    'd0000000-0000-4000-8000-000000000003'::uuid,
    'BS. Chris Tan',
    '{"vi":"Y học gia đình","en":"Family Medicine"}'::jsonb,
    '{"vi":"Tư vấn chăm sóc sức khỏe cho cả gia đình, hỗ trợ phối hợp lịch thuốc và theo dõi dài hạn.","en":"Provides family health consultations supporting medication coordination and long-term follow-up."}'::jsonb,
    12,
    '["vi","en"]'::jsonb,
    'Asia/Ho_Chi_Minh',
    30,
    '["09:00","14:30","16:00"]'::jsonb,
    240000,
    40000,
    'VND',
    'ACTIVE'
)
ON CONFLICT (id) DO NOTHING;
