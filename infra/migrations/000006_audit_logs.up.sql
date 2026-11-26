-- 000006_audit_logs.up.sql
CREATE TABLE audit_logs (
  id BIGSERIAL PRIMARY KEY,
  actor_id UUID REFERENCES users(id) ON DELETE SET NULL,
  actor_role VARCHAR(16) NOT NULL,
  action VARCHAR(80) NOT NULL,
  resource_type VARCHAR(64) NOT NULL,
  resource_id UUID,
  metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
  request_id VARCHAR(64),
  ip_address INET,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_audit_logs_created_desc
  ON audit_logs (created_at DESC);

CREATE INDEX idx_audit_logs_resource
  ON audit_logs (resource_type, resource_id, created_at DESC);

CREATE INDEX idx_audit_logs_actor
  ON audit_logs (actor_id, created_at DESC);

GRANT SELECT, INSERT ON audit_logs TO bidpulse_app;
GRANT USAGE, SELECT ON SEQUENCE audit_logs_id_seq TO bidpulse_app;
