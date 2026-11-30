package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
)

func TestAuctionCleanerPurgesScrubsAndReleasesEscrow(t *testing.T) {
	ctx := context.Background()
	store, auth, auctions, wallets, notifs := setupTestEnv(t)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	metrics := observability.NewMetrics()
	cleaner := service.NewAuctionCleaner(store, 15*time.Minute, time.Minute, logger, metrics)

	seller, err := auth.Register(ctx, "cleaner-seller@bidpulse.test", "Seller", "seller-strong-password-123", domain.RoleAdmin, 0, nil, "")
	if err != nil {
		t.Fatalf("register seller: %v", err)
	}
	bidder, err := auth.Register(ctx, "cleaner-bidder@bidpulse.test", "Bidder", "bidder-strong-password-123", domain.RoleBidder, 50_000, nil, "")
	if err != nil {
		t.Fatalf("register bidder: %v", err)
	}

	now := time.Now().UTC()
	// Two expired active auctions led by the same bidder, one with profanity.
	expiredA, err := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID:           seller.User.ID,
		Title:              "Bad Profanity Spam Title 1",
		Description:        "Abusive bot-fleet description",
		Condition:          domain.ConditionGood,
		Currency:           "USD",
		StartingPriceCents: 1_000,
		MinIncrementCents:  100,
		StartsAt:           now.Add(-time.Minute),
		EndsAt:             now.Add(30 * time.Minute),
		IdempotencyKey:     "cleaner-create-exp-a-0001",
	})
	if err != nil {
		t.Fatalf("create expired A: %v", err)
	}
	expiredB, err := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID:           seller.User.ID,
		Title:              "Bad Profanity Spam Title 2",
		Condition:          domain.ConditionGood,
		Currency:           "USD",
		StartingPriceCents: 2_000,
		MinIncrementCents:  100,
		StartsAt:           now.Add(-time.Minute),
		EndsAt:             now.Add(30 * time.Minute),
		IdempotencyKey:     "cleaner-create-exp-b-0001",
	})
	if err != nil {
		t.Fatalf("create expired B: %v", err)
	}
	expiredSettled, err := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID:           seller.User.ID,
		Title:              "Settled Spam Auction",
		Condition:          domain.ConditionFair,
		Currency:           "USD",
		StartingPriceCents: 1_500,
		MinIncrementCents:  100,
		StartsAt:           now.Add(-time.Minute),
		EndsAt:             now.Add(5 * time.Minute),
		IdempotencyKey:     "cleaner-create-exp-s-0001",
	})
	if err != nil {
		t.Fatalf("create settled auction: %v", err)
	}

	for idx, aid := range []struct {
		id     domain.Auction
		amount int64
		key    string
	}{
		{expiredA, 3_000, "cleaner-bid-exp-a-0001"},
		{expiredB, 4_000, "cleaner-bid-exp-b-0001"},
		{expiredSettled, 2_500, "cleaner-bid-exp-s-0001"},
	} {
		res, bidErr := auctions.PlaceBid(ctx, domain.PlaceBidInput{
			AuctionID:      aid.id.ID,
			BidderID:       bidder.User.ID,
			AmountCents:    aid.amount,
			IdempotencyKey: aid.key,
		})
		if bidErr != nil || !res.Accepted {
			t.Fatalf("bid %d failed: res=%+v err=%v", idx, res, bidErr)
		}
	}

	if _, esErr := auctions.NotifyEndingSoon(ctx, expiredA.ID, 60, "trace-clean"); esErr != nil {
		t.Fatalf("notify ending soon: %v", esErr)
	}

	// Settle expiredSettled after 6 minutes (under 15m TTL)
	store.SetClockOffset(6 * time.Minute)
	if _, settleErr := auctions.SettleAuction(ctx, expiredSettled.ID, "cleaner-settle-key-0001", "trace-settle"); settleErr != nil {
		t.Fatalf("settle auction: %v", settleErr)
	}

	// Create a fresh auction at +10m (must survive the 15m cutoff when checked at +16m)
	freshNow := time.Now().UTC().Add(10 * time.Minute)
	freshAuction, err := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID:           seller.User.ID,
		Title:              "Fresh Auction Inside Window",
		Condition:          domain.ConditionMint,
		Currency:           "USD",
		StartingPriceCents: 5_000,
		MinIncrementCents:  500,
		StartsAt:           freshNow.Add(-time.Minute),
		EndsAt:             freshNow.Add(30 * time.Minute),
		IdempotencyKey:     "cleaner-create-fresh-0001",
	})
	if err != nil {
		t.Fatalf("create fresh auction: %v", err)
	}

	// Advance clock to +16m: the 3 early auctions are >=16m old; freshAuction is ~6m old.
	store.SetClockOffset(16 * time.Minute)
	purgedCount, err := cleaner.PurgeOnce(ctx)
	if err != nil {
		t.Fatalf("PurgeOnce: %v", err)
	}
	if purgedCount != 3 {
		t.Fatalf("expected 3 purged auctions, got %d", purgedCount)
	}

	// Purged auctions are hidden from read/bid APIs; fresh auction remains accessible.
	for _, gone := range []domain.Auction{expiredA, expiredB, expiredSettled} {
		if _, err := auctions.GetAuctionState(ctx, gone.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("expected ErrNotFound for purged auction %s, got %v", gone.ID, err)
		}
		bidRes, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
			AuctionID:      gone.ID,
			BidderID:       bidder.User.ID,
			AmountCents:    9_999,
			IdempotencyKey: "post-purge-bid-key-" + gone.ID.String()[:8],
		})
		if err != nil || bidRes.Accepted || bidRes.RejectionReason != bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_AUCTION_NOT_FOUND {
			t.Fatalf("expected AUCTION_NOT_FOUND on purged auction, got res=%+v err=%v", bidRes, err)
		}
	}

	if _, err := auctions.GetAuctionState(ctx, freshAuction.ID); err != nil {
		t.Fatalf("expected fresh auction to remain visible, got %v", err)
	}
	listed, err := auctions.ListAuctions(ctx, nil, 50)
	if err != nil || len(listed) != 1 || listed[0].ID != freshAuction.ID {
		t.Fatalf("expected only fresh auction in ListAuctions, got %+v err=%v", listed, err)
	}

	// Active escrow released cleanly (3_000 + 4_000 = 7_000 returned); settled 2_500 remained spent -> 47_500 available, 0 locked.
	wb, err := wallets.GetWallet(ctx, bidder.User.ID)
	if err != nil {
		t.Fatalf("get bidder wallet: %v", err)
	}
	if wb.AvailableCents != 47_500 || wb.LockedCents != 0 {
		t.Fatalf("unexpected bidder wallet after purge: %+v", wb)
	}

	// Notification titles/bodies for purged auctions are scrubbed of profanity.
	userNotifs, _, err := notifs.ListByUser(ctx, bidder.User.ID, false, 20)
	if err != nil {
		t.Fatalf("list notifications: %v", err)
	}
	for _, n := range userNotifs {
		if n.Title != "Auction removed" {
			t.Fatalf("expected scrubbed notification title, got %q", n.Title)
		}
	}

	// Verify audit trail recorded auction.auto_purge entries.
	audits, err := store.ListRecent(ctx, 20)
	if err != nil {
		t.Fatalf("list audit logs: %v", err)
	}
	purgeAudits := 0
	for _, a := range audits {
		if a.Action == "auction.auto_purge" {
			purgeAudits++
		}
	}
	if purgeAudits != 3 {
		t.Fatalf("expected 3 auction.auto_purge audit logs, got %d", purgeAudits)
	}

	// Idempotent second pass purges 0.
	secondCount, err := cleaner.PurgeOnce(ctx)
	if err != nil || secondCount != 0 {
		t.Fatalf("expected 0 purged on second pass, got %d err=%v", secondCount, err)
	}
}
