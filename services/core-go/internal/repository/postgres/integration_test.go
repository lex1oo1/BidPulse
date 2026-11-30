package postgres_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository/postgres"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/google/uuid"
)

func TestPostgresConcurrentBiddingIntegration(t *testing.T) {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("skipping PostgreSQL integration test: TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(ctx, dbURL)
	if err != nil {
		t.Fatalf("connect test postgres: %v", err)
	}
	defer pool.Close()

	store := postgres.NewStore(pool)
	pwHash, _ := security.HashPassword("integration-strong-password-123")

	seller, err := store.CreateWithWallet(ctx, domain.User{
		ID: uuid.New(), Email: fmt.Sprintf("pg-seller-%s@bidpulse.test", uuid.NewString()[:8]),
		DisplayName: "PGSeller", PasswordHash: pwHash, Role: domain.RoleAdmin, IsActive: true,
	}, "USD", 0)
	if err != nil {
		t.Fatalf("create seller: %v", err)
	}

	const biddersCount = 5
	const initialBal int64 = 50_000
	bidders := make([]uuid.UUID, biddersCount)
	for i := 0; i < biddersCount; i++ {
		u, err := store.CreateWithWallet(ctx, domain.User{
			ID: uuid.New(), Email: fmt.Sprintf("pg-bidder-%d-%s@bidpulse.test", i, uuid.NewString()[:8]),
			DisplayName: fmt.Sprintf("PGBidder%d", i), PasswordHash: pwHash, Role: domain.RoleBidder, IsActive: true,
		}, "USD", initialBal)
		if err != nil {
			t.Fatalf("create bidder %d: %v", i, err)
		}
		bidders[i] = u.ID
	}

	now := time.Now().UTC()
	auction, err := store.Create(ctx, domain.CreateAuctionInput{
		SellerID: seller.ID, Title: "PG Lock Test Auction", Description: "No description provided", Condition: domain.ConditionGood, Currency: "USD",
		StartingPriceCents: 1_000, MinIncrementCents: 100,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(5 * time.Minute),
		AntiSnipeWindowSeconds: 10, AntiSnipeExtendSeconds: 15, MaxExtensions: 10,
		IdempotencyKey: "pg-create-" + uuid.NewString(),
	})
	if err != nil {
		t.Fatalf("create auction: %v", err)
	}

	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := store.PlaceBidTx(ctx, domain.PlaceBidInput{
				AuctionID:      auction.ID,
				BidderID:       bidders[idx%biddersCount],
				AmountCents:    int64(1_000 + (idx+1)*200),
				IdempotencyKey: fmt.Sprintf("pg-bid-%s-%02d", auction.ID.String()[:8], idx),
			})
			if err != nil {
				t.Errorf("PlaceBidTx %d error: %v", idx, err)
				return
			}
			if res.Accepted {
				accepted.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if accepted.Load() == 0 {
		t.Fatal("expected accepted bids")
	}

	finalA, err := store.GetAuctionByID(ctx, auction.ID)
	if err != nil {
		t.Fatalf("get final auction: %v", err)
	}
	for _, bID := range bidders {
		w, err := store.GetByUserID(ctx, bID)
		if err != nil {
			t.Fatalf("get wallet: %v", err)
		}
		if w.AvailableCents+w.LockedCents != initialBal {
			t.Fatalf("escrow conservation violated: %+v", w)
		}
	}
	if finalA.BidCount != accepted.Load() {
		t.Fatalf("bid count mismatch: %d vs %d", finalA.BidCount, accepted.Load())
	}
}
