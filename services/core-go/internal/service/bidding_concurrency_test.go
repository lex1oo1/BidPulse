package service_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository/memory"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
	"github.com/google/uuid"
)

type recordingPublisher struct {
	mu       sync.Mutex
	failLeft int
	messages map[string][][]byte
}

func newRecordingPublisher(failFirst int) *recordingPublisher {
	return &recordingPublisher{
		failLeft: failFirst,
		messages: make(map[string][][]byte),
	}
}

func (p *recordingPublisher) Publish(_ context.Context, channel string, payload []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failLeft > 0 {
		p.failLeft--
		return errors.New("simulated redis transient outage")
	}
	p.messages[channel] = append(p.messages[channel], payload)
	return nil
}

type recordingEmailSender struct {
	mu   sync.Mutex
	sent []string
}

func (e *recordingEmailSender) Send(_ context.Context, to, subject, _ string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sent = append(e.sent, to+":"+subject)
	return nil
}

func setupTestEnv(t *testing.T) (
	*memory.Store,
	*service.AuthService,
	*service.AuctionService,
	*service.WalletService,
	*service.NotificationService,
) {
	t.Helper()
	store := memory.NewStore()
	pepper := []byte("0123456789abcdef0123456789abcdef")
	encKey := []byte("abcdef0123456789abcdef0123456789")
	metrics := observability.NewMetrics()
	auth := service.NewAuthService(store, security.NewMemoryWSTicketStore(), pepper, time.Hour, 30*time.Second)
	auctions := service.NewAuctionService(store, store, metrics)
	wallets := service.NewWalletService(store)
	notifs := service.NewNotificationService(store, encKey)
	return store, auth, auctions, wallets, notifs
}

func TestConcurrentBiddingEscrowConservation(t *testing.T) {
	ctx := context.Background()
	store, auth, auctions, wallets, notifs := setupTestEnv(t)

	sellerRes, err := auth.Register(ctx, "seller@bidpulse.test", "Seller", "seller-strong-password-123", domain.RoleAdmin, 0, nil, "")
	if err != nil {
		t.Fatalf("register seller: %v", err)
	}

	const bidderCount = 10
	const initialBalance int64 = 100_000
	bidders := make([]uuid.UUID, bidderCount)
	for i := 0; i < bidderCount; i++ {
		res, err := auth.Register(ctx, fmt.Sprintf("bidder%d@bidpulse.test", i), fmt.Sprintf("Bidder %d", i), "bidder-strong-password-123", domain.RoleBidder, initialBalance, nil, "")
		if err != nil {
			t.Fatalf("register bidder %d: %v", i, err)
		}
		bidders[i] = res.User.ID
	}

	now := time.Now().UTC()
	auction, err := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID:               sellerRes.User.ID,
		Title:                  "Vintage Leica M3",
		Condition:              domain.ConditionExcellent,
		Currency:               "USD",
		StartingPriceCents:     1_000,
		MinIncrementCents:      100,
		StartsAt:               now.Add(-time.Minute),
		EndsAt:                 now.Add(5 * time.Minute),
		AntiSnipeWindowSeconds: 10,
		AntiSnipeExtendSeconds: 15,
		MaxExtensions:          20,
		IdempotencyKey:         "create-auction-test-key-0001",
	})
	if err != nil {
		t.Fatalf("create auction: %v", err)
	}

	// Launch 50 concurrent goroutines submitting ascending bids across 10 bidders.
	const totalWorkers = 50
	var acceptedCount atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < totalWorkers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			bidderID := bidders[idx%bidderCount]
			amount := int64(1_000 + (idx+1)*200)
			res, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
				AuctionID:      auction.ID,
				BidderID:       bidderID,
				AmountCents:    amount,
				IdempotencyKey: fmt.Sprintf("concurrent-bid-key-%04d-abcdef", idx),
				TraceID:        fmt.Sprintf("trace-%d", idx),
			})
			if err != nil {
				t.Errorf("unexpected error on bid %d: %v", idx, err)
				return
			}
			if res.Accepted {
				acceptedCount.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if acceptedCount.Load() == 0 {
		t.Fatal("expected at least one accepted bid")
	}

	finalAuction, err := auctions.GetAuctionState(ctx, auction.ID)
	if err != nil {
		t.Fatalf("get final auction: %v", err)
	}
	if finalAuction.BidCount != acceptedCount.Load() {
		t.Fatalf("bid count mismatch: auction=%d accepted=%d", finalAuction.BidCount, acceptedCount.Load())
	}
	if finalAuction.CurrentHighBidderID == nil {
		t.Fatal("expected high bidder to be set")
	}

	// Verify exact escrow conservation for EVERY bidder & double-entry ledger consistency.
	var totalLockedAcrossBidders int64
	for _, bID := range bidders {
		w, err := wallets.GetWallet(ctx, bID)
		if err != nil {
			t.Fatalf("get wallet %s: %v", bID, err)
		}
		if w.AvailableCents+w.LockedCents != initialBalance {
			t.Fatalf("balance conservation violated for %s: avail=%d locked=%d", bID, w.AvailableCents, w.LockedCents)
		}
		if bID == *finalAuction.CurrentHighBidderID {
			if w.LockedCents != finalAuction.CurrentPriceCents {
				t.Fatalf("high bidder locked mismatch: locked=%d price=%d", w.LockedCents, finalAuction.CurrentPriceCents)
			}
		} else if w.LockedCents != 0 {
			t.Fatalf("outbid bidder %s still has locked=%d", bID, w.LockedCents)
		}
		totalLockedAcrossBidders += w.LockedCents

		ledger, err := wallets.ListLedger(ctx, bID, 200)
		if err != nil {
			t.Fatalf("list ledger: %v", err)
		}
		var sumAvail, sumLocked int64
		for _, entry := range ledger {
			sumAvail += entry.DeltaAvailableCents
			sumLocked += entry.DeltaLockedCents
		}
		if sumAvail != w.AvailableCents || sumLocked != w.LockedCents {
			t.Fatalf("ledger mismatch for %s: sum=(%d,%d) wallet=(%d,%d)", bID, sumAvail, sumLocked, w.AvailableCents, w.LockedCents)
		}
	}
	if totalLockedAcrossBidders != finalAuction.CurrentPriceCents {
		t.Fatalf("total locked=%d != current price=%d", totalLockedAcrossBidders, finalAuction.CurrentPriceCents)
	}

	// Every outbid (BidCount - 1) must have generated an OUTBID notification.
	var totalOutbidNotifs int
	for _, bID := range bidders {
		items, _, err := notifs.ListByUser(ctx, bID, false, 100)
		if err != nil {
			t.Fatalf("list notifs: %v", err)
		}
		for _, n := range items {
			if n.Type == domain.NotificationOutbid {
				totalOutbidNotifs++
			}
		}
	}
	if int32(totalOutbidNotifs) != finalAuction.BidCount-1 {
		t.Fatalf("expected %d OUTBID notifications, got %d", finalAuction.BidCount-1, totalOutbidNotifs)
	}
	_ = store
}

func TestIdempotencyReplayAndConflict(t *testing.T) {
	ctx := context.Background()
	_, auth, auctions, wallets, _ := setupTestEnv(t)

	seller, _ := auth.Register(ctx, "seller2@bidpulse.test", "Seller", "seller-strong-password-123", domain.RoleAdmin, 0, nil, "")
	bidder, _ := auth.Register(ctx, "bidder@bidpulse.test", "Bidder", "bidder-strong-password-123", domain.RoleBidder, 50_000, nil, "")

	now := time.Now().UTC()
	auction, _ := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID: seller.User.ID, Title: "Omega Speedmaster", Condition: domain.ConditionMint, Currency: "USD",
		StartingPriceCents: 1_000, MinIncrementCents: 100, StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour),
		IdempotencyKey: "create-omega-idemp-key-0001",
	})

	key := "place-bid-idemp-key-000001"
	res1, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
		AuctionID: auction.ID, BidderID: bidder.User.ID, AmountCents: 2_000, IdempotencyKey: key,
	})
	if err != nil || !res1.Accepted {
		t.Fatalf("first bid failed: res=%+v err=%v", res1, err)
	}

	// Replay with identical payload returns same bid_id and does NOT double-debit wallet.
	res2, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
		AuctionID: auction.ID, BidderID: bidder.User.ID, AmountCents: 2_000, IdempotencyKey: key,
	})
	if err != nil || !res2.Accepted || res2.BidID != res1.BidID {
		t.Fatalf("expected idempotent replay, got res=%+v err=%v", res2, err)
	}

	w, _ := wallets.GetWallet(ctx, bidder.User.ID)
	if w.AvailableCents != 48_000 || w.LockedCents != 2_000 {
		t.Fatalf("wallet double-debited on idempotent replay: %+v", w)
	}

	// Reuse same key with different amount -> IDEMPOTENCY_CONFLICT.
	res3, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
		AuctionID: auction.ID, BidderID: bidder.User.ID, AmountCents: 2_500, IdempotencyKey: key,
	})
	if err != nil || res3.Accepted || res3.RejectionReason != bidpulsev1.BidRejectionReason_BID_REJECTION_REASON_IDEMPOTENCY_CONFLICT {
		t.Fatalf("expected IDEMPOTENCY_CONFLICT, got res=%+v err=%v", res3, err)
	}
}

func TestAntiSnipingSettlementAndOutboxRelay(t *testing.T) {
	ctx := context.Background()
	store, auth, auctions, wallets, notifs := setupTestEnv(t)

	seller, _ := auth.Register(ctx, "seller3@bidpulse.test", "Seller", "seller-strong-password-123", domain.RoleAdmin, 0, nil, "")
	b1, _ := auth.Register(ctx, "b1@bidpulse.test", "Alice", "bidder-strong-password-123", domain.RoleBidder, 20_000, nil, "")
	b2, _ := auth.Register(ctx, "b2@bidpulse.test", "Bob", "bidder-strong-password-123", domain.RoleBidder, 20_000, nil, "")

	var webhookHits atomic.Int32
	var webhookSig atomic.Value
	whServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookSig.Store(r.Header.Get("X-BidPulse-Signature-256"))
		_, _ = io.ReadAll(r.Body)
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer whServer.Close()

	secret := "whsec_" + uuid.NewString()
	notifs.SetAllowLocalWebhooks(true)
	_, err := notifs.UpdatePreferences(ctx, b1.User.ID, nil, &whServer.URL, false, &secret)
	if err != nil {
		t.Fatalf("update prefs: %v", err)
	}

	now := time.Now().UTC()
	auction, _ := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID: seller.User.ID, Title: "Rare Mechanical Keyboard", Condition: domain.ConditionGood, Currency: "USD",
		StartingPriceCents: 1_000, MinIncrementCents: 100,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(8 * time.Second),
		AntiSnipeWindowSeconds: 10, AntiSnipeExtendSeconds: 15, MaxExtensions: 5,
		IdempotencyKey: "create-kbd-idemp-key-0001",
	})

	// Bid inside 10s anti-snipe window extends auction by +15s.
	r1, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
		AuctionID: auction.ID, BidderID: b1.User.ID, AmountCents: 1_500, IdempotencyKey: "bid-1-anti-snipe-00001",
	})
	if err != nil || !r1.Accepted || !r1.Extended || r1.ExtensionCount != 1 {
		t.Fatalf("expected anti-snipe extension, got %+v err=%v", r1, err)
	}

	// Outbid by b2
	r2, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
		AuctionID: auction.ID, BidderID: b2.User.ID, AmountCents: 2_000, IdempotencyKey: "bid-2-anti-snipe-00002",
	})
	if err != nil || !r2.Accepted {
		t.Fatalf("second bid failed: %+v err=%v", r2, err)
	}

	// Notify ending soon once (second call reports AlreadyNotified)
	es1, err := auctions.NotifyEndingSoon(ctx, auction.ID, 60, "trace-es")
	if err != nil || es1.AlreadyNotified || es1.NotifiedCount != 2 {
		t.Fatalf("expected 2 ending-soon notifications, got %+v err=%v", es1, err)
	}
	es2, err := auctions.NotifyEndingSoon(ctx, auction.ID, 60, "trace-es-2")
	if err != nil || !es2.AlreadyNotified {
		t.Fatalf("expected second ending-soon call to be idempotent, got %+v err=%v", es2, err)
	}

	// Advance clock past ends_at and settle auction
	store.SetClockOffset(30 * time.Second)
	settled, err := auctions.SettleAuction(ctx, auction.ID, "settle-kbd-idemp-key-001", "trace-settle")
	if err != nil {
		t.Fatalf("settle auction: %v", err)
	}
	if settled.Status != domain.AuctionStatusSettled || *settled.WinnerID != b2.User.ID || settled.FinalPriceCents != 2_000 {
		t.Fatalf("unexpected settlement result: %+v", settled)
	}

	// Winner wallet captured; seller credited; loser released
	wb2, _ := wallets.GetWallet(ctx, b2.User.ID)
	wb1, _ := wallets.GetWallet(ctx, b1.User.ID)
	wseller, _ := wallets.GetWallet(ctx, seller.User.ID)
	if wb2.AvailableCents != 18_000 || wb2.LockedCents != 0 {
		t.Fatalf("unexpected winner wallet: %+v", wb2)
	}
	if wb1.AvailableCents != 20_000 || wb1.LockedCents != 0 {
		t.Fatalf("unexpected loser wallet: %+v", wb1)
	}
	if wseller.AvailableCents != 2_000 {
		t.Fatalf("unexpected seller wallet: %+v", wseller)
	}

	// Outbox relay handles transient failure + retries + emails + signed webhook
	pub := newRecordingPublisher(1)
	emails := &recordingEmailSender{}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	encKey := []byte("abcdef0123456789abcdef0123456789")
	relay := service.NewOutboxRelay(store, nil, pub, emails, encKey, true, logger, observability.NewMetrics())
	relay.SetHTTPClient(whServer.Client())

	// Run first pass (first event fails once and schedules backoff, remaining publish)
	if err := relay.ProcessOnce(ctx); err != nil {
		t.Fatalf("relay pass 1: %v", err)
	}
	store.SetClockOffset(45 * time.Second)
	if err := relay.ProcessOnce(ctx); err != nil {
		t.Fatalf("relay pass 2: %v", err)
	}

	pending, _ := store.CountPending(ctx)
	if pending != 0 {
		t.Fatalf("expected 0 pending outbox events after retry, got %d", pending)
	}
	if len(emails.sent) == 0 {
		t.Fatal("expected email notifications to be dispatched")
	}
	if webhookHits.Load() == 0 {
		t.Fatal("expected signed webhook notification to be delivered")
	}
	if sig, _ := webhookSig.Load().(string); sig == "" {
		t.Fatal("expected X-BidPulse-Signature-256 header on webhook")
	}
}

func TestReservePriceNotMetReleasesEscrow(t *testing.T) {
	ctx := context.Background()
	store, auth, auctions, wallets, _ := setupTestEnv(t)

	seller, err := auth.Register(ctx, "reserve-seller@bidpulse.test", "Seller", "seller-strong-password-123", domain.RoleAdmin, 0, nil, "")
	if err != nil {
		t.Fatalf("register seller: %v", err)
	}
	bidder, err := auth.Register(ctx, "reserve-bidder@bidpulse.test", "Bidder", "bidder-strong-password-123", domain.RoleBidder, 20_000, nil, "")
	if err != nil {
		t.Fatalf("register bidder: %v", err)
	}

	now := time.Now().UTC()
	reserve := int64(5_000)
	auction, err := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID:           seller.User.ID,
		Title:              "Reserve Watch",
		Condition:          domain.ConditionMint,
		Currency:           "USD",
		StartingPriceCents: 1_000,
		MinIncrementCents:  100,
		ReservePriceCents:  &reserve,
		StartsAt:           now.Add(-time.Minute),
		EndsAt:             now.Add(20 * time.Second),
		IdempotencyKey:     "create-reserve-idemp-key-01",
	})
	if err != nil {
		t.Fatalf("create auction: %v", err)
	}

	bidRes, err := auctions.PlaceBid(ctx, domain.PlaceBidInput{
		AuctionID: auction.ID, BidderID: bidder.User.ID, AmountCents: 2_000, IdempotencyKey: "reserve-bid-key-0001",
	})
	if err != nil || !bidRes.Accepted {
		t.Fatalf("place bid below reserve: res=%+v err=%v", bidRes, err)
	}

	store.SetClockOffset(30 * time.Second)
	settled, err := auctions.SettleAuction(ctx, auction.ID, "settle-reserve-idemp-key-01", "trace-reserve")
	if err != nil {
		t.Fatalf("settle reserve auction: %v", err)
	}
	if settled.Status != domain.AuctionStatusNoBids || settled.WinnerID != nil {
		t.Fatalf("expected NO_BIDS without winner when reserve unmet, got %+v", settled)
	}

	wb, _ := wallets.GetWallet(ctx, bidder.User.ID)
	ws, _ := wallets.GetWallet(ctx, seller.User.ID)
	if wb.AvailableCents != 20_000 || wb.LockedCents != 0 {
		t.Fatalf("expected bidder escrow to be released, got %+v", wb)
	}
	if ws.AvailableCents != 0 {
		t.Fatalf("expected seller proceeds to remain 0, got %+v", ws)
	}
}

func TestDepositIdempotencyAndConflict(t *testing.T) {
	ctx := context.Background()
	_, auth, _, wallets, _ := setupTestEnv(t)

	user, err := auth.Register(ctx, "deposit@bidpulse.test", "Depositor", "depositor-strong-pass-123", domain.RoleBidder, 1_000, nil, "")
	if err != nil {
		t.Fatalf("register user: %v", err)
	}

	key := "deposit-idemp-key-00001"
	w1, err := wallets.Deposit(ctx, user.User.ID, 2_500, key)
	if err != nil || w1.AvailableCents != 3_500 {
		t.Fatalf("first deposit failed: w=%+v err=%v", w1, err)
	}

	w2, err := wallets.Deposit(ctx, user.User.ID, 2_500, key)
	if err != nil || w2.AvailableCents != 3_500 {
		t.Fatalf("idempotent deposit replay failed or double-credited: w=%+v err=%v", w2, err)
	}

	if _, err := wallets.Deposit(ctx, user.User.ID, 5_000, key); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict on reused deposit key with new amount, got %v", err)
	}
}
