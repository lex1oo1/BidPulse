-- 000003_auctions_bids_ledger.up.sql
CREATE TABLE auctions (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  seller_id UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  title VARCHAR(200) NOT NULL CHECK (char_length(trim(title)) >= 3),
  description TEXT NOT NULL DEFAULT '',
  currency CHAR(3) NOT NULL DEFAULT 'USD' CHECK (currency ~ '^[A-Z]{3}$'),
  starting_price_cents BIGINT NOT NULL CHECK (starting_price_cents > 0),
  min_increment_cents BIGINT NOT NULL CHECK (min_increment_cents > 0),
  reserve_price_cents BIGINT CHECK (reserve_price_cents IS NULL OR reserve_price_cents >= starting_price_cents),
  current_price_cents BIGINT NOT NULL DEFAULT 0 CHECK (current_price_cents >= 0),
  current_high_bid_id UUID,
  current_high_bidder_id UUID REFERENCES users(id) ON DELETE RESTRICT,
  bid_count INTEGER NOT NULL DEFAULT 0 CHECK (bid_count >= 0),
  status VARCHAR(16) NOT NULL CHECK (status IN ('DRAFT', 'SCHEDULED', 'ACTIVE', 'SETTLING', 'SETTLED', 'NO_BIDS', 'CANCELLED')),
  starts_at TIMESTAMPTZ NOT NULL,
  original_ends_at TIMESTAMPTZ NOT NULL,
  ends_at TIMESTAMPTZ NOT NULL,
  anti_snipe_window_seconds INTEGER NOT NULL DEFAULT 10 CHECK (anti_snipe_window_seconds >= 0),
  anti_snipe_extend_seconds INTEGER NOT NULL DEFAULT 15 CHECK (anti_snipe_extend_seconds >= 0),
  max_extensions INTEGER NOT NULL DEFAULT 20 CHECK (max_extensions >= 0),
  extension_count INTEGER NOT NULL DEFAULT 0 CHECK (extension_count >= 0),
  ending_soon_notified_at TIMESTAMPTZ,
  settled_at TIMESTAMPTZ,
  version BIGINT NOT NULL DEFAULT 1 CHECK (version >= 1),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT chk_auctions_original_end_after_start CHECK (original_ends_at > starts_at),
  CONSTRAINT chk_auctions_ends_at_monotonic CHECK (ends_at >= original_ends_at),
  CONSTRAINT chk_auctions_extension_cap CHECK (extension_count <= max_extensions)
);

CREATE TRIGGER trg_auctions_updated_at
  BEFORE UPDATE ON auctions
  FOR EACH ROW
  EXECUTE FUNCTION set_updated_at();

CREATE TABLE bids (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  auction_id UUID NOT NULL REFERENCES auctions(id) ON DELETE RESTRICT,
  bidder_id UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  amount_cents BIGINT NOT NULL CHECK (amount_cents > 0),
  idempotency_key VARCHAR(128) NOT NULL CHECK (char_length(idempotency_key) >= 16),
  status VARCHAR(16) NOT NULL DEFAULT 'ACCEPTED' CHECK (status IN ('ACCEPTED', 'OUTBID', 'WON', 'LOST')),
  triggered_extension BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CONSTRAINT uq_bids_bidder_idempotency UNIQUE (bidder_id, idempotency_key)
);

ALTER TABLE auctions
  ADD CONSTRAINT fk_auctions_current_high_bid
  FOREIGN KEY (current_high_bid_id) REFERENCES bids(id) ON DELETE SET NULL;

CREATE TABLE wallet_ledger (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  auction_id UUID REFERENCES auctions(id) ON DELETE RESTRICT,
  bid_id UUID REFERENCES bids(id) ON DELETE RESTRICT,
  entry_type VARCHAR(24) NOT NULL CHECK (entry_type IN ('DEPOSIT', 'ESCROW_LOCK', 'ESCROW_RELEASE', 'ESCROW_CAPTURE', 'REFUND', 'ADMIN_ADJUST')),
  delta_available_cents BIGINT NOT NULL,
  delta_locked_cents BIGINT NOT NULL,
  balance_available_after BIGINT NOT NULL CHECK (balance_available_after >= 0),
  balance_locked_after BIGINT NOT NULL CHECK (balance_locked_after >= 0),
  idempotency_key VARCHAR(128) NOT NULL UNIQUE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_auctions_active_ends_at
  ON auctions (ends_at ASC)
  WHERE status = 'ACTIVE';

CREATE INDEX idx_auctions_status_starts_at
  ON auctions (status, starts_at ASC);

CREATE INDEX idx_bids_auction_amount_desc
  ON bids (auction_id, amount_cents DESC, created_at ASC);

CREATE INDEX idx_bids_auction_bidder
  ON bids (auction_id, bidder_id);

CREATE INDEX idx_bids_bidder_created_desc
  ON bids (bidder_id, created_at DESC);

CREATE INDEX idx_wallet_ledger_user_created_desc
  ON wallet_ledger (user_id, created_at DESC);

GRANT SELECT, INSERT, UPDATE, DELETE ON auctions, bids, wallet_ledger TO bidpulse_app;
