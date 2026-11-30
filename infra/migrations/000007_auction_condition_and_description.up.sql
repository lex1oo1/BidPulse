-- 000007_auction_condition_and_description.up.sql
UPDATE auctions
SET description = CASE
  WHEN btrim(description) = '' THEN 'No description provided'
  ELSE left(btrim(description), 200)
END;

ALTER TABLE auctions
  ALTER COLUMN description SET DEFAULT 'No description provided';

ALTER TABLE auctions
  ADD CONSTRAINT chk_auctions_description_len CHECK (char_length(description) <= 200);

ALTER TABLE auctions
  ADD COLUMN condition VARCHAR(32) NOT NULL DEFAULT 'Good'
  CONSTRAINT chk_auctions_condition CHECK (
    condition IN ('For Parts / Not Working', 'Fair', 'Good', 'Excellent', 'Mint/ Like new')
  );

ALTER TABLE auctions
  ALTER COLUMN condition DROP DEFAULT;
