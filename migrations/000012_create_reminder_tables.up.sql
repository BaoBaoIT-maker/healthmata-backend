CREATE TABLE IF NOT EXISTS reminder_preferences (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL,
    profile_id UUID NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    lead_time_minutes INT NOT NULL DEFAULT 10,
    snooze_minutes INT NOT NULL DEFAULT 10,
    quiet_hours_start VARCHAR(5) NULL,
    quiet_hours_end VARCHAR(5) NULL,
    channels JSONB NOT NULL DEFAULT '["LOCAL"]'::jsonb,
    version INT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_reminder_preferences_account FOREIGN KEY (account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_reminder_preferences_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT uq_reminder_preferences_account_profile UNIQUE (account_id, profile_id)
);

CREATE TABLE IF NOT EXISTS device_registrations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL,
    device_id VARCHAR(128) NOT NULL,
    platform VARCHAR(16) NOT NULL CHECK (platform IN ('IOS', 'ANDROID', 'WEB')),
    push_token TEXT NULL,
    locale VARCHAR(10) NOT NULL DEFAULT 'vi',
    timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Ho_Chi_Minh',
    notifications_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    revoked_at TIMESTAMPTZ NULL,
    CONSTRAINT fk_device_registrations_account FOREIGN KEY (account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT uq_device_registrations_account_device UNIQUE (account_id, device_id)
);

CREATE INDEX IF NOT EXISTS idx_reminder_preferences_account_profile ON reminder_preferences (account_id, profile_id);
CREATE INDEX IF NOT EXISTS idx_device_registrations_account_active ON device_registrations (account_id, revoked_at);
