package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
	"github.com/google/uuid"
)

type AuctionService struct {
	auctions repository.AuctionRepository
	bidding  repository.BiddingEngine
	metrics  *observability.Metrics
}

func NewAuctionService(auctions repository.AuctionRepository, bidding repository.BiddingEngine, metrics *observability.Metrics) *AuctionService {
	return &AuctionService{
		auctions: auctions,
		bidding:  bidding,
		metrics:  metrics,
	}
}

func (s *AuctionService) CreateAuction(ctx context.Context, input domain.CreateAuctionInput) (domain.Auction, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)
	if input.Description == "" {
		input.Description = domain.DefaultAuctionDescription
	}
	if utf8.RuneCountInString(input.Description) > domain.MaxAuctionDescriptionLen {
		return domain.Auction{}, fmt.Errorf("%w: description must be at most %d characters", domain.ErrInvalidInput, domain.MaxAuctionDescriptionLen)
	}
	input.Condition = domain.AuctionCondition(strings.TrimSpace(string(input.Condition)))
	if err := domain.ValidateAuctionCondition(input.Condition); err != nil {
		return domain.Auction{}, err
	}
	if utf8.RuneCountInString(input.Title) < 3 || utf8.RuneCountInString(input.Title) > 200 {
		return domain.Auction{}, fmt.Errorf("%w: title must be 3-200 characters", domain.ErrInvalidInput)
	}
	if err := domain.ValidateCurrency(input.Currency); err != nil {
		return domain.Auction{}, err
	}
	if err := domain.ValidateAmountCents(input.StartingPriceCents); err != nil {
		return domain.Auction{}, fmt.Errorf("%w: invalid starting_price_cents", domain.ErrInvalidInput)
	}
	if err := domain.ValidateAmountCents(input.MinIncrementCents); err != nil {
		return domain.Auction{}, fmt.Errorf("%w: invalid min_increment_cents", domain.ErrInvalidInput)
	}
	if _, err := domain.CheckedAddInt64(input.StartingPriceCents, input.MinIncrementCents); err != nil {
		return domain.Auction{}, err
	}
	if input.ReservePriceCents != nil {
		if err := domain.ValidateAmountCents(*input.ReservePriceCents); err != nil {
			return domain.Auction{}, fmt.Errorf("%w: invalid reserve_price_cents", domain.ErrInvalidInput)
		}
		if *input.ReservePriceCents < input.StartingPriceCents {
			return domain.Auction{}, fmt.Errorf("%w: reserve_price_cents must be >= starting_price_cents", domain.ErrInvalidInput)
		}
	}
	if !input.EndsAt.After(input.StartsAt) {
		return domain.Auction{}, fmt.Errorf("%w: ends_at must be after starts_at", domain.ErrInvalidInput)
	}
	if input.IdempotencyKey != "" {
		if err := domain.ValidateIdempotencyKey(input.IdempotencyKey); err != nil {
			return domain.Auction{}, err
		}
	}
	if input.AntiSnipeWindowSeconds < 0 || input.AntiSnipeExtendSeconds < 0 || input.MaxExtensions < 0 {
		return domain.Auction{}, fmt.Errorf("%w: anti-snipe parameters cannot be negative", domain.ErrInvalidInput)
	}
	return s.auctions.Create(ctx, input)
}

func (s *AuctionService) GetAuctionState(ctx context.Context, auctionID uuid.UUID) (domain.Auction, error) {
	if auctionID == uuid.Nil {
		return domain.Auction{}, fmt.Errorf("%w: auction_id is required", domain.ErrInvalidInput)
	}
	return s.auctions.GetAuctionByID(ctx, auctionID)
}

func (s *AuctionService) ListAuctions(ctx context.Context, statusFilter *domain.AuctionStatus, limit int) ([]domain.Auction, error) {
	return s.auctions.List(ctx, statusFilter, limit)
}

func (s *AuctionService) ListActiveAuctions(ctx context.Context, limit int) ([]domain.Auction, error) {
	return s.auctions.ListActive(ctx, limit)
}

func (s *AuctionService) ListBids(ctx context.Context, auctionID uuid.UUID, limit int) ([]domain.Bid, error) {
	if auctionID == uuid.Nil {
		return nil, fmt.Errorf("%w: auction_id is required", domain.ErrInvalidInput)
	}
	return s.auctions.ListBids(ctx, auctionID, limit)
}

func (s *AuctionService) PlaceBid(ctx context.Context, input domain.PlaceBidInput) (domain.PlaceBidResult, error) {
	start := time.Now()
	if input.AuctionID == uuid.Nil || input.BidderID == uuid.Nil {
		return domain.PlaceBidResult{}, fmt.Errorf("%w: auction_id and bidder_id are required", domain.ErrInvalidInput)
	}
	res, err := s.bidding.PlaceBidTx(ctx, input)
	if s.metrics != nil {
		s.metrics.BidLatencySeconds.Observe(time.Since(start).Seconds())
		switch {
		case err != nil:
			s.metrics.BidsTotal.WithLabelValues("error").Inc()
		case res.Accepted:
			s.metrics.BidsTotal.WithLabelValues("accepted").Inc()
		default:
			s.metrics.BidsTotal.WithLabelValues("rejected").Inc()
		}
	}
	return res, err
}

func (s *AuctionService) SettleAuction(ctx context.Context, auctionID uuid.UUID, idempotencyKey, traceID string) (domain.SettleAuctionResult, error) {
	if auctionID == uuid.Nil {
		return domain.SettleAuctionResult{}, fmt.Errorf("%w: auction_id is required", domain.ErrInvalidInput)
	}
	return s.bidding.SettleAuctionTx(ctx, auctionID, idempotencyKey, traceID)
}

func (s *AuctionService) NotifyEndingSoon(ctx context.Context, auctionID uuid.UUID, secondsRemaining int32, traceID string) (domain.NotifyEndingSoonResult, error) {
	if auctionID == uuid.Nil {
		return domain.NotifyEndingSoonResult{}, fmt.Errorf("%w: auction_id is required", domain.ErrInvalidInput)
	}
	if secondsRemaining <= 0 {
		secondsRemaining = 60
	}
	return s.bidding.NotifyEndingSoonTx(ctx, auctionID, secondsRemaining, traceID)
}

func (s *AuctionService) CancelAuction(ctx context.Context, auctionID, actorID uuid.UUID, actorRole, idempotencyKey, requestID, ipAddress string) (domain.Auction, error) {
	if auctionID == uuid.Nil {
		return domain.Auction{}, fmt.Errorf("%w: auction_id is required", domain.ErrInvalidInput)
	}
	return s.bidding.CancelAuctionTx(ctx, auctionID, actorID, actorRole, idempotencyKey, requestID, ipAddress)
}
