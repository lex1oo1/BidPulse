-- 000009_wallet_ledger_checks_and_delivery_lease.up.sql
-- CS-DB-001: Enforce double-entry delta invariants and minimum idempotency_key length on wallet_ledger.
-- CS-RACE-003: Add durable PROCESSING lease support on notification_deliveries.

ALTER TABLE wallet_ledger
  ADD CONSTRAINT chk_wallet_ledger_idempotency_len
    CHECK (char_length(idempotency_key) >= 16),
  ADD CONSTRAINT chk_wallet_ledger_double_entry
    CHECK (
      (entry_type = 'ESCROW_LOCK' AND delta_available_cents < 0 AND delta_locked_cents = -delta_available_cents)
      OR (entry_type = 'ESCROW_RELEASE' AND delta_available_cents > 0 AND delta_locked_cents = -delta_available_cents)
      OR (entry_type = 'ESCROW_CAPTURE' AND delta_available_cents = 0 AND delta_locked_cents < 0)
      OR (entry_type IN ('DEPOSIT', 'REFUND') AND delta_available_cents > 0 AND delta_locked_cents = 0)
      OR (entry_type = 'ADMIN_ADJUST' AND (delta_available_cents <> 0 OR delta_locked_cents <> 0))
    );

ALTER TABLE notification_deliveries
  ADD COLUMN IF NOT EXISTS locked_until TIMESTAMPTZ;

ALTER TABLE notification_deliveries
  DROP CONSTRAINT IF EXISTS notification_deliveries_status_check;

ALTER TABLE notification_deliveries
  ADD CONSTRAINT notification_deliveries_status_check
    CHECK (status IN ('PENDING', 'PROCESSING', 'DELIVERED', 'FAILED', 'DEAD_LETTER'));

CREATE INDEX IF NOT EXISTS idx_notification_deliveries_claim
  ON notification_deliveries (status, next_attempt_at ASC, locked_until ASC);
