-- 000007_auction_condition_and_description.down.sql
ALTER TABLE auctions
  DROP CONSTRAINT IF EXISTS chk_auctions_condition,
  DROP COLUMN IF EXISTS condition,
  DROP CONSTRAINT IF EXISTS chk_auctions_description_len;

ALTER TABLE auctions
  ALTER COLUMN description SET DEFAULT '';
