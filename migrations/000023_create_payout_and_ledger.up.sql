-- Phase 8: Flow 18 — Ledger Reconciliation, Verified Doctor Payout Accounts,
-- 3-Role Separation of Duties Payout Workflow & Immutable Ledger Adjustments.
-- Strict 3NF: 3 tables only. Gross/fee/net/currency are derived via JOIN consultation_bookings
-- instead of duplicating columns; payout_snapshot JSONB locks the immutable snapshot at proposal/payout.

CREATE TABLE IF NOT EXISTS doctor_payout_accounts (
    doctor_id              UUID PRIMARY KEY REFERENCES doctors(id) ON DELETE RESTRICT,
    account_holder_name    VARCHAR(120) NOT NULL,
    bank_name              VARCHAR(120) NOT NULL,
    account_last4          CHAR(4) NOT NULL CHECK (account_last4 ~ '^[0-9]{4}$'),
    evidence_ref           VARCHAR(255) NOT NULL DEFAULT '',
    verified_by_account_id UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    verified_at            TIMESTAMPTZ NULL,
    version                INT NOT NULL DEFAULT 1 CHECK (version >= 1),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS consultation_payables (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payable_code           VARCHAR(32) NOT NULL UNIQUE,
    booking_id             UUID NOT NULL UNIQUE REFERENCES consultation_bookings(id) ON DELETE RESTRICT,
    ledger_matched_at      TIMESTAMPTZ NULL,
    matched_by_account_id  UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    is_on_hold             BOOLEAN NOT NULL DEFAULT FALSE,
    hold_reason            TEXT NOT NULL DEFAULT '',
    proposal_status        VARCHAR(16) NOT NULL DEFAULT 'NONE' CHECK (proposal_status IN ('NONE', 'PENDING', 'APPROVED', 'RETURNED', 'REJECTED')),
    proposal_version       INT NOT NULL DEFAULT 0 CHECK (proposal_version >= 0),
    prepared_by_account_id UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    reviewed_by_account_id UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    reviewed_at            TIMESTAMPTZ NULL,
    review_reason          TEXT NOT NULL DEFAULT '',
    payout_status          VARCHAR(16) NOT NULL DEFAULT 'NONE' CHECK (payout_status IN ('NONE', 'PROCESSING', 'PAID', 'FAILED')),
    payout_reference       VARCHAR(64) NULL UNIQUE,
    payout_snapshot        JSONB NULL,
    executed_by_account_id UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    paid_at                TIMESTAMPTZ NULL,
    version                INT NOT NULL DEFAULT 1 CHECK (version >= 1),
    created_at             TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS ledger_adjustments (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    adjustment_code       VARCHAR(32) NOT NULL UNIQUE,
    payable_id            UUID NOT NULL REFERENCES consultation_payables(id) ON DELETE RESTRICT,
    evidence_ref          VARCHAR(255) NOT NULL DEFAULT '',
    amount_minor          BIGINT NOT NULL CHECK (amount_minor <> 0),
    reason                TEXT NOT NULL,
    created_by_account_id UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_consultation_payables_status_updated
    ON consultation_payables (payout_status, proposal_status, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_ledger_adjustments_payable_created
    ON ledger_adjustments (payable_id, created_at ASC);
