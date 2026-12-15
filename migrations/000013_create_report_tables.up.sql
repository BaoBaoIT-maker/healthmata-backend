CREATE TABLE IF NOT EXISTS report_jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    profile_id UUID NOT NULL,
    actor_account_id UUID NOT NULL,
    period_days INT NOT NULL CHECK (period_days IN (3, 7, 30, 60, 90)),
    from_date VARCHAR(10) NOT NULL,
    to_date VARCHAR(10) NOT NULL,
    timezone VARCHAR(64) NOT NULL,
    default_locale VARCHAR(10) NOT NULL DEFAULT 'vi',
    include_health BOOLEAN NOT NULL DEFAULT TRUE,
    include_medication BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(20) NOT NULL DEFAULT 'QUEUED' CHECK (status IN ('QUEUED', 'GENERATING', 'VALIDATING', 'READY', 'FAILED')),
    snapshot_payload JSONB NOT NULL,
    source_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    error_code VARCHAR(64) NOT NULL DEFAULT '',
    error_message TEXT NOT NULL DEFAULT '',
    version INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at TIMESTAMPTZ NULL,
    CONSTRAINT fk_report_jobs_profile FOREIGN KEY (profile_id) REFERENCES profiles (id) ON DELETE CASCADE,
    CONSTRAINT fk_report_jobs_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS ai_report_generations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    report_id UUID NOT NULL,
    locale VARCHAR(10) NOT NULL,
    generation_source VARCHAR(32) NOT NULL CHECK (generation_source IN ('GEMINI', 'TEMPLATE_FALLBACK')),
    model_version VARCHAR(64) NOT NULL DEFAULT '',
    prompt_version VARCHAR(32) NOT NULL,
    schema_version VARCHAR(32) NOT NULL,
    input_hash VARCHAR(64) NOT NULL,
    sections_payload JSONB NOT NULL,
    validation_result JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_ai_report_generations_report FOREIGN KEY (report_id) REFERENCES report_jobs (id) ON DELETE CASCADE,
    CONSTRAINT uq_ai_report_generations_report_locale UNIQUE (report_id, locale)
);

CREATE INDEX IF NOT EXISTS idx_report_jobs_profile_created ON report_jobs (profile_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_report_jobs_status_updated ON report_jobs (status, updated_at ASC);
CREATE INDEX IF NOT EXISTS idx_ai_report_generations_report ON ai_report_generations (report_id);
