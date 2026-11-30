package strategy

import (
	"crypto/rand"
	"math/big"
	"time"
)

type Kind string

const (
	Aggressive   Kind = "aggressive"
	Sniper       Kind = "sniper"
	Conservative Kind = "conservative"
)

type Pace string

const (
	PaceSlow    Pace = "slow"
	PaceNormal  Pace = "normal"
	PaceIntense Pace = "intense"
)

type AuctionView struct {
	Status              string
	MinNextBidCents     int64
	MinIncrementCents   int64
	CurrentHighBidderID string
	EndsAt              time.Time
}

type Decision struct {
	ShouldBid   bool
	AmountCents int64
	Delay       time.Duration
}

type Profile struct {
	BotID          string
	Kind           Kind
	MaxBudgetCents int64
	Pace           Pace
}

func Decide(profile Profile, view AuctionView, now time.Time) Decision {
	if view.Status != "ACTIVE" {
		return Decision{ShouldBid: false}
	}
	if view.CurrentHighBidderID == profile.BotID {
		return Decision{ShouldBid: false}
	}
	if view.MinNextBidCents <= 0 || view.MinNextBidCents > profile.MaxBudgetCents {
		return Decision{ShouldBid: false}
	}

	remaining := view.EndsAt.Sub(now)
	if remaining <= 0 {
		return Decision{ShouldBid: false}
	}

	baseMin, baseMax := paceDelayRange(profile.Pace)

	switch profile.Kind {
	case Aggressive:
		// Bids quickly with optional jump increment when outbid.
		jump := view.MinIncrementCents
		if jump < 100 {
			jump = 100
		}
		amount := view.MinNextBidCents
		if amount+jump <= profile.MaxBudgetCents && cryptoRandInt64(3) == 0 {
			amount += jump
		}
		return Decision{
			ShouldBid:   true,
			AmountCents: amount,
			Delay:       randomBetween(baseMin/3, baseMax/2),
		}

	case Sniper:
		// Waits until final 8 seconds to trigger anti-sniping extension.
		if remaining > 8*time.Second {
			return Decision{ShouldBid: false}
		}
		return Decision{
			ShouldBid:   true,
			AmountCents: view.MinNextBidCents,
			Delay:       randomBetween(50*time.Millisecond, 350*time.Millisecond),
		}

	case Conservative:
		// Bids strictly minimum increment at slower randomized cadence up to secret max budget.
		return Decision{
			ShouldBid:   true,
			AmountCents: view.MinNextBidCents,
			Delay:       randomBetween(baseMin, baseMax),
		}

	default:
		return Decision{ShouldBid: false}
	}
}

func paceDelayRange(pace Pace) (time.Duration, time.Duration) {
	switch pace {
	case PaceIntense:
		return 250 * time.Millisecond, 900 * time.Millisecond
	case PaceSlow:
		return 2500 * time.Millisecond, 5000 * time.Millisecond
	default:
		return 800 * time.Millisecond, 2200 * time.Millisecond
	}
}

func randomBetween(minD, maxD time.Duration) time.Duration {
	if maxD <= minD {
		return minD
	}
	delta := maxD - minD
	return minD + time.Duration(cryptoRandInt64(int64(delta)))
}

func cryptoRandInt64(maxVal int64) int64 {
	if maxVal <= 0 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(maxVal))
	if err != nil {
		return 0
	}
	return n.Int64()
}
