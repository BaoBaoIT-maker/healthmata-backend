-- Phase 4.2b: Flow 10 (Privacy Raw Data Export Jobs & Account Deletion Requests).
-- Strict 3NF & i18n:
--   - privacy_export_jobs derives owner account_id from profiles.owner_account_id (no redundant account_id).
--   - locale column drives localized manifest.notes on download.
--   - atomic columns for scope/date/counts and 3 atomic store statuses (no redundant manifest JSONB).

CREATE TABLE IF NOT EXISTS privacy_export_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL,
    scope VARCHAR(20) NOT NULL CHECK (scope IN ('ALL', 'MEDICATION', 'HEALTH')),
    format VARCHAR(10) NOT NULL DEFAULT 'JSON' CHECK (format IN ('JSON')),
    locale VARCHAR(10) NOT NULL DEFAULT 'vi',
    from_date DATE NOT NULL,
    to_date DATE NOT NULL CHECK (to_date >= from_date),
    timezone VARCHAR(64) NOT NULL,
    cutoff_at TIMESTAMPTZ NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'QUEUED'
        CHECK (status IN ('QUEUED', 'PROCESSING', 'READY', 'FAILED', 'EXPIRED', 'REVOKED')),
    medication_count INT NOT NULL DEFAULT 0,
    dose_event_count INT NOT NULL DEFAULT 0,
    health_record_count INT NOT NULL DEFAULT 0,
    artifact_payload JSONB NULL,
    artifact_sha256 VARCHAR(64) NOT NULL DEFAULT '',
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMPTZ NULL,
    CONSTRAINT fk_privacy_export_jobs_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_privacy_export_jobs_profile_created
    ON privacy_export_jobs (profile_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_privacy_export_jobs_profile_open
    ON privacy_export_jobs (profile_id)
    WHERE status IN ('QUEUED', 'PROCESSING');

CREATE TABLE IF NOT EXISTS privacy_deletion_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NULL,
    tracking_code VARCHAR(20) NOT NULL,
    tracking_token_hash VARCHAR(64) NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'RECEIVED'
        CHECK (status IN ('RECEIVED', 'PROCESSING', 'COMPLETED', 'FAILED')),
    store_account_status VARCHAR(20) NOT NULL DEFAULT 'PENDING'
        CHECK (store_account_status IN ('PENDING', 'PROCESSED', 'FAILED')),
    store_health_status VARCHAR(20) NOT NULL DEFAULT 'PENDING'
        CHECK (store_health_status IN ('PENDING', 'PROCESSED', 'FAILED')),
    store_files_status VARCHAR(20) NOT NULL DEFAULT 'PENDING'
        CHECK (store_files_status IN ('PENDING', 'PROCESSED', 'FAILED')),
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    requested_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMPTZ NULL,
    CONSTRAINT uq_privacy_deletion_tracking_code UNIQUE (tracking_code),
    CONSTRAINT fk_privacy_deletion_requests_account FOREIGN KEY (account_id) REFERENCES users (id) ON DELETE SET NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_privacy_deletion_active
    ON privacy_deletion_requests (account_id)
    WHERE account_id IS NOT NULL AND status IN ('RECEIVED', 'PROCESSING');
