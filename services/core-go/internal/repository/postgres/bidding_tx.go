package postgres

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) PlaceBidTx(ctx context.Context, input domain.PlaceBidInput) (domain.PlaceBidResult, error) {
	if err := domain.ValidateIdempotencyKey(input.IdempotencyKey); err != nil {
		return domain.PlaceBidResult{}, err
	}
	if err := domain.ValidateAmountCents(input.AmountCents); err != nil {
		return domain.PlaceBidResult{}, err
	}

	reqHash := domain.CanonicalRequestHash(
		input.AuctionID.String(),
		input.BidderID.String(),
		fmt.Sprintf("%d", input.AmountCents),
	)

	var result domain.PlaceBidResult
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		replayed, found, err := claimIdempotency[domain.PlaceBidResult](ctx, tx, "place_bid", input.BidderID, input.IdempotencyKey, reqHash)
		if err != nil {
			if errors.Is(err, domain.ErrIdempotencyConflict) {
				result = domain.PlaceBidResult{
					Accepted:        false,
					RejectionReason: bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_IDEMPOTENCY_CONFLICT,
					Message:         "idempotency key reused with different payload",
					AuctionID:       input.AuctionID,
					ServerTime:      time.Now().UTC(),
				}
				return nil
			}
			return err
		}
		if found {
			result = replayed
			return nil
		}

		completeRejected := func(res domain.PlaceBidResult) error {
			result = res
			return completeIdempotency(ctx, tx, "place_bid", input.BidderID, input.IdempotencyKey, 200, res)
		}

		const lockAuctionSQL = `
			SELECT a.id, a.seller_id, a.title, a.currency, a.starting_price_cents, a.min_increment_cents,
			       a.current_price_cents, a.current_high_bid_id, a.current_high_bidder_id,
			       a.bid_count, a.status, a.starts_at, a.original_ends_at, a.ends_at,
			       a.anti_snipe_window_seconds, a.anti_snipe_extend_seconds, a.max_extensions, a.extension_count,
			       a.version, NOW()
			FROM auctions a
			WHERE a.id = $1 AND a.deleted_at IS NULL
			FOR UPDATE`
		var auction domain.Auction
		var dbNow time.Time
		err = tx.QueryRow(ctx, lockAuctionSQL, input.AuctionID).Scan(
			&auction.ID, &auction.SellerID, &auction.Title, &auction.Currency,
			&auction.StartingPriceCents, &auction.MinIncrementCents,
			&auction.CurrentPriceCents, &auction.CurrentHighBidID, &auction.CurrentHighBidderID,
			&auction.BidCount, &auction.Status, &auction.StartsAt, &auction.OriginalEndsAt, &auction.EndsAt,
			&auction.AntiSnipeWindowSeconds, &auction.AntiSnipeExtendSeconds, &auction.MaxExtensions, &auction.ExtensionCount,
			&auction.Version, &dbNow,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return completeRejected(rejectedBidResult(input.AuctionID, bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_NOT_FOUND, "auction not found", domain.Auction{}, time.Now().UTC()))
		}
		if err != nil {
			return fmt.Errorf("lock auction: %w", err)
		}

		minNext := domain.MinNextBidCents(auction)
		if auction.Status != domain.AuctionStatusActive {
			return completeRejected(rejectedBidResult(auction.ID, bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_NOT_ACTIVE, "auction is not active", auction, dbNow))
		}
		if !dbNow.Before(auction.EndsAt) {
			return completeRejected(rejectedBidResult(auction.ID, bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_ENDED, "auction has already ended", auction, dbNow))
		}
		if input.BidderID == auction.SellerID {
			return completeRejected(rejectedBidResult(auction.ID, bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_SELLER_CANNOT_BID, "seller cannot bid on own auction", auction, dbNow))
		}
		if auction.CurrentHighBidderID != nil && *auction.CurrentHighBidderID == input.BidderID {
			return completeRejected(rejectedBidResult(auction.ID, bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_ALREADY_HIGHEST_BIDDER, "already the highest bidder", auction, dbNow))
		}
		if input.AmountCents < minNext {
			return completeRejected(rejectedBidResult(auction.ID, bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_BID_TOO_LOW, fmt.Sprintf("bid must be at least %d cents", minNext), auction, dbNow))
		}

		// Deterministic ascending user_id lock order prevents deadlocks between concurrent bids.
		walletIDs := []uuid.UUID{input.BidderID}
		if auction.CurrentHighBidderID != nil {
			walletIDs = append(walletIDs, *auction.CurrentHighBidderID)
		}
		wallets, err := lockWalletsAscending(ctx, tx, walletIDs)
		if err != nil {
			return err
		}

		bidderWallet, ok := wallets[input.BidderID]
		if !ok {
			return fmt.Errorf("bidder wallet: %w", domain.ErrNotFound)
		}
		if bidderWallet.AvailableCents < input.AmountCents {
			return completeRejected(rejectedBidResult(auction.ID, bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_INSUFFICIENT_FUNDS, "insufficient available wallet balance", auction, dbNow))
		}

		var bidderName string
		if err := tx.QueryRow(ctx, `SELECT display_name FROM users WHERE id = $1`, input.BidderID).Scan(&bidderName); err != nil {
			return fmt.Errorf("load bidder display_name: %w", err)
		}

		bidID := uuid.New()
		newEndsAt, extended, newExtCount := domain.EvaluateAntiSniping(auction, dbNow)

		const insertBidSQL = `
			INSERT INTO bids (id, auction_id, bidder_id, amount_cents, idempotency_key, status, triggered_extension, created_at)
			VALUES ($1, $2, $3, $4, $5, 'ACCEPTED', $6, $7)`
		if _, err := tx.Exec(ctx, insertBidSQL, bidID, auction.ID, input.BidderID, input.AmountCents, input.IdempotencyKey, extended, dbNow); err != nil {
			return fmt.Errorf("insert bid: %w", err)
		}

		newAvail := bidderWallet.AvailableCents - input.AmountCents
		newLocked, err := domain.CheckedAddInt64(bidderWallet.LockedCents, input.AmountCents)
		if err != nil {
			return err
		}
		if err := updateWalletAndLedger(ctx, tx, input.BidderID, &auction.ID, &bidID, domain.LedgerEscrowLock, -input.AmountCents, input.AmountCents, newAvail, newLocked, "bid_lock:"+bidID.String()); err != nil {
			return err
		}

		var prevBidderID *uuid.UUID
		var releasedEscrowCents int64
		if auction.CurrentHighBidderID != nil {
			prevID := *auction.CurrentHighBidderID
			prevBidderID = &prevID
			prevWallet, exists := wallets[prevID]
			if !exists {
				return fmt.Errorf("previous high bidder wallet: %w", domain.ErrNotFound)
			}
			releasedEscrowCents = auction.CurrentPriceCents
			prevAvail, err := domain.CheckedAddInt64(prevWallet.AvailableCents, releasedEscrowCents)
			if err != nil {
				return err
			}
			prevLocked := prevWallet.LockedCents - releasedEscrowCents
			if err := updateWalletAndLedger(ctx, tx, prevID, &auction.ID, &bidID, domain.LedgerEscrowRelease, releasedEscrowCents, -releasedEscrowCents, prevAvail, prevLocked, "bid_release:"+bidID.String()); err != nil {
				return err
			}
			if auction.CurrentHighBidID != nil {
				if _, err := tx.Exec(ctx, `UPDATE bids SET status = 'OUTBID' WHERE id = $1`, *auction.CurrentHighBidID); err != nil {
					return fmt.Errorf("mark previous bid outbid: %w", err)
				}
			}
		}

		newVersion := auction.Version + 1
		newBidCount := auction.BidCount + 1
		const updateAuctionSQL = `
			UPDATE auctions
			SET current_price_cents = $2,
			    current_high_bid_id = $3,
			    current_high_bidder_id = $4,
			    bid_count = $5,
			    ends_at = $6,
			    extension_count = $7,
			    version = $8
			WHERE id = $1`
		if _, err := tx.Exec(ctx, updateAuctionSQL,
			auction.ID, input.AmountCents, bidID, input.BidderID, newBidCount, newEndsAt, newExtCount, newVersion,
		); err != nil {
			return fmt.Errorf("update auction on bid: %w", err)
		}

		nextMin, err := domain.CheckedAddInt64(input.AmountCents, auction.MinIncrementCents)
		if err != nil {
			return err
		}
		bidAcceptedPayload, _ := json.Marshal(map[string]any{
			"auction_id":          auction.ID.String(),
			"bid_id":              bidID.String(),
			"bidder_id":           input.BidderID.String(),
			"bidder_display_name": bidderName,
			"amount_cents":        input.AmountCents,
			"min_next_bid_cents":  nextMin,
			"bid_count":           newBidCount,
			"ends_at":             newEndsAt.UTC().Format(time.RFC3339Nano),
			"extended":            extended,
			"extension_count":     newExtCount,
			"version":             newVersion,
			"server_time":         dbNow.UTC().Format(time.RFC3339Nano),
		})
		if err := insertOutboxEvent(ctx, tx, "auction", auction.ID, "bid_accepted", "bidpulse:auction:"+auction.ID.String(), bidAcceptedPayload, input.TraceID); err != nil {
			return err
		}

		if extended {
			extPayload, _ := json.Marshal(map[string]any{
				"auction_id":          auction.ID.String(),
				"trigger_bid_id":      bidID.String(),
				"previous_ends_at":    auction.EndsAt.UTC().Format(time.RFC3339Nano),
				"new_ends_at":         newEndsAt.UTC().Format(time.RFC3339Nano),
				"extended_by_seconds": auction.AntiSnipeExtendSeconds,
				"extension_count":     newExtCount,
				"max_extensions":      auction.MaxExtensions,
				"version":             newVersion,
				"server_time":         dbNow.UTC().Format(time.RFC3339Nano),
			})
			if err := insertOutboxEvent(ctx, tx, "auction", auction.ID, "auction_extended", "bidpulse:auction:"+auction.ID.String(), extPayload, input.TraceID); err != nil {
				return err
			}
		}

		lobbyPayload, _ := json.Marshal(map[string]any{
			"auction_id":          auction.ID.String(),
			"status":              auction.Status,
			"current_price_cents": input.AmountCents,
			"bid_count":           newBidCount,
			"ends_at":             newEndsAt.UTC().Format(time.RFC3339Nano),
			"version":             newVersion,
		})
		if err := insertOutboxEvent(ctx, tx, "auction", auction.ID, "auction_status_changed", "bidpulse:lobby", lobbyPayload, input.TraceID); err != nil {
			return err
		}

		if prevBidderID != nil {
			meta := map[string]any{
				"escrow_released_cents": releasedEscrowCents,
				"new_price_cents":       input.AmountCents,
			}
			title := fmt.Sprintf("Outbid on %s", auction.Title)
			body := fmt.Sprintf("You were outbid at %d cents. %d cents escrow was released back to your available balance.", input.AmountCents, releasedEscrowCents)
			if err := insertUserNotificationTx(ctx, tx, *prevBidderID, auction.ID, domain.NotificationOutbid, title, body, meta, "outbid:"+bidID.String(), input.TraceID); err != nil {
				return err
			}
		}

		result = domain.PlaceBidResult{
			Accepted:             true,
			RejectionReason:      bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_UNSPECIFIED,
			Message:              "bid accepted",
			BidID:                bidID,
			AuctionID:            auction.ID,
			AmountCents:          input.AmountCents,
			CurrentPriceCents:    input.AmountCents,
			MinNextBidCents:      nextMin,
			BidCount:             newBidCount,
			EndsAt:               newEndsAt,
			Extended:             extended,
			ExtensionCount:       newExtCount,
			PreviousHighBidderID: prevBidderID,
			ReleasedEscrowCents:  releasedEscrowCents,
			Version:              newVersion,
			ServerTime:           dbNow,
		}

		if err := completeIdempotency(ctx, tx, "place_bid", input.BidderID, input.IdempotencyKey, 200, result); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT pg_notify('outbox_wakeup', '')"); err != nil {
			return fmt.Errorf("notify outbox_wakeup: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.PlaceBidResult{}, err
	}
	return result, nil
}

func (s *Store) SettleAuctionTx(ctx context.Context, auctionID uuid.UUID, idempotencyKey, traceID string) (domain.SettleAuctionResult, error) {
	if err := domain.ValidateIdempotencyKey(idempotencyKey); err != nil {
		return domain.SettleAuctionResult{}, err
	}
	reqHash := domain.CanonicalRequestHash("settle", auctionID.String())

	var result domain.SettleAuctionResult
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		replayed, found, err := claimIdempotency[domain.SettleAuctionResult](ctx, tx, "settle_auction", auctionID, idempotencyKey, reqHash)
		if err != nil {
			return err
		}
		if found {
			result = replayed
			return nil
		}

		const lockSQL = `
			SELECT id, seller_id, title, reserve_price_cents, current_price_cents, current_high_bid_id, current_high_bidder_id,
			       bid_count, status, ends_at, settled_at, version, NOW()
			FROM auctions
			WHERE id = $1 AND deleted_at IS NULL
			FOR UPDATE`
		var auction domain.Auction
		var dbNow time.Time
		err = tx.QueryRow(ctx, lockSQL, auctionID).Scan(
			&auction.ID, &auction.SellerID, &auction.Title, &auction.ReservePriceCents, &auction.CurrentPriceCents,
			&auction.CurrentHighBidID, &auction.CurrentHighBidderID,
			&auction.BidCount, &auction.Status, &auction.EndsAt, &auction.SettledAt, &auction.Version, &dbNow,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock auction for settlement: %w", err)
		}

		if auction.Status == domain.AuctionStatusSettled || auction.Status == domain.AuctionStatusNoBids || auction.Status == domain.AuctionStatusCancelled {
			settledAt := dbNow
			if auction.SettledAt != nil {
				settledAt = *auction.SettledAt
			}
			var winnerName string
			if auction.CurrentHighBidderID != nil {
				_ = tx.QueryRow(ctx, `SELECT display_name FROM users WHERE id = $1`, *auction.CurrentHighBidderID).Scan(&winnerName)
			}
			result = domain.SettleAuctionResult{
				AuctionID:         auction.ID,
				Status:            auction.Status,
				WinnerID:          auction.CurrentHighBidderID,
				WinnerDisplayName: winnerName,
				FinalPriceCents:   auction.CurrentPriceCents,
				TotalBids:         auction.BidCount,
				SettledAt:         settledAt,
				Version:           auction.Version,
			}
			return completeIdempotency(ctx, tx, "settle_auction", auctionID, idempotencyKey, 200, result)
		}

		if auction.Status != domain.AuctionStatusActive {
			return fmt.Errorf("%w: cannot settle auction in status %s", domain.ErrAuctionNotActive, auction.Status)
		}
		if dbNow.Before(auction.EndsAt) {
			return fmt.Errorf("%w: auction ends at %s", domain.ErrConflict, auction.EndsAt.UTC().Format(time.RFC3339))
		}

		newVersion := auction.Version + 1
		if auction.CurrentHighBidderID == nil || auction.BidCount == 0 || (auction.ReservePriceCents != nil && auction.CurrentPriceCents < *auction.ReservePriceCents) {
			if auction.CurrentHighBidderID != nil && auction.CurrentPriceCents > 0 {
				highID := *auction.CurrentHighBidderID
				wallets, err := lockWalletsAscending(ctx, tx, []uuid.UUID{highID})
				if err != nil {
					return err
				}
				w := wallets[highID]
				rel := auction.CurrentPriceCents
				newAvail, err := domain.CheckedAddInt64(w.AvailableCents, rel)
				if err != nil {
					return err
				}
				if err := updateWalletAndLedger(ctx, tx, highID, &auction.ID, auction.CurrentHighBidID, domain.LedgerEscrowRelease, rel, -rel, newAvail, w.LockedCents-rel, "reserve_release:"+auction.ID.String()); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE bids SET status = 'LOST' WHERE auction_id = $1`, auction.ID); err != nil {
					return fmt.Errorf("mark reserve-unmet bids lost: %w", err)
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE auctions SET status = 'NO_BIDS', settled_at = $2, version = $3 WHERE id = $1`, auction.ID, dbNow, newVersion); err != nil {
				return fmt.Errorf("settle no bids: %w", err)
			}
			payload, _ := json.Marshal(map[string]any{
				"auction_id":          auction.ID.String(),
				"status":              domain.AuctionStatusNoBids,
				"winner_id":           nil,
				"winner_display_name": nil,
				"final_price_cents":   0,
				"total_bids":          auction.BidCount,
				"settled_at":          dbNow.UTC().Format(time.RFC3339Nano),
				"version":             newVersion,
			})
			if err := insertOutboxEvent(ctx, tx, "auction", auction.ID, "auction_settled", "bidpulse:auction:"+auction.ID.String(), payload, traceID); err != nil {
				return err
			}
			result = domain.SettleAuctionResult{
				AuctionID: auction.ID,
				Status:    domain.AuctionStatusNoBids,
				TotalBids: auction.BidCount,
				SettledAt: dbNow,
				Version:   newVersion,
			}
			if err := completeIdempotency(ctx, tx, "settle_auction", auctionID, idempotencyKey, 200, result); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "SELECT pg_notify('outbox_wakeup', '')")
			return err
		}

		winnerID := *auction.CurrentHighBidderID
		wallets, err := lockWalletsAscending(ctx, tx, []uuid.UUID{winnerID, auction.SellerID})
		if err != nil {
			return err
		}
		winnerWallet := wallets[winnerID]
		sellerWallet := wallets[auction.SellerID]

		finalPrice := auction.CurrentPriceCents
		if winnerWallet.LockedCents < finalPrice {
			return fmt.Errorf("winner locked balance invariant violation")
		}
		if err := updateWalletAndLedger(ctx, tx, winnerID, &auction.ID, auction.CurrentHighBidID, domain.LedgerEscrowCapture, 0, -finalPrice, winnerWallet.AvailableCents, winnerWallet.LockedCents-finalPrice, "settle_capture:"+auction.ID.String()); err != nil {
			return err
		}
		sellerAvailAfter, err := domain.CheckedAddInt64(sellerWallet.AvailableCents, finalPrice)
		if err != nil {
			return err
		}
		if err := updateWalletAndLedger(ctx, tx, auction.SellerID, &auction.ID, auction.CurrentHighBidID, domain.LedgerDeposit, finalPrice, 0, sellerAvailAfter, sellerWallet.LockedCents, "settle_proceeds:"+auction.ID.String()); err != nil {
			return err
		}

		if auction.CurrentHighBidID != nil {
			if _, err := tx.Exec(ctx, `UPDATE bids SET status = 'WON' WHERE id = $1`, *auction.CurrentHighBidID); err != nil {
				return fmt.Errorf("mark winning bid: %w", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE bids SET status = 'LOST' WHERE auction_id = $1 AND id <> $2`, auction.ID, *auction.CurrentHighBidID); err != nil {
				return fmt.Errorf("mark losing bids: %w", err)
			}
		}

		if _, err := tx.Exec(ctx, `UPDATE auctions SET status = 'SETTLED', settled_at = $2, version = $3 WHERE id = $1`, auction.ID, dbNow, newVersion); err != nil {
			return fmt.Errorf("update auction settled: %w", err)
		}

		var winnerName string
		if err := tx.QueryRow(ctx, `SELECT display_name FROM users WHERE id = $1`, winnerID).Scan(&winnerName); err != nil {
			return fmt.Errorf("load winner display_name: %w", err)
		}

		rows, err := tx.Query(ctx, `SELECT DISTINCT bidder_id FROM bids WHERE auction_id = $1 AND bidder_id <> $2`, auction.ID, winnerID)
		if err != nil {
			return fmt.Errorf("query losing bidders: %w", err)
		}
		var losingBidders []uuid.UUID
		for rows.Next() {
			var uid uuid.UUID
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return err
			}
			losingBidders = append(losingBidders, uid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		if err := insertUserNotificationTx(ctx, tx, winnerID, auction.ID, domain.NotificationAuctionWon,
			fmt.Sprintf("You won %s!", auction.Title),
			fmt.Sprintf("Congratulations! You won %s for %d cents.", auction.Title, finalPrice),
			map[string]any{"final_price_cents": finalPrice},
			"won:"+auction.ID.String()+":"+winnerID.String(),
			traceID,
		); err != nil {
			return err
		}
		for _, loserID := range losingBidders {
			if err := insertUserNotificationTx(ctx, tx, loserID, auction.ID, domain.NotificationAuctionLost,
				fmt.Sprintf("Auction ended: %s", auction.Title),
				fmt.Sprintf("%s closed at %d cents.", auction.Title, finalPrice),
				map[string]any{"final_price_cents": finalPrice},
				"lost:"+auction.ID.String()+":"+loserID.String(),
				traceID,
			); err != nil {
				return err
			}
		}

		settledPayload, _ := json.Marshal(map[string]any{
			"auction_id":          auction.ID.String(),
			"status":              domain.AuctionStatusSettled,
			"winner_id":           winnerID.String(),
			"winner_display_name": winnerName,
			"final_price_cents":   finalPrice,
			"total_bids":          auction.BidCount,
			"settled_at":          dbNow.UTC().Format(time.RFC3339Nano),
			"version":             newVersion,
		})
		if err := insertOutboxEvent(ctx, tx, "auction", auction.ID, "auction_settled", "bidpulse:auction:"+auction.ID.String(), settledPayload, traceID); err != nil {
			return err
		}

		if err := recordAuditLogTx(ctx, tx, nil, "system", "auction.settle", "auction", &auction.ID, map[string]any{
			"winner_id":         winnerID.String(),
			"final_price_cents": finalPrice,
		}, traceID, ""); err != nil {
			return err
		}

		result = domain.SettleAuctionResult{
			AuctionID:         auction.ID,
			Status:            domain.AuctionStatusSettled,
			WinnerID:          &winnerID,
			WinnerDisplayName: winnerName,
			FinalPriceCents:   finalPrice,
			TotalBids:         auction.BidCount,
			ActiveBidderCount: int32(len(losingBidders) + 1),
			SettledAt:         dbNow,
			Version:           newVersion,
		}
		if err := completeIdempotency(ctx, tx, "settle_auction", auctionID, idempotencyKey, 200, result); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT pg_notify('outbox_wakeup', '')")
		return err
	})
	if err != nil {
		return domain.SettleAuctionResult{}, err
	}
	return result, nil
}

func (s *Store) NotifyEndingSoonTx(ctx context.Context, auctionID uuid.UUID, secondsRemaining int32, traceID string) (domain.NotifyEndingSoonResult, error) {
	var result domain.NotifyEndingSoonResult
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		var title string
		var status domain.AuctionStatus
		var notifiedAt *time.Time
		var currentPrice int64
		err := tx.QueryRow(ctx, `
			SELECT title, status, ending_soon_notified_at, current_price_cents
			FROM auctions WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, auctionID,
		).Scan(&title, &status, &notifiedAt, &currentPrice)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock auction ending soon: %w", err)
		}
		if status != domain.AuctionStatusActive {
			return domain.ErrAuctionNotActive
		}
		if notifiedAt != nil {
			result = domain.NotifyEndingSoonResult{
				AuctionID:       auctionID,
				AlreadyNotified: true,
				NotifiedCount:   0,
			}
			return nil
		}

		if _, err := tx.Exec(ctx, `UPDATE auctions SET ending_soon_notified_at = NOW() WHERE id = $1`, auctionID); err != nil {
			return fmt.Errorf("mark ending_soon_notified_at: %w", err)
		}

		rows, err := tx.Query(ctx, `SELECT DISTINCT bidder_id FROM bids WHERE auction_id = $1`, auctionID)
		if err != nil {
			return fmt.Errorf("query active bidders: %w", err)
		}
		var bidders []uuid.UUID
		for rows.Next() {
			var uid uuid.UUID
			if err := rows.Scan(&uid); err != nil {
				rows.Close()
				return err
			}
			bidders = append(bidders, uid)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, uid := range bidders {
			if err := insertUserNotificationTx(ctx, tx, uid, auctionID, domain.NotificationAuctionEndingSoon,
				fmt.Sprintf("Ending soon: %s", title),
				fmt.Sprintf("Only %ds left on %s (current price %d cents).", secondsRemaining, title, currentPrice),
				map[string]any{"seconds_remaining": secondsRemaining, "new_price_cents": currentPrice},
				"ending_soon:"+auctionID.String()+":"+uid.String(),
				traceID,
			); err != nil {
				return err
			}
		}

		result = domain.NotifyEndingSoonResult{
			AuctionID:       auctionID,
			AlreadyNotified: false,
			NotifiedCount:   int32(len(bidders)),
		}
		if len(bidders) > 0 {
			_, err = tx.Exec(ctx, "SELECT pg_notify('outbox_wakeup', '')")
			return err
		}
		return nil
	})
	if err != nil {
		return domain.NotifyEndingSoonResult{}, err
	}
	return result, nil
}

func (s *Store) CancelAuctionTx(ctx context.Context, auctionID, actorID uuid.UUID, actorRole, idempotencyKey, requestID, ipAddress string) (domain.Auction, error) {
	if err := domain.ValidateIdempotencyKey(idempotencyKey); err != nil {
		return domain.Auction{}, err
	}
	reqHash := domain.CanonicalRequestHash("cancel", auctionID.String(), actorID.String())

	var cancelled domain.Auction
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		replayed, found, err := claimIdempotency[domain.Auction](ctx, tx, "cancel_auction", actorID, idempotencyKey, reqHash)
		if err != nil {
			return err
		}
		if found {
			cancelled = replayed
			return nil
		}

		const lockSQL = `
			SELECT id, seller_id, title, description, condition, currency, starting_price_cents, min_increment_cents,
			       reserve_price_cents, current_price_cents, current_high_bid_id, current_high_bidder_id,
			       bid_count, status, starts_at, original_ends_at, ends_at,
			       anti_snipe_window_seconds, anti_snipe_extend_seconds, max_extensions, extension_count,
			       ending_soon_notified_at, settled_at, version, created_at, updated_at, NOW()
			FROM auctions WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`
		var dbNow time.Time
		err = tx.QueryRow(ctx, lockSQL, auctionID).Scan(
			&cancelled.ID, &cancelled.SellerID, &cancelled.Title, &cancelled.Description, &cancelled.Condition, &cancelled.Currency,
			&cancelled.StartingPriceCents, &cancelled.MinIncrementCents, &cancelled.ReservePriceCents,
			&cancelled.CurrentPriceCents, &cancelled.CurrentHighBidID, &cancelled.CurrentHighBidderID,
			&cancelled.BidCount, &cancelled.Status, &cancelled.StartsAt, &cancelled.OriginalEndsAt, &cancelled.EndsAt,
			&cancelled.AntiSnipeWindowSeconds, &cancelled.AntiSnipeExtendSeconds, &cancelled.MaxExtensions, &cancelled.ExtensionCount,
			&cancelled.EndingSoonNotifiedAt, &cancelled.SettledAt, &cancelled.Version, &cancelled.CreatedAt, &cancelled.UpdatedAt, &dbNow,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock auction cancel: %w", err)
		}
		if cancelled.Status == domain.AuctionStatusSettled || cancelled.Status == domain.AuctionStatusNoBids || cancelled.Status == domain.AuctionStatusCancelled {
			return fmt.Errorf("%w: auction already finalized (%s)", domain.ErrConflict, cancelled.Status)
		}

		if cancelled.CurrentHighBidderID != nil {
			highID := *cancelled.CurrentHighBidderID
			wallets, err := lockWalletsAscending(ctx, tx, []uuid.UUID{highID})
			if err != nil {
				return err
			}
			w := wallets[highID]
			rel := cancelled.CurrentPriceCents
			availAfter, err := domain.CheckedAddInt64(w.AvailableCents, rel)
			if err != nil {
				return err
			}
			if err := updateWalletAndLedger(ctx, tx, highID, &cancelled.ID, cancelled.CurrentHighBidID, domain.LedgerEscrowRelease, rel, -rel, availAfter, w.LockedCents-rel, "cancel_release:"+cancelled.ID.String()); err != nil {
				return err
			}
		}

		cancelled.Status = domain.AuctionStatusCancelled
		cancelled.SettledAt = &dbNow
		cancelled.Version++
		if _, err := tx.Exec(ctx, `UPDATE auctions SET status = 'CANCELLED', settled_at = $2, version = $3 WHERE id = $1`, cancelled.ID, dbNow, cancelled.Version); err != nil {
			return fmt.Errorf("update auction cancelled: %w", err)
		}

		payload, _ := json.Marshal(map[string]any{
			"auction_id":          cancelled.ID.String(),
			"status":              domain.AuctionStatusCancelled,
			"winner_id":           nil,
			"winner_display_name": nil,
			"final_price_cents":   0,
			"total_bids":          cancelled.BidCount,
			"settled_at":          dbNow.UTC().Format(time.RFC3339Nano),
			"version":             cancelled.Version,
		})
		if err := insertOutboxEvent(ctx, tx, "auction", cancelled.ID, "auction_settled", "bidpulse:auction:"+cancelled.ID.String(), payload, requestID); err != nil {
			return err
		}
		if err := recordAuditLogTx(ctx, tx, &actorID, actorRole, "auction.cancel", "auction", &cancelled.ID, map[string]any{
			"previous_price_cents": cancelled.CurrentPriceCents,
		}, requestID, ipAddress); err != nil {
			return err
		}
		if err := completeIdempotency(ctx, tx, "cancel_auction", actorID, idempotencyKey, 200, cancelled); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "SELECT pg_notify('outbox_wakeup', '')")
		return err
	})
	if err != nil {
		return domain.Auction{}, err
	}
	return cancelled, nil
}

func rejectedBidResult(auctionID uuid.UUID, reason bidpulsev1.BidRejectionReason, msg string, a domain.Auction, now time.Time) domain.PlaceBidResult {
	var minNext int64
	if a.ID != uuid.Nil {
		minNext = domain.MinNextBidCents(a)
	}
	return domain.PlaceBidResult{
		Accepted:          false,
		RejectionReason:   reason,
		Message:           msg,
		AuctionID:         auctionID,
		CurrentPriceCents: a.CurrentPriceCents,
		MinNextBidCents:   minNext,
		BidCount:          a.BidCount,
		EndsAt:            a.EndsAt,
		ExtensionCount:    a.ExtensionCount,
		Version:           a.Version,
		ServerTime:        now,
	}
}

func lockWalletsAscending(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]domain.Wallet, error) {
	seen := make(map[uuid.UUID]struct{}, len(ids))
	unique := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	sort.Slice(unique, func(i, j int) bool {
		return unique[i].String() < unique[j].String()
	})

	rows, err := tx.Query(ctx, `
		SELECT user_id, currency, available_cents, locked_cents, version, created_at, updated_at
		FROM wallets
		WHERE user_id = ANY($1)
		ORDER BY user_id ASC
		FOR UPDATE`, unique)
	if err != nil {
		return nil, fmt.Errorf("lock wallets: %w", err)
	}
	defer rows.Close()

	result := make(map[uuid.UUID]domain.Wallet, len(unique))
	for rows.Next() {
		var w domain.Wallet
		if err := rows.Scan(&w.UserID, &w.Currency, &w.AvailableCents, &w.LockedCents, &w.Version, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan locked wallet: %w", err)
		}
		result[w.UserID] = w
	}
	return result, rows.Err()
}

func updateWalletAndLedger(
	ctx context.Context,
	tx pgx.Tx,
	userID uuid.UUID,
	auctionID, bidID *uuid.UUID,
	entryType domain.LedgerEntryType,
	deltaAvail, deltaLocked, availAfter, lockedAfter int64,
	idempotencyKey string,
) error {
	if availAfter < 0 || lockedAfter < 0 {
		return fmt.Errorf("%w: negative wallet balance prevented", domain.ErrInsufficientFunds)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wallets
		SET available_cents = $2, locked_cents = $3, version = version + 1
		WHERE user_id = $1`, userID, availAfter, lockedAfter); err != nil {
		return fmt.Errorf("update wallet: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO wallet_ledger (id, user_id, auction_id, bid_id, entry_type, delta_available_cents, delta_locked_cents, balance_available_after, balance_locked_after, idempotency_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		uuid.New(), userID, auctionID, bidID, string(entryType), deltaAvail, deltaLocked, availAfter, lockedAfter, idempotencyKey,
	); err != nil {
		return fmt.Errorf("insert wallet ledger: %w", err)
	}
	return nil
}

func insertOutboxEvent(
	ctx context.Context,
	tx pgx.Tx,
	aggregateType string,
	aggregateID uuid.UUID,
	eventType, routingKey string,
	payload []byte,
	traceID string,
) error {
	const query = `
		INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, routing_key, payload, trace_id)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6)`
	if _, err := tx.Exec(ctx, query, aggregateType, aggregateID, eventType, routingKey, string(payload), traceID); err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}
	return nil
}

func insertUserNotificationTx(
	ctx context.Context,
	tx pgx.Tx,
	userID, auctionID uuid.UUID,
	notifType domain.NotificationType,
	title, body string,
	metadata map[string]any,
	dedupeKey, traceID string,
) error {
	metaBytes, _ := json.Marshal(metadata)
	if len(metaBytes) == 0 {
		metaBytes = []byte(`{}`)
	}

	var notifID uuid.UUID
	var createdAt time.Time
	err := tx.QueryRow(ctx, `
		INSERT INTO notifications (id, user_id, auction_id, type, title, body, metadata, dedupe_key)
		VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
		ON CONFLICT (dedupe_key) DO NOTHING
		RETURNING id, created_at`,
		uuid.New(), userID, auctionID, string(notifType), title, body, string(metaBytes), dedupeKey,
	).Scan(&notifID, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("insert notification: %w", err)
	}

	var unreadCount int32
	if err := tx.QueryRow(ctx, `SELECT COUNT(*)::int FROM notifications WHERE user_id = $1 AND read_at IS NULL`, userID).Scan(&unreadCount); err != nil {
		return fmt.Errorf("count unread for user notification: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO notification_deliveries (id, notification_id, channel, destination, status, delivered_at)
		VALUES ($1, $2, 'IN_APP', $3, 'DELIVERED', NOW())`,
		uuid.New(), notifID, userID.String(),
	); err != nil {
		return fmt.Errorf("insert in_app delivery: %w", err)
	}

	var email string
	var emailEnabled bool
	var webhookURL *string
	if err := tx.QueryRow(ctx, `
		SELECT u.email::text, COALESCE(p.email_enabled, TRUE), p.webhook_url
		FROM users u
		LEFT JOIN user_notification_preferences p ON p.user_id = u.id
		WHERE u.id = $1`, userID,
	).Scan(&email, &emailEnabled, &webhookURL); err == nil {
		if emailEnabled && email != "" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO notification_deliveries (id, notification_id, channel, destination, status)
				VALUES ($1, $2, 'EMAIL', $3, 'PENDING')`,
				uuid.New(), notifID, email,
			); err != nil {
				return fmt.Errorf("insert email delivery: %w", err)
			}
		}
		if webhookURL != nil && *webhookURL != "" {
			if _, err := tx.Exec(ctx, `
				INSERT INTO notification_deliveries (id, notification_id, channel, destination, status)
				VALUES ($1, $2, 'WEBHOOK', $3, 'PENDING')`,
				uuid.New(), notifID, *webhookURL,
			); err != nil {
				return fmt.Errorf("insert webhook delivery: %w", err)
			}
		}
	}

	wsPayload, _ := json.Marshal(map[string]any{
		"notification_id": notifID.String(),
		"type":            notifType,
		"auction_id":      auctionID.String(),
		"title":           title,
		"body":            body,
		"metadata":        metadata,
		"unread_count":    unreadCount,
		"read_at":         nil,
		"created_at":      createdAt.UTC().Format(time.RFC3339Nano),
	})
	return insertOutboxEvent(ctx, tx, "notification", notifID, "user_notification", "bidpulse:user:"+userID.String(), wsPayload, traceID)
}

// claimIdempotency atomically checks or claims an idempotency key inside a transaction,
// handling concurrent duplicate requests cleanly via ON CONFLICT DO NOTHING + FOR UPDATE.
func claimIdempotency[T any](ctx context.Context, tx pgx.Tx, scope string, actorID uuid.UUID, key string, reqHash []byte) (T, bool, error) {
	var zero T
	tag, err := tx.Exec(ctx, `
		INSERT INTO idempotency_keys (scope, actor_id, idempotency_key, request_hash, status, expires_at)
		VALUES ($1, $2, $3, $4, 'IN_PROGRESS', NOW() + INTERVAL '24 hours')
		ON CONFLICT (scope, actor_id, idempotency_key) DO NOTHING`,
		scope, actorID, key, reqHash,
	)
	if err != nil {
		return zero, false, fmt.Errorf("claim idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return zero, false, nil
	}

	var existingHash []byte
	var status string
	var payload []byte
	err = tx.QueryRow(ctx, `
		SELECT request_hash, status, response_payload
		FROM idempotency_keys
		WHERE scope = $1 AND actor_id = $2 AND idempotency_key = $3
		FOR UPDATE`, scope, actorID, key,
	).Scan(&existingHash, &status, &payload)
	if err != nil {
		return zero, false, fmt.Errorf("query idempotency key: %w", err)
	}
	if !bytes.Equal(existingHash, reqHash) {
		return zero, false, domain.ErrIdempotencyConflict
	}
	if status == "COMPLETED" && len(payload) > 0 {
		var cached T
		if err := json.Unmarshal(payload, &cached); err != nil {
			return zero, false, fmt.Errorf("unmarshal idempotency payload: %w", err)
		}
		return cached, true, nil
	}
	return zero, false, domain.ErrConflict
}

func completeIdempotency(ctx context.Context, tx pgx.Tx, scope string, actorID uuid.UUID, key string, code int, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal idempotency payload: %w", err)
	}
	_, err = tx.Exec(ctx, `
		UPDATE idempotency_keys
		SET status = 'COMPLETED', response_code = $4, response_payload = $5::jsonb
		WHERE scope = $1 AND actor_id = $2 AND idempotency_key = $3`,
		scope, actorID, key, code, string(raw),
	)
	if err != nil {
		return fmt.Errorf("complete idempotency: %w", err)
	}
	return nil
}

// PurgeExpiredAuctionsTx soft-deletes auctions older than olderThan, scrubs potentially
// abusive titles/descriptions/notifications, releases active bidder escrow cleanly, and
// emits outbox events + audit logs inside a single ACID transaction.
func (s *Store) PurgeExpiredAuctionsTx(ctx context.Context, olderThan time.Duration, limit int) ([]domain.PurgedAuction, error) {
	if olderThan <= 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}

	type purgeCandidate struct {
		id              uuid.UUID
		status          domain.AuctionStatus
		currentPrice    int64
		highBidID       *uuid.UUID
		highBidderID    *uuid.UUID
		previousVersion int64
	}

	var purged []domain.PurgedAuction
	err := withTx(ctx, s.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, status, current_price_cents, current_high_bid_id, current_high_bidder_id, version
			FROM auctions
			WHERE deleted_at IS NULL
			  AND created_at <= NOW() - make_interval(secs => $1)
			ORDER BY created_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED`, olderThan.Seconds(), limit)
		if err != nil {
			return fmt.Errorf("select expired auctions: %w", err)
		}
		var candidates []purgeCandidate
		var walletIDs []uuid.UUID
		for rows.Next() {
			var c purgeCandidate
			if scanErr := rows.Scan(&c.id, &c.status, &c.currentPrice, &c.highBidID, &c.highBidderID, &c.previousVersion); scanErr != nil {
				rows.Close()
				return fmt.Errorf("scan expired auction: %w", scanErr)
			}
			candidates = append(candidates, c)
			if c.status != domain.AuctionStatusSettled &&
				c.status != domain.AuctionStatusNoBids &&
				c.status != domain.AuctionStatusCancelled &&
				c.highBidderID != nil &&
				c.currentPrice > 0 {
				walletIDs = append(walletIDs, *c.highBidderID)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if len(candidates) == 0 {
			return nil
		}

		var wallets map[uuid.UUID]domain.Wallet
		if len(walletIDs) > 0 {
			wallets, err = lockWalletsAscending(ctx, tx, walletIDs)
			if err != nil {
				return err
			}
		}

		purged = make([]domain.PurgedAuction, 0, len(candidates))
		for _, c := range candidates {
			var releasedCents int64
			terminal := c.status == domain.AuctionStatusSettled ||
				c.status == domain.AuctionStatusNoBids ||
				c.status == domain.AuctionStatusCancelled
			if !terminal && c.highBidderID != nil && c.currentPrice > 0 {
				w, ok := wallets[*c.highBidderID]
				if !ok {
					return fmt.Errorf("high bidder wallet missing during purge: %w", domain.ErrNotFound)
				}
				availAfter, addErr := domain.CheckedAddInt64(w.AvailableCents, c.currentPrice)
				if addErr != nil {
					return addErr
				}
				lockedAfter := w.LockedCents - c.currentPrice
				if updErr := updateWalletAndLedger(
					ctx, tx, w.UserID, &c.id, c.highBidID, domain.LedgerEscrowRelease,
					c.currentPrice, -c.currentPrice, availAfter, lockedAfter,
					"purge_release:"+c.id.String(),
				); updErr != nil {
					return updErr
				}
				w.AvailableCents = availAfter
				w.LockedCents = lockedAfter
				w.Version++
				wallets[*c.highBidderID] = w
				releasedCents = c.currentPrice

				if _, bidErr := tx.Exec(ctx, `
					UPDATE bids SET status = 'LOST'
					WHERE auction_id = $1 AND status = 'ACCEPTED'`, c.id); bidErr != nil {
					return fmt.Errorf("mark purged auction bids lost: %w", bidErr)
				}
			}

			var newVersion int64
			var newStatus domain.AuctionStatus
			if err := tx.QueryRow(ctx, `
				UPDATE auctions
				SET status = CASE
				        WHEN status IN ('SETTLED', 'NO_BIDS', 'CANCELLED') THEN status
				        ELSE 'CANCELLED'
				    END,
				    title = '[Removed]',
				    description = '',
				    deleted_at = NOW(),
				    version = version + 1
				WHERE id = $1
				RETURNING status, version`, c.id).Scan(&newStatus, &newVersion); err != nil {
				return fmt.Errorf("soft-delete expired auction: %w", err)
			}

			if _, err := tx.Exec(ctx, `
				UPDATE notifications
				SET title = 'Auction removed',
				    body = 'This auction was removed after the retention window.'
				WHERE auction_id = $1`, c.id); err != nil {
				return fmt.Errorf("scrub purged auction notifications: %w", err)
			}

			payload, _ := json.Marshal(map[string]any{
				"auction_id": c.id.String(),
				"status":     newStatus,
				"reason":     "retention_expired",
				"version":    newVersion,
			})
			if err := insertOutboxEvent(ctx, tx, "auction", c.id, "auction_deleted", "bidpulse:auction:"+c.id.String(), payload, ""); err != nil {
				return err
			}
			if err := insertOutboxEvent(ctx, tx, "auction", c.id, "auction_deleted", "bidpulse:lobby", payload, ""); err != nil {
				return err
			}
			if err := recordAuditLogTx(ctx, tx, nil, "system", "auction.auto_purge", "auction", &c.id, map[string]any{
				"previous_status":       c.status,
				"released_escrow_cents": releasedCents,
			}, "", ""); err != nil {
				return err
			}

			purged = append(purged, domain.PurgedAuction{
				ID:                  c.id,
				Version:             newVersion,
				PreviousStatus:      c.status,
				ReleasedEscrowCents: releasedCents,
			})
		}

		_, err = tx.Exec(ctx, "SELECT pg_notify('outbox_wakeup', '')")
		return err
	})
	if err != nil {
		return nil, err
	}
	return purged, nil
}
