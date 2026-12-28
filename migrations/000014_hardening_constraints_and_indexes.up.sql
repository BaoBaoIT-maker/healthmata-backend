-- Phase 4.0 Hardening: protect owner medical records on caregiver deletion,
-- add profile_id to operations for post-revocation authz checks, add composite FK
-- and date-order constraints, add missing FK/hot-path indexes, and drop redundant indexes.

-- 1. Preserve owner medical/audit records if a caregiver account is deleted (ON DELETE SET NULL).
--    Keep operations.actor_account_id NOT NULL ON DELETE CASCADE because it is part of pk_operations.
ALTER TABLE schedule_revisions ALTER COLUMN actor_account_id DROP NOT NULL;
ALTER TABLE schedule_revisions DROP CONSTRAINT IF EXISTS fk_schedule_revisions_actor;
ALTER TABLE schedule_revisions
    ADD CONSTRAINT fk_schedule_revisions_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE dose_events ALTER COLUMN actor_account_id DROP NOT NULL;
ALTER TABLE dose_events DROP CONSTRAINT IF EXISTS fk_dose_events_actor;
ALTER TABLE dose_events
    ADD CONSTRAINT fk_dose_events_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE health_checkin_sessions ALTER COLUMN actor_account_id DROP NOT NULL;
ALTER TABLE health_checkin_sessions DROP CONSTRAINT IF EXISTS fk_health_checkin_sessions_actor;
ALTER TABLE health_checkin_sessions
    ADD CONSTRAINT fk_health_checkin_sessions_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE health_records ALTER COLUMN actor_account_id DROP NOT NULL;
ALTER TABLE health_records DROP CONSTRAINT IF EXISTS fk_health_records_actor;
ALTER TABLE health_records
    ADD CONSTRAINT fk_health_records_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE health_record_revisions ALTER COLUMN actor_account_id DROP NOT NULL;
ALTER TABLE health_record_revisions DROP CONSTRAINT IF EXISTS fk_health_record_revisions_actor;
ALTER TABLE health_record_revisions
    ADD CONSTRAINT fk_health_record_revisions_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE report_jobs ALTER COLUMN actor_account_id DROP NOT NULL;
ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS fk_report_jobs_actor;
ALTER TABLE report_jobs
    ADD CONSTRAINT fk_report_jobs_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL;

-- 2. Track target profile_id on operations for post-revocation authz checks (QA-02A).
ALTER TABLE operations
    ADD COLUMN IF NOT EXISTS profile_id UUID NULL REFERENCES profiles (id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_operations_profile_id
    ON operations (profile_id)
    WHERE profile_id IS NOT NULL;

-- 3. Composite FK & data integrity constraints.
DO $$
BEGIN
    ALTER TABLE dose_occurrences
        ADD CONSTRAINT fk_dose_occurrences_schedule_revision
        FOREIGN KEY (schedule_id, schedule_version)
        REFERENCES schedule_revisions (schedule_id, version)
        ON DELETE RESTRICT;
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

DO $$
BEGIN
    ALTER TABLE report_jobs
        ADD CONSTRAINT chk_report_jobs_date_order
        CHECK (to_date >= from_date);
EXCEPTION WHEN duplicate_object THEN NULL;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS uq_users_email_lower
    ON users (LOWER(email))
    WHERE email IS NOT NULL;

-- 4. Add missing FK and hot-path composite/partial indexes.
CREATE INDEX IF NOT EXISTS idx_user_sessions_user_id ON user_sessions (user_id);
CREATE INDEX IF NOT EXISTS idx_user_sessions_refresh_token_id ON user_sessions (refresh_token_id);
CREATE INDEX IF NOT EXISTS idx_otp_requests_identifier_purpose_created
    ON otp_requests (identifier, purpose, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_dose_events_occurrence_recorded_id
    ON dose_events (occurrence_id, recorded_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_health_records_checkin_session_id
    ON health_records (checkin_session_id)
    WHERE checkin_session_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_health_records_profile_active_recorded
    ON health_records (profile_id, recorded_for_at DESC, id DESC)
    WHERE is_deleted = FALSE;

-- 5. Drop redundant/duplicate B-Tree indexes (100% shadowed by PK/UNIQUE or superseded).
DROP INDEX IF EXISTS idx_users_email;
DROP INDEX IF EXISTS idx_users_phone;
DROP INDEX IF EXISTS idx_operations_actor_id;
DROP INDEX IF EXISTS idx_reminder_preferences_account_profile;
DROP INDEX IF EXISTS idx_schedule_revisions_schedule_id;
DROP INDEX IF EXISTS idx_dose_events_occurrence_recorded;
