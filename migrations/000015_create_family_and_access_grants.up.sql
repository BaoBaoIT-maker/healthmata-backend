-- Phase 4.1: Flow 05 (2-step invitations), Flow 06 (5-scope access grants), Flow 07 (reduce/revoke/leave + audit revisions).

CREATE TABLE IF NOT EXISTS family_invitations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invite_code VARCHAR(16) NOT NULL,
    profile_id UUID NOT NULL,
    inviter_account_id UUID NULL,
    recipient_name VARCHAR(120) NOT NULL,
    recipient_email VARCHAR(255) NOT NULL CHECK (recipient_email = LOWER(recipient_email)),
    claimed_by_account_id UUID NULL,
    can_view_schedule BOOLEAN NOT NULL DEFAULT FALSE,
    can_view_medicine BOOLEAN NOT NULL DEFAULT FALSE,
    can_view_health BOOLEAN NOT NULL DEFAULT FALSE,
    can_write BOOLEAN NOT NULL DEFAULT FALSE,
    can_edit BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(20) NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'ACCEPTED', 'ACTIVATED', 'DECLINED', 'CANCELED', 'EXPIRED')),
    version INT NOT NULL DEFAULT 1,
    expires_at TIMESTAMPTZ NOT NULL,
    accepted_at TIMESTAMPTZ NULL,
    resolved_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_family_invitations_code UNIQUE (invite_code),
    CONSTRAINT fk_family_invitations_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT fk_family_invitations_inviter FOREIGN KEY (inviter_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_family_invitations_claimed_by FOREIGN KEY (claimed_by_account_id) REFERENCES users (id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_family_invitations_profile_open
    ON family_invitations (profile_id, created_at DESC)
    WHERE status IN ('PENDING', 'ACCEPTED');

CREATE INDEX IF NOT EXISTS idx_family_invitations_email_open
    ON family_invitations (recipient_email, created_at DESC)
    WHERE status IN ('PENDING', 'ACCEPTED');

CREATE TABLE IF NOT EXISTS access_grants (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL,
    owner_account_id UUID NOT NULL,
    grantee_account_id UUID NOT NULL,
    source_invitation_id UUID NULL,
    can_view_schedule BOOLEAN NOT NULL DEFAULT FALSE,
    can_view_medicine BOOLEAN NOT NULL DEFAULT FALSE,
    can_view_health BOOLEAN NOT NULL DEFAULT FALSE,
    can_write BOOLEAN NOT NULL DEFAULT FALSE,
    can_edit BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'REVOKED', 'LEFT')),
    version INT NOT NULL DEFAULT 1,
    activated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    revoked_at TIMESTAMPTZ NULL,
    revoked_by_account_id UUID NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT chk_access_grants_distinct_accounts CHECK (owner_account_id <> grantee_account_id),
    CONSTRAINT fk_access_grants_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT fk_access_grants_owner FOREIGN KEY (owner_account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_access_grants_grantee FOREIGN KEY (grantee_account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT fk_access_grants_source_invite FOREIGN KEY (source_invitation_id) REFERENCES family_invitations (id) ON DELETE SET NULL,
    CONSTRAINT fk_access_grants_revoked_by FOREIGN KEY (revoked_by_account_id) REFERENCES users (id) ON DELETE SET NULL
);

-- Partial covering index for single-roundtrip authz check in pkg/authz.
CREATE UNIQUE INDEX IF NOT EXISTS uq_access_grants_active
    ON access_grants (profile_id, grantee_account_id)
    INCLUDE (can_view_schedule, can_view_medicine, can_view_health, can_write, can_edit, version)
    WHERE status = 'ACTIVE';

CREATE INDEX IF NOT EXISTS idx_access_grants_grantee_active
    ON access_grants (grantee_account_id, activated_at DESC)
    WHERE status = 'ACTIVE';

CREATE INDEX IF NOT EXISTS idx_access_grants_owner_active
    ON access_grants (owner_account_id, activated_at DESC)
    WHERE status = 'ACTIVE';

CREATE TABLE IF NOT EXISTS access_grant_revisions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    grant_id UUID NOT NULL,
    version INT NOT NULL,
    action VARCHAR(20) NOT NULL CHECK (action IN ('ACTIVATED', 'UPDATED', 'REDUCED', 'REVOKED', 'LEFT')),
    actor_account_id UUID NULL,
    previous_scopes JSONB NULL,
    new_scopes JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_access_grant_revisions_version UNIQUE (grant_id, version),
    CONSTRAINT fk_access_grant_revisions_grant FOREIGN KEY (grant_id) REFERENCES access_grants (id) ON DELETE CASCADE,
    CONSTRAINT fk_access_grant_revisions_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_access_grant_revisions_grant
    ON access_grant_revisions (grant_id, version DESC);
