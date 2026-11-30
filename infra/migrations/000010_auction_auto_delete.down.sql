-- 000010_auction_auto_delete.down.sql
DROP INDEX IF EXISTS idx_auctions_retention_purge;

ALTER TABLE auctions
  DROP COLUMN IF EXISTS deleted_at;
