package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) Create(ctx context.Context, input domain.CreateAuctionInput) (domain.Auction, error) {
	var created domain.Auction
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		status := domain.AuctionStatusScheduled
		if !input.StartsAt.After(now) {
			status = domain.AuctionStatusActive
		}

		if input.IdempotencyKey != "" {
			reqHash := domain.CanonicalRequestHash(
				input.SellerID.String(),
				input.Title,
				input.Description,
				string(input.Condition),
				input.Currency,
				fmt.Sprintf("%d", input.StartingPriceCents),
				fmt.Sprintf("%d", input.MinIncrementCents),
			)
			replayed, found, err := checkIdempotency[domain.Auction](ctx, tx, "create_auction", input.SellerID, input.IdempotencyKey, reqHash)
			if err != nil {
				return err
			}
			if found {
				created = replayed
				return nil
			}
			if err := insertInProgressIdempotency(ctx, tx, "create_auction", input.SellerID, input.IdempotencyKey, reqHash); err != nil {
				return err
			}
		}

		const insertSQL = `
			INSERT INTO auctions (
				id, seller_id, title, description, condition, currency, starting_price_cents, min_increment_cents,
				reserve_price_cents, current_price_cents, bid_count, status, starts_at, original_ends_at, ends_at,
				anti_snipe_window_seconds, anti_snipe_extend_seconds, max_extensions, extension_count, version
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7, $8,
				$9, $7, 0, $10, $11, $12, $12,
				$13, $14, $15, 0, 1
			)
			RETURNING id, seller_id, title, description, condition, currency, starting_price_cents, min_increment_cents,
			          reserve_price_cents, current_price_cents, current_high_bid_id, current_high_bidder_id,
			          bid_count, status, starts_at, original_ends_at, ends_at,
			          anti_snipe_window_seconds, anti_snipe_extend_seconds, max_extensions, extension_count,
			          ending_soon_notified_at, settled_at, version, created_at, updated_at`
		err := tx.QueryRow(ctx, insertSQL,
			uuid.New(), input.SellerID, input.Title, input.Description, string(input.Condition), input.Currency,
			input.StartingPriceCents, input.MinIncrementCents, input.ReservePriceCents,
			string(status), input.StartsAt, input.EndsAt,
			input.AntiSnipeWindowSeconds, input.AntiSnipeExtendSeconds, input.MaxExtensions,
		).Scan(
			&created.ID, &created.SellerID, &created.Title, &created.Description, &created.Condition, &created.Currency,
			&created.StartingPriceCents, &created.MinIncrementCents, &created.ReservePriceCents,
			&created.CurrentPriceCents, &created.CurrentHighBidID, &created.CurrentHighBidderID,
			&created.BidCount, &created.Status, &created.StartsAt, &created.OriginalEndsAt, &created.EndsAt,
			&created.AntiSnipeWindowSeconds, &created.AntiSnipeExtendSeconds, &created.MaxExtensions, &created.ExtensionCount,
			&created.EndingSoonNotifiedAt, &created.SettledAt, &created.Version, &created.CreatedAt, &created.UpdatedAt,
		)
		if err != nil {
			return fmt.Errorf("insert auction: %w", err)
		}

		lobbyPayload, _ := json.Marshal(map[string]any{
			"auction_id":          created.ID.String(),
			"status":              created.Status,
			"current_price_cents": created.CurrentPriceCents,
			"bid_count":           created.BidCount,
			"ends_at":             created.EndsAt.UTC().Format(time.RFC3339Nano),
			"version":             created.Version,
		})
		if err := insertOutboxEvent(ctx, tx, "auction", created.ID, "auction_status_changed", "bidpulse:lobby", lobbyPayload, input.RequestID); err != nil {
			return err
		}

		if err := recordAuditLogTx(ctx, tx, &input.SellerID, string(domain.RoleAdmin), "auction.create", "auction", &created.ID, map[string]any{
			"title": created.Title,
		}, input.RequestID, input.IPAddress); err != nil {
			return err
		}

		if input.IdempotencyKey != "" {
			if err := completeIdempotency(ctx, tx, "create_auction", input.SellerID, input.IdempotencyKey, 201, created); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, "SELECT pg_notify('outbox_wakeup', '')"); err != nil {
			return fmt.Errorf("notify outbox_wakeup: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.Auction{}, err
	}
	return created, nil
}

func (s *Store) GetAuctionByID(ctx context.Context, auctionID uuid.UUID) (domain.Auction, error) {
	const query = `
		SELECT a.id, a.seller_id, a.title, a.description, a.condition, a.currency, a.starting_price_cents, a.min_increment_cents,
		       a.reserve_price_cents, a.current_price_cents, a.current_high_bid_id, a.current_high_bidder_id,
		       COALESCE(u.display_name, ''), a.bid_count, a.status, a.starts_at, a.original_ends_at, a.ends_at,
		       a.anti_snipe_window_seconds, a.anti_snipe_extend_seconds, a.max_extensions, a.extension_count,
		       a.ending_soon_notified_at, a.settled_at, a.version, a.created_at, a.updated_at
		FROM auctions a
		LEFT JOIN users u ON u.id = a.current_high_bidder_id
		WHERE a.id = $1`
	var a domain.Auction
	err := s.Pool.QueryRow(ctx, query, auctionID).Scan(
		&a.ID, &a.SellerID, &a.Title, &a.Description, &a.Condition, &a.Currency, &a.StartingPriceCents, &a.MinIncrementCents,
		&a.ReservePriceCents, &a.CurrentPriceCents, &a.CurrentHighBidID, &a.CurrentHighBidderID,
		&a.CurrentHighBidderName, &a.BidCount, &a.Status, &a.StartsAt, &a.OriginalEndsAt, &a.EndsAt,
		&a.AntiSnipeWindowSeconds, &a.AntiSnipeExtendSeconds, &a.MaxExtensions, &a.ExtensionCount,
		&a.EndingSoonNotifiedAt, &a.SettledAt, &a.Version, &a.CreatedAt, &a.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Auction{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Auction{}, fmt.Errorf("get auction: %w", err)
	}
	return a, nil
}

func (s *Store) List(ctx context.Context, statusFilter *domain.AuctionStatus, limit int) ([]domain.Auction, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var statusArg *string
	if statusFilter != nil {
		s := string(*statusFilter)
		statusArg = &s
	}
	const query = `
		SELECT a.id, a.seller_id, a.title, a.description, a.condition, a.currency, a.starting_price_cents, a.min_increment_cents,
		       a.reserve_price_cents, a.current_price_cents, a.current_high_bid_id, a.current_high_bidder_id,
		       COALESCE(u.display_name, ''), a.bid_count, a.status, a.starts_at, a.original_ends_at, a.ends_at,
		       a.anti_snipe_window_seconds, a.anti_snipe_extend_seconds, a.max_extensions, a.extension_count,
		       a.ending_soon_notified_at, a.settled_at, a.version, a.created_at, a.updated_at
		FROM auctions a
		LEFT JOIN users u ON u.id = a.current_high_bidder_id
		WHERE ($1::text IS NULL OR a.status = $1)
		ORDER BY a.ends_at ASC
		LIMIT $2`
	rows, err := s.Pool.Query(ctx, query, statusArg, limit)
	if err != nil {
		return nil, fmt.Errorf("list auctions: %w", err)
	}
	defer rows.Close()
	return scanAuctions(rows)
}

func (s *Store) ListActive(ctx context.Context, limit int) ([]domain.Auction, error) {
	status := domain.AuctionStatusActive
	return s.List(ctx, &status, limit)
}

func scanAuctions(rows pgx.Rows) ([]domain.Auction, error) {
	auctions := make([]domain.Auction, 0)
	for rows.Next() {
		var a domain.Auction
		if err := rows.Scan(
			&a.ID, &a.SellerID, &a.Title, &a.Description, &a.Condition, &a.Currency, &a.StartingPriceCents, &a.MinIncrementCents,
			&a.ReservePriceCents, &a.CurrentPriceCents, &a.CurrentHighBidID, &a.CurrentHighBidderID,
			&a.CurrentHighBidderName, &a.BidCount, &a.Status, &a.StartsAt, &a.OriginalEndsAt, &a.EndsAt,
			&a.AntiSnipeWindowSeconds, &a.AntiSnipeExtendSeconds, &a.MaxExtensions, &a.ExtensionCount,
			&a.EndingSoonNotifiedAt, &a.SettledAt, &a.Version, &a.CreatedAt, &a.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan auction: %w", err)
		}
		auctions = append(auctions, a)
	}
	return auctions, rows.Err()
}

func (s *Store) ListBids(ctx context.Context, auctionID uuid.UUID, limit int) ([]domain.Bid, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	const query = `
		SELECT b.id, b.auction_id, b.bidder_id, u.display_name, b.amount_cents, b.idempotency_key,
		       b.status, b.triggered_extension, b.created_at
		FROM bids b
		JOIN users u ON u.id = b.bidder_id
		WHERE b.auction_id = $1
		ORDER BY b.amount_cents DESC, b.created_at ASC
		LIMIT $2`
	rows, err := s.Pool.Query(ctx, query, auctionID, limit)
	if err != nil {
		return nil, fmt.Errorf("list bids: %w", err)
	}
	defer rows.Close()

	bids := make([]domain.Bid, 0)
	for rows.Next() {
		var b domain.Bid
		if err := rows.Scan(
			&b.ID, &b.AuctionID, &b.BidderID, &b.BidderDisplayName, &b.AmountCents, &b.IdempotencyKey,
			&b.Status, &b.TriggeredExtension, &b.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan bid: %w", err)
		}
		bids = append(bids, b)
	}
	return bids, rows.Err()
}
