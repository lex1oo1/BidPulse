package strategy_test

import (
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/strategy"
)

func TestAggressiveSniperAndConservativeStrategies(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

	// Aggressive bids immediately when not high bidder and within budget
	agg := strategy.Decide(
		strategy.Profile{BotID: "bot-1", Kind: strategy.Aggressive, MaxBudgetCents: 5_000, Pace: strategy.PaceIntense},
		strategy.AuctionView{Status: "ACTIVE", MinNextBidCents: 1_200, MinIncrementCents: 100, CurrentHighBidderID: "human-1", EndsAt: now.Add(60 * time.Second)},
		now,
	)
	if !agg.ShouldBid || agg.AmountCents < 1_200 || agg.AmountCents > 5_000 {
		t.Fatalf("unexpected aggressive decision: %+v", agg)
	}

	// Sniper waits while > 8s left, then bids inside final 8s
	sniperEarly := strategy.Decide(
		strategy.Profile{BotID: "bot-2", Kind: strategy.Sniper, MaxBudgetCents: 5_000, Pace: strategy.PaceNormal},
		strategy.AuctionView{Status: "ACTIVE", MinNextBidCents: 1_200, MinIncrementCents: 100, CurrentHighBidderID: "human-1", EndsAt: now.Add(30 * time.Second)},
		now,
	)
	if sniperEarly.ShouldBid {
		t.Fatalf("sniper should hold fire with 30s remaining")
	}

	sniperLate := strategy.Decide(
		strategy.Profile{BotID: "bot-2", Kind: strategy.Sniper, MaxBudgetCents: 5_000, Pace: strategy.PaceNormal},
		strategy.AuctionView{Status: "ACTIVE", MinNextBidCents: 1_200, MinIncrementCents: 100, CurrentHighBidderID: "human-1", EndsAt: now.Add(5 * time.Second)},
		now,
	)
	if !sniperLate.ShouldBid || sniperLate.AmountCents != 1_200 {
		t.Fatalf("sniper should bid inside final 8s: %+v", sniperLate)
	}

	// Conservative respects max budget cap
	consOverBudget := strategy.Decide(
		strategy.Profile{BotID: "bot-3", Kind: strategy.Conservative, MaxBudgetCents: 1_100, Pace: strategy.PaceSlow},
		strategy.AuctionView{Status: "ACTIVE", MinNextBidCents: 1_200, MinIncrementCents: 100, CurrentHighBidderID: "human-1", EndsAt: now.Add(30 * time.Second)},
		now,
	)
	if consOverBudget.ShouldBid {
		t.Fatalf("conservative bot exceeded budget cap")
	}
}
