-- Phase 4.2a: Flow 11 (Care Tasks, 2-way Handoffs, Timeline Events, Coordination Reminder Preferences).
-- Strict 3NF & i18n:
--   - care_tasks derives owner_account_id & timezone from profiles (no redundant creator_account_id / timezone).
--   - single resolved_at column covers terminal states COMPLETED / CANCELED.
--   - care_task_events stores canonical event_type & actor/target UUIDs only (localized dynamically by locale).

CREATE TABLE IF NOT EXISTS care_tasks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL,
    invited_assignee_account_id UUID NULL,
    current_assignee_account_id UUID NULL,
    title VARCHAR(160) NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    due_at TIMESTAMPTZ NOT NULL,
    status VARCHAR(24) NOT NULL DEFAULT 'PENDING_ACCEPTANCE'
        CHECK (status IN ('PENDING_ACCEPTANCE', 'ASSIGNED', 'NEEDS_REASSIGNMENT', 'COMPLETED', 'CANCELED')),
    version INT NOT NULL DEFAULT 1,
    resolved_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_care_tasks_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT fk_care_tasks_invited FOREIGN KEY (invited_assignee_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_care_tasks_current FOREIGN KEY (current_assignee_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT chk_care_tasks_pending_state CHECK (
        status <> 'PENDING_ACCEPTANCE' OR (invited_assignee_account_id IS NOT NULL AND current_assignee_account_id IS NULL)
    ),
    CONSTRAINT chk_care_tasks_assigned_state CHECK (
        status <> 'ASSIGNED' OR current_assignee_account_id IS NOT NULL
    ),
    CONSTRAINT chk_care_tasks_reassign_state CHECK (
        status <> 'NEEDS_REASSIGNMENT' OR (invited_assignee_account_id IS NULL AND current_assignee_account_id IS NULL)
    ),
    CONSTRAINT chk_care_tasks_terminal_state CHECK (
        status NOT IN ('COMPLETED', 'CANCELED') OR resolved_at IS NOT NULL
    )
);

CREATE INDEX IF NOT EXISTS idx_care_tasks_profile_status_due
    ON care_tasks (profile_id, status, due_at ASC);

CREATE INDEX IF NOT EXISTS idx_care_tasks_current_assignee
    ON care_tasks (current_assignee_account_id, due_at ASC)
    WHERE current_assignee_account_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_care_tasks_invited_assignee
    ON care_tasks (invited_assignee_account_id, due_at ASC)
    WHERE status = 'PENDING_ACCEPTANCE';

CREATE TABLE IF NOT EXISTS care_task_handoffs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id UUID NOT NULL,
    task_version_at_request INT NOT NULL,
    from_account_id UUID NULL,
    to_account_id UUID NULL,
    note TEXT NOT NULL DEFAULT '',
    status VARCHAR(20) NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'ACCEPTED', 'DECLINED', 'CANCELED', 'INVALIDATED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    resolved_at TIMESTAMPTZ NULL,
    CONSTRAINT fk_care_task_handoffs_task FOREIGN KEY (task_id) REFERENCES care_tasks (id) ON DELETE CASCADE,
    CONSTRAINT fk_care_task_handoffs_from FOREIGN KEY (from_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_care_task_handoffs_to FOREIGN KEY (to_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT chk_care_task_handoffs_distinct CHECK (
        from_account_id IS NULL OR to_account_id IS NULL OR from_account_id <> to_account_id
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_care_task_handoffs_pending
    ON care_task_handoffs (task_id)
    WHERE status = 'PENDING';

CREATE TABLE IF NOT EXISTS care_task_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id UUID NOT NULL,
    event_type VARCHAR(40) NOT NULL,
    actor_account_id UUID NULL,
    target_account_id UUID NULL,
    task_version INT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_care_task_events_task FOREIGN KEY (task_id) REFERENCES care_tasks (id) ON DELETE CASCADE,
    CONSTRAINT fk_care_task_events_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_care_task_events_target FOREIGN KEY (target_account_id) REFERENCES users (id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_care_task_events_task_created
    ON care_task_events (task_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS care_task_reminder_preferences (
    account_id UUID PRIMARY KEY,
    invite_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    due_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    handoff_enabled BOOLEAN NOT NULL DEFAULT TRUE,
    quiet_hours_start VARCHAR(5) NULL,
    quiet_hours_end VARCHAR(5) NULL,
    version INT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_care_task_reminder_prefs_account FOREIGN KEY (account_id) REFERENCES users (id) ON DELETE CASCADE
);
