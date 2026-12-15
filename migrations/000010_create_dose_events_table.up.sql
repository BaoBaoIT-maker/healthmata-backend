CREATE TABLE IF NOT EXISTS dose_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    occurrence_id VARCHAR(64) NOT NULL,
    profile_id UUID NOT NULL,
    operation_id VARCHAR(64) NOT NULL,
    actor_account_id UUID NOT NULL,
    event_type VARCHAR(20) NOT NULL CHECK (event_type IN ('CONFIRM_TAKEN', 'SKIP', 'AMEND', 'UNCONFIRM')),
    reported_taken_at TIMESTAMPTZ,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    target_event_id UUID,
    note VARCHAR(255),
    CONSTRAINT fk_dose_events_occurrence FOREIGN KEY (occurrence_id) REFERENCES dose_occurrences (id) ON DELETE CASCADE,
    CONSTRAINT fk_dose_events_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT fk_dose_events_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_dose_events_target FOREIGN KEY (target_event_id) REFERENCES dose_events (id)
);

CREATE INDEX IF NOT EXISTS idx_dose_events_occurrence_recorded ON dose_events (occurrence_id, recorded_at DESC);
CREATE INDEX IF NOT EXISTS idx_dose_events_profile_recorded ON dose_events (profile_id, recorded_at DESC, id DESC);
