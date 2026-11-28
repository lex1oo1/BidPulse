-- 000008_harden_role_privileges_and_immutability.up.sql
-- CS-PRIV-001: Enforce append-only immutability on audit_logs and wallet_ledger,
-- and remove inherited UPDATE/DELETE default privileges from bidpulse_app.

REVOKE UPDATE, DELETE ON audit_logs, wallet_ledger FROM bidpulse_app;
REVOKE DELETE ON users, wallets, auctions, bids, notifications, notification_deliveries FROM bidpulse_app;

ALTER DEFAULT PRIVILEGES IN SCHEMA public
  REVOKE UPDATE, DELETE ON TABLES FROM bidpulse_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT SELECT, INSERT ON TABLES TO bidpulse_app;

CREATE OR REPLACE FUNCTION prevent_immutable_table_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
  RAISE EXCEPTION '% is append-only; % operations are prohibited', TG_TABLE_NAME, TG_OP
    USING ERRCODE = '42501';
END;
$$;

CREATE TRIGGER trg_audit_logs_immutable
  BEFORE UPDATE OR DELETE ON audit_logs
  FOR EACH ROW
  EXECUTE FUNCTION prevent_immutable_table_mutation();

CREATE TRIGGER trg_wallet_ledger_immutable
  BEFORE UPDATE OR DELETE ON wallet_ledger
  FOR EACH ROW
  EXECUTE FUNCTION prevent_immutable_table_mutation();
