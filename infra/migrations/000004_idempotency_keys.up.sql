-- 000004_idempotency_keys.up.sql
CREATE TABLE idempotency_keys (
  scope VARCHAR(64) NOT NULL,
  actor_id UUID NOT NULL,
  idempotency_key VARCHAR(128) NOT NULL CHECK (char_length(idempotency_key) >= 16),
  request_hash BYTEA NOT NULL,
  status VARCHAR(16) NOT NULL CHECK (status IN ('IN_PROGRESS', 'COMPLETED', 'FAILED')),
  response_code INTEGER,
  response_payload JSONB,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  expires_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (scope, actor_id, idempotency_key)
);

CREATE INDEX idx_idempotency_keys_expires_at
  ON idempotency_keys (expires_at);

GRANT SELECT, INSERT, UPDATE, DELETE ON idempotency_keys TO bidpulse_app;
