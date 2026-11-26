-- 000003_auctions_bids_ledger.down.sql
DROP INDEX IF EXISTS idx_wallet_ledger_user_created_desc;
DROP INDEX IF EXISTS idx_bids_bidder_created_desc;
DROP INDEX IF EXISTS idx_bids_auction_bidder;
DROP INDEX IF EXISTS idx_bids_auction_amount_desc;
DROP INDEX IF EXISTS idx_auctions_status_starts_at;
DROP INDEX IF EXISTS idx_auctions_active_ends_at;

DROP TABLE IF EXISTS wallet_ledger;
ALTER TABLE auctions DROP CONSTRAINT IF EXISTS fk_auctions_current_high_bid;
DROP TABLE IF EXISTS bids;
DROP TRIGGER IF EXISTS trg_auctions_updated_at ON auctions;
DROP TABLE IF EXISTS auctions;
