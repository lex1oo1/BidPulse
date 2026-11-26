-- 000006_audit_logs.down.sql
DROP INDEX IF EXISTS idx_audit_logs_actor;
DROP INDEX IF EXISTS idx_audit_logs_resource;
DROP INDEX IF EXISTS idx_audit_logs_created_desc;
DROP TABLE IF EXISTS audit_logs;
