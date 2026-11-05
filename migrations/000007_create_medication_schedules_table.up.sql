CREATE TABLE IF NOT EXISTS medication_schedules (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL,
    current_version INT NOT NULL DEFAULT 1,
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'STOPPED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_medication_schedules_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_medication_schedules_profile_id ON medication_schedules (profile_id);

CREATE TABLE IF NOT EXISTS schedule_revisions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    schedule_id UUID NOT NULL,
    version INT NOT NULL,
    effective_at TIMESTAMPTZ NOT NULL,
    medication_name VARCHAR(255) NOT NULL,
    instructions TEXT,
    recurrence_type VARCHAR(20) NOT NULL CHECK (recurrence_type IN ('DAILY', 'WEEKDAYS', 'ONE_TIME')),
    recurrence_rule JSONB NOT NULL,
    timezone VARCHAR(50) NOT NULL,
    actor_account_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_schedule_revisions_schedule FOREIGN KEY (schedule_id) REFERENCES medication_schedules (id) ON DELETE CASCADE,
    CONSTRAINT fk_schedule_revisions_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT uq_schedule_revisions_version UNIQUE (schedule_id, version)
);

CREATE INDEX IF NOT EXISTS idx_schedule_revisions_schedule_id ON schedule_revisions (schedule_id);

CREATE TABLE IF NOT EXISTS dose_occurrences (
    id VARCHAR(64) PRIMARY KEY,
    schedule_id UUID NOT NULL,
    schedule_version INT NOT NULL,
    profile_id UUID NOT NULL,
    scheduled_at TIMESTAMPTZ NOT NULL,
    timezone VARCHAR(50) NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'TAKEN', 'SKIPPED')),
    version INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_dose_occurrences_schedule FOREIGN KEY (schedule_id) REFERENCES medication_schedules (id) ON DELETE CASCADE,
    CONSTRAINT fk_dose_occurrences_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_dose_occurrences_profile_time ON dose_occurrences (profile_id, scheduled_at);
CREATE INDEX IF NOT EXISTS idx_dose_occurrences_schedule_id ON dose_occurrences (schedule_id);
