-- 000010_auction_auto_delete.up.sql
-- Adds soft-delete retention tracking so auctions older than the configured TTL
-- (default 15 minutes) are scrubbed and purged without breaking append-only ledger/audit constraints.

ALTER TABLE auctions
  ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_auctions_retention_purge
  ON auctions (created_at ASC)
  WHERE deleted_at IS NULL;
