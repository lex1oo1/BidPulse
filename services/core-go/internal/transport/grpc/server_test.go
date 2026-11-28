package grpctransport_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	bidpulsev1 "github.com/bidpulse/bidpulse/contracts/gen/go/bidpulse/v1"
	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository/memory"
	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/bidpulse/bidpulse/services/core-go/internal/service"
	grpctransport "github.com/bidpulse/bidpulse/services/core-go/internal/transport/grpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestAuctionServiceGRPC(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore()
	metrics := observability.NewMetrics()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	auth := service.NewAuthService(store, security.NewMemoryWSTicketStore(), []byte("0123456789abcdef0123456789abcdef"), time.Hour, 30*time.Second)
	auctions := service.NewAuctionService(store, store, metrics)

	lis := bufconn.Listen(1024 * 1024)
	gs := grpctransport.NewGRPCServer(grpctransport.NewServer(auctions, auth, logger, metrics))
	go func() {
		_ = gs.Serve(lis)
	}()
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient(
		"passthrough://bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	client := bidpulsev1.NewAuctionServiceClient(conn)

	seller, _ := auth.Register(ctx, "seller@grpc.test", "Seller", "seller-strong-password-123", domain.RoleAdmin, 0, nil, "")
	bidder, _ := auth.Register(ctx, "bidder@grpc.test", "BidderOne", "bidder-strong-password-123", domain.RoleBidder, 10_000, nil, "")

	ticket, err := auth.IssueWSTicket(ctx, bidder.User)
	if err != nil {
		t.Fatalf("issue ticket: %v", err)
	}

	// VerifySession succeeds once, fails second time
	v1, err := client.VerifySession(ctx, &bidpulsev1.VerifySessionRequest{WsTicket: ticket.Ticket})
	if err != nil || !v1.Valid || v1.UserId != bidder.User.ID.String() {
		t.Fatalf("expected valid ticket on first check, got %+v err=%v", v1, err)
	}
	v2, err := client.VerifySession(ctx, &bidpulsev1.VerifySessionRequest{WsTicket: ticket.Ticket})
	if err != nil || v2.Valid {
		t.Fatalf("expected consumed ticket to be invalid on replay, got %+v err=%v", v2, err)
	}

	now := time.Now().UTC()
	auction, _ := auctions.CreateAuction(ctx, domain.CreateAuctionInput{
		SellerID: seller.User.ID, Title: "gRPC Test Auction", Condition: domain.ConditionExcellent, Currency: "USD",
		StartingPriceCents: 1_000, MinIncrementCents: 100,
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(5 * time.Second),
		AntiSnipeWindowSeconds: 10, AntiSnipeExtendSeconds: 15, MaxExtensions: 5,
		IdempotencyKey: "grpc-create-auction-0001",
	})

	stateResp, err := client.GetAuctionState(ctx, &bidpulsev1.GetAuctionStateRequest{AuctionId: auction.ID.String()})
	if err != nil || stateResp.Auction.Title != "gRPC Test Auction" {
		t.Fatalf("GetAuctionState failed: %+v err=%v", stateResp, err)
	}

	activeResp, err := client.ListActiveAuctions(ctx, &bidpulsev1.ListActiveAuctionsRequest{PageSize: 10})
	if err != nil || len(activeResp.Auctions) != 1 {
		t.Fatalf("ListActiveAuctions failed: %+v err=%v", activeResp, err)
	}

	bidResp, err := client.PlaceBid(ctx, &bidpulsev1.PlaceBidRequest{
		AuctionId:      auction.ID.String(),
		BidderId:       bidder.User.ID.String(),
		AmountCents:    1_500,
		IdempotencyKey: "grpc-place-bid-key-00001",
	})
	if err != nil || !bidResp.Accepted || !bidResp.Extended || bidResp.Version != 2 {
		t.Fatalf("PlaceBid failed: %+v err=%v", bidResp, err)
	}

	esResp, err := client.NotifyEndingSoon(ctx, &bidpulsev1.NotifyEndingSoonRequest{
		AuctionId:        auction.ID.String(),
		SecondsRemaining: 60,
	})
	if err != nil || esResp.NotifiedCount != 1 {
		t.Fatalf("NotifyEndingSoon failed: %+v err=%v", esResp, err)
	}

	store.SetClockOffset(30 * time.Second)
	settleResp, err := client.SettleAuction(ctx, &bidpulsev1.SettleAuctionRequest{
		AuctionId:      auction.ID.String(),
		IdempotencyKey: "grpc-settle-auction-0001",
	})
	if err != nil || settleResp.Status != bidpulsev1.AuctionStatus_AUCTION_STATUS_SETTLED || settleResp.FinalPriceCents != 1_500 {
		t.Fatalf("SettleAuction failed: %+v err=%v", settleResp, err)
	}
}

func TestAuctionServiceGRPCAuthEnforcement(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore()
	metrics := observability.NewMetrics()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	auth := service.NewAuthService(store, security.NewMemoryWSTicketStore(), []byte("0123456789abcdef0123456789abcdef"), time.Hour, 30*time.Second)
	auctions := service.NewAuctionService(store, store, metrics)

	lis := bufconn.Listen(1024 * 1024)
	const expectedToken = "super-secret-grpc-token-0123456789abcdef"
	gs := grpctransport.NewGRPCServerWithOptions(
		grpctransport.NewServer(auctions, auth, logger, metrics),
		grpctransport.ServerOptions{AuthToken: expectedToken},
	)
	go func() {
		_ = gs.Serve(lis)
	}()
	t.Cleanup(gs.Stop)

	conn, err := grpc.NewClient(
		"passthrough://bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	client := bidpulsev1.NewAuctionServiceClient(conn)

	// Missing authorization metadata -> Unauthenticated
	_, err = client.ListActiveAuctions(ctx, &bidpulsev1.ListActiveAuctionsRequest{PageSize: 10})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated without token, got %v", err)
	}

	// Wrong authorization token -> Unauthenticated
	badCtx := metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer wrong-token"))
	_, err = client.ListActiveAuctions(badCtx, &bidpulsev1.ListActiveAuctionsRequest{PageSize: 10})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("expected Unauthenticated with wrong token, got %v", err)
	}

	// Valid Bearer token -> succeeds
	okCtx := metadata.NewOutgoingContext(ctx, metadata.Pairs("authorization", "Bearer "+expectedToken))
	resp, err := client.ListActiveAuctions(okCtx, &bidpulsev1.ListActiveAuctionsRequest{PageSize: 10})
	if err != nil || resp == nil {
		t.Fatalf("expected authorized ListActiveAuctions to succeed, got resp=%v err=%v", resp, err)
	}
}
