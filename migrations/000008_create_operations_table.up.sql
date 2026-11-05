CREATE TABLE IF NOT EXISTS operations (
    id VARCHAR(64) NOT NULL,
    actor_account_id UUID NOT NULL,
    resource_scope VARCHAR(50) NOT NULL,
    command_type VARCHAR(50) NOT NULL,
    payload_hash VARCHAR(64) NOT NULL,
    status VARCHAR(20) NOT NULL DEFAULT 'SUCCEEDED' CHECK (status IN ('PROCESSING', 'SUCCEEDED', 'REJECTED')),
    response_payload JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_operations_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE CASCADE,
    CONSTRAINT pk_operations PRIMARY KEY (actor_account_id, id)
);

CREATE INDEX IF NOT EXISTS idx_operations_actor_id ON operations (actor_account_id, id);
