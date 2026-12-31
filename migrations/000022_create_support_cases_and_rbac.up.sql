-- Phase 7: Flow 17 — Support Cases, Supplements, Domain Routing, Decisions (with COI checks) & Appeals
-- Strict 3NF: 2 tables only (support_cases + append-only support_case_events with PUBLIC/INTERNAL visibility).
-- Widens users.system_role CHECK to include PRIVACY and CLINICAL (matches HM-FLOW-17 OPS10).

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_system_role_check;
ALTER TABLE users
    ADD CONSTRAINT users_system_role_check
    CHECK (system_role IN (
        'USER',
        'DOCTOR',
        'SUPPORT',
        'PRIVACY',
        'CLINICAL',
        'FINANCE',
        'FINANCE_REVIEWER',
        'FINANCE_EXECUTOR'
    ));

CREATE TABLE IF NOT EXISTS support_cases (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    case_code             VARCHAR(24) NOT NULL UNIQUE,
    reporter_account_id   UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    reporter_role         VARCHAR(16) NOT NULL CHECK (reporter_role IN ('OWNER', 'CAREGIVER', 'DOCTOR')),
    category              VARCHAR(24) NOT NULL CHECK (category IN ('TECHNICAL', 'PAYMENT', 'CLINICAL', 'PRIVACY')),
    reference_code        VARCHAR(64) NOT NULL DEFAULT '',
    booking_id            UUID NULL REFERENCES consultation_bookings(id) ON DELETE SET NULL,
    description           TEXT NOT NULL,
    attachment_name       VARCHAR(255) NOT NULL DEFAULT '',
    assigned_team         VARCHAR(24) NOT NULL DEFAULT '' CHECK (assigned_team IN ('', 'TECHNICAL', 'PAYMENT', 'CLINICAL', 'PRIVACY')),
    assigned_staff_id     UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    status                VARCHAR(24) NOT NULL DEFAULT 'RECEIVED' CHECK (status IN ('RECEIVED', 'IN_REVIEW', 'DECIDED', 'APPEALED', 'CLOSED')),
    decision_text         TEXT NOT NULL DEFAULT '',
    decision_action       VARCHAR(24) NOT NULL DEFAULT 'NONE' CHECK (decision_action IN ('NONE', 'EXPLAIN', 'REFUND', 'AMEND', 'HOLD')),
    decided_by_account_id UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    decided_at            TIMESTAMPTZ NULL,
    version               INT NOT NULL DEFAULT 1 CHECK (version >= 1),
    created_at            TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS support_case_events (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    case_id           UUID NOT NULL REFERENCES support_cases(id) ON DELETE CASCADE,
    actor_account_id  UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    event_type        VARCHAR(24) NOT NULL CHECK (event_type IN ('SUBMITTED', 'SUPPLEMENT', 'ROUTED', 'DECIDED', 'APPEALED', 'CLOSED')),
    visibility        VARCHAR(16) NOT NULL DEFAULT 'PUBLIC' CHECK (visibility IN ('PUBLIC', 'INTERNAL')),
    decision_version  INT NULL,
    content           TEXT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_support_cases_reporter_created
    ON support_cases (reporter_account_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_support_cases_queue
    ON support_cases (assigned_team, status, updated_at DESC);

CREATE INDEX IF NOT EXISTS idx_support_case_events_case_created
    ON support_case_events (case_id, created_at ASC);
