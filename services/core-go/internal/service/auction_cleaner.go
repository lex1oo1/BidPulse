package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
	"github.com/bidpulse/bidpulse/services/core-go/internal/repository"
)

const (
	defaultPurgeBatchSize  = 50
	maxPurgeBatchesPerTick = 20
)

// AuctionCleaner periodically soft-deletes and scrubs expired auctions so demo runs
// and stale/unmoderated content do not accumulate unboundedly.
type AuctionCleaner struct {
	bidding      repository.BiddingEngine
	retentionTTL time.Duration
	interval     time.Duration
	logger       *slog.Logger
	metrics      *observability.Metrics
}

// NewAuctionCleaner creates a retention cleaner. A retentionTTL <= 0 disables purging.
func NewAuctionCleaner(
	bidding repository.BiddingEngine,
	retentionTTL, interval time.Duration,
	logger *slog.Logger,
	metrics *observability.Metrics,
) *AuctionCleaner {
	if interval <= 0 {
		interval = time.Minute
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &AuctionCleaner{
		bidding:      bidding,
		retentionTTL: retentionTTL,
		interval:     interval,
		logger:       logger,
		metrics:      metrics,
	}
}

// PurgeOnce drains up to maxPurgeBatchesPerTick batches of expired auctions.
func (c *AuctionCleaner) PurgeOnce(ctx context.Context) (int, error) {
	if c.retentionTTL <= 0 {
		return 0, nil
	}

	totalPurged := 0
	for i := 0; i < maxPurgeBatchesPerTick; i++ {
		if ctx.Err() != nil {
			return totalPurged, ctx.Err()
		}
		purged, err := c.bidding.PurgeExpiredAuctionsTx(ctx, c.retentionTTL, defaultPurgeBatchSize)
		if err != nil {
			return totalPurged, err
		}
		totalPurged += len(purged)
		if c.metrics != nil && len(purged) > 0 {
			c.metrics.AuctionsPurgedTotal.Add(float64(len(purged)))
		}
		if len(purged) < defaultPurgeBatchSize {
			break
		}
	}
	return totalPurged, nil
}

// Run executes periodic cleanup ticks until ctx is canceled.
func (c *AuctionCleaner) Run(ctx context.Context) {
	if c.retentionTTL <= 0 {
		return
	}

	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	c.runTick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.runTick(ctx)
		}
	}
}

func (c *AuctionCleaner) runTick(ctx context.Context) {
	count, err := c.PurgeOnce(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		c.logger.ErrorContext(ctx, "failed to purge expired auctions", slog.String("error", err.Error()))
		return
	}
	if count > 0 {
		c.logger.InfoContext(ctx, "purged expired auctions",
			slog.Int("count", count),
			slog.Duration("retention_ttl", c.retentionTTL),
		)
	}
}
