-- Flow 16: Consultation Preparation Packets, Live Sessions & Post-Consultation Documents (strict 3NF)
-- Zero transitive dependencies: doctor_id is derived via booking_id -> consultation_bookings.doctor_id.
-- Zero JWT tokens persisted in DB: join tokens are minted on-the-fly with short TTL at the server gate.

CREATE TABLE IF NOT EXISTS consultation_packets (
    id                    UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id            UUID NOT NULL REFERENCES consultation_bookings(id) ON DELETE CASCADE,
    shared_by_account_id  UUID REFERENCES users(id) ON DELETE SET NULL,
    version               INTEGER NOT NULL CHECK (version >= 1),
    scopes                JSONB NOT NULL CHECK (jsonb_typeof(scopes) = 'array'),
    snapshot_data         JSONB NOT NULL DEFAULT '{}'::jsonb,
    status                VARCHAR(16) NOT NULL CHECK (status IN ('ACTIVE', 'REVOKED')),
    expires_at            TIMESTAMPTZ NOT NULL,
    revoked_at            TIMESTAMPTZ,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- At most one ACTIVE packet per booking; re-sharing revokes prior active packet and increments version.
CREATE UNIQUE INDEX IF NOT EXISTS uq_consultation_packets_booking_active
    ON consultation_packets (booking_id)
    WHERE status = 'ACTIVE';

CREATE UNIQUE INDEX IF NOT EXISTS uq_consultation_packets_booking_version
    ON consultation_packets (booking_id, version);

CREATE TABLE IF NOT EXISTS consultation_sessions (
    id                               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id                       UUID NOT NULL UNIQUE REFERENCES consultation_bookings(id) ON DELETE CASCADE,
    channel                          VARCHAR(16) NOT NULL CHECK (channel IN ('SANDBOX', 'LIVEKIT')),
    room_name                        VARCHAR(96) NOT NULL UNIQUE,
    status                           VARCHAR(16) NOT NULL DEFAULT 'WAITING' CHECK (status IN ('WAITING', 'CONNECTED', 'ENDED')),
    patient_joined_at                TIMESTAMPTZ,
    doctor_joined_at                 TIMESTAMPTZ,
    ended_at                         TIMESTAMPTZ,
    ended_by_account_id              UUID REFERENCES users(id) ON DELETE SET NULL,
    service_confirmed_at             TIMESTAMPTZ,
    service_confirmed_by_account_id  UUID REFERENCES users(id) ON DELETE SET NULL,
    version                          INTEGER NOT NULL DEFAULT 1 CHECK (version >= 1),
    created_at                       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS consultation_documents (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    booking_id         UUID NOT NULL REFERENCES consultation_bookings(id) ON DELETE CASCADE,
    author_account_id  UUID REFERENCES users(id) ON DELETE SET NULL,
    status             VARCHAR(16) NOT NULL CHECK (status IN ('DRAFT', 'PUBLISHED')),
    version            INTEGER CHECK ((status = 'DRAFT' AND version IS NULL) OR (status = 'PUBLISHED' AND version >= 1)),
    title              VARCHAR(200) NOT NULL,
    body               TEXT NOT NULL,
    amendment_reason   VARCHAR(500) NOT NULL DEFAULT '',
    published_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- At most one mutable DRAFT per booking (never visible to patient); every PUBLISHED version is immutable.
CREATE UNIQUE INDEX IF NOT EXISTS uq_consultation_documents_booking_draft
    ON consultation_documents (booking_id)
    WHERE status = 'DRAFT';

CREATE UNIQUE INDEX IF NOT EXISTS uq_consultation_documents_booking_version
    ON consultation_documents (booking_id, version)
    WHERE status = 'PUBLISHED';
