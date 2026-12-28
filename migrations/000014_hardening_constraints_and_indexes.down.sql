-- Reverse Phase 4.0 Hardening migration.

-- 1. Re-create previously dropped indexes.
CREATE INDEX IF NOT EXISTS idx_dose_events_occurrence_recorded ON dose_events (occurrence_id, recorded_at DESC);
CREATE INDEX IF NOT EXISTS idx_schedule_revisions_schedule_id ON schedule_revisions (schedule_id);
CREATE INDEX IF NOT EXISTS idx_reminder_preferences_account_profile ON reminder_preferences (account_id, profile_id);
CREATE INDEX IF NOT EXISTS idx_operations_actor_id ON operations (actor_account_id, id);
CREATE INDEX IF NOT EXISTS idx_users_phone ON users (phone);
CREATE INDEX IF NOT EXISTS idx_users_email ON users (email);

-- 2. Drop newly added indexes.
DROP INDEX IF EXISTS idx_health_records_profile_active_recorded;
DROP INDEX IF EXISTS idx_health_records_checkin_session_id;
DROP INDEX IF EXISTS idx_dose_events_occurrence_recorded_id;
DROP INDEX IF EXISTS idx_otp_requests_identifier_purpose_created;
DROP INDEX IF EXISTS idx_user_sessions_refresh_token_id;
DROP INDEX IF EXISTS idx_user_sessions_user_id;
DROP INDEX IF EXISTS uq_users_email_lower;

-- 3. Drop added integrity constraints.
ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS chk_report_jobs_date_order;
ALTER TABLE dose_occurrences DROP CONSTRAINT IF EXISTS fk_dose_occurrences_schedule_revision;

-- 4. Drop operations.profile_id and its index.
DROP INDEX IF EXISTS idx_operations_profile_id;
ALTER TABLE operations DROP COLUMN IF EXISTS profile_id;

-- 5. Restore ON DELETE CASCADE on actor_account_id FKs.
ALTER TABLE report_jobs DROP CONSTRAINT IF EXISTS fk_report_jobs_actor;
ALTER TABLE report_jobs
    ADD CONSTRAINT fk_report_jobs_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE;

ALTER TABLE health_record_revisions DROP CONSTRAINT IF EXISTS fk_health_record_revisions_actor;
ALTER TABLE health_record_revisions
    ADD CONSTRAINT fk_health_record_revisions_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE;

ALTER TABLE health_records DROP CONSTRAINT IF EXISTS fk_health_records_actor;
ALTER TABLE health_records
    ADD CONSTRAINT fk_health_records_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE;

ALTER TABLE health_checkin_sessions DROP CONSTRAINT IF EXISTS fk_health_checkin_sessions_actor;
ALTER TABLE health_checkin_sessions
    ADD CONSTRAINT fk_health_checkin_sessions_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE;

ALTER TABLE dose_events DROP CONSTRAINT IF EXISTS fk_dose_events_actor;
ALTER TABLE dose_events
    ADD CONSTRAINT fk_dose_events_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE;

ALTER TABLE schedule_revisions DROP CONSTRAINT IF EXISTS fk_schedule_revisions_actor;
ALTER TABLE schedule_revisions
    ADD CONSTRAINT fk_schedule_revisions_actor
    FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE;
