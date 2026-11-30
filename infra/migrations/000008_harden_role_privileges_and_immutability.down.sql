-- 000008_harden_role_privileges_and_immutability.down.sql
DROP TRIGGER IF EXISTS trg_wallet_ledger_immutable ON wallet_ledger;
DROP TRIGGER IF EXISTS trg_audit_logs_immutable ON audit_logs;
DROP FUNCTION IF EXISTS prevent_immutable_table_mutation();

ALTER DEFAULT PRIVILEGES IN SCHEMA public
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO bidpulse_app;

GRANT SELECT, INSERT, UPDATE, DELETE ON users, wallets, auctions, bids, wallet_ledger, notifications, notification_deliveries TO bidpulse_app;
GRANT SELECT, INSERT ON audit_logs TO bidpulse_app;
