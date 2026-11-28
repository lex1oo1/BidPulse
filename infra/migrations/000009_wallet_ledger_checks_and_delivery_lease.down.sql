-- 000009_wallet_ledger_checks_and_delivery_lease.down.sql
DROP INDEX IF EXISTS idx_notification_deliveries_claim;

ALTER TABLE notification_deliveries
  DROP CONSTRAINT IF EXISTS notification_deliveries_status_check;

ALTER TABLE notification_deliveries
  ADD CONSTRAINT notification_deliveries_status_check
    CHECK (status IN ('PENDING', 'DELIVERED', 'FAILED', 'DEAD_LETTER'));

ALTER TABLE notification_deliveries
  DROP COLUMN IF EXISTS locked_until;

ALTER TABLE wallet_ledger
  DROP CONSTRAINT IF EXISTS chk_wallet_ledger_double_entry,
  DROP CONSTRAINT IF EXISTS chk_wallet_ledger_idempotency_len;
