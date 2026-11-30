package domain

import (
	"crypto/sha256"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// MaxAmountCents caps all monetary values at \$10B (well below math.MaxInt64) to prevent arithmetic wraparound.
const MaxAmountCents int64 = 1_000_000_000_000

var (
	currencyRegex       = regexp.MustCompile(`^[A-Z]{3}$`)
	idempotencyKeyRegex = regexp.MustCompile(`^[A-Za-z0-9_.:-]{16,128}$`)
)

// CheckedAddInt64 adds two non-negative int64 values without signed overflow.
func CheckedAddInt64(a, b int64) (int64, error) {
	if a < 0 || b < 0 {
		return 0, fmt.Errorf("%w: monetary operands must be non-negative", ErrInvalidInput)
	}
	if a > math.MaxInt64-b {
		return 0, fmt.Errorf("%w: monetary value overflows int64", ErrInvalidInput)
	}
	return a + b, nil
}

// ValidateAmountCents validates that a monetary amount is positive and within MaxAmountCents.
func ValidateAmountCents(amount int64) error {
	if amount <= 0 || amount > MaxAmountCents {
		return fmt.Errorf("%w: amount_cents must be between 1 and %d", ErrInvalidInput, MaxAmountCents)
	}
	return nil
}

func MinNextBidCents(auction Auction) int64 {
	if auction.BidCount == 0 {
		return auction.StartingPriceCents
	}
	sum, err := CheckedAddInt64(auction.CurrentPriceCents, auction.MinIncrementCents)
	if err != nil {
		return math.MaxInt64
	}
	return sum
}

func EvaluateAntiSniping(auction Auction, now time.Time) (time.Time, bool, int32) {
	if auction.AntiSnipeWindowSeconds <= 0 || auction.AntiSnipeExtendSeconds <= 0 {
		return auction.EndsAt, false, auction.ExtensionCount
	}
	if auction.ExtensionCount >= auction.MaxExtensions {
		return auction.EndsAt, false, auction.ExtensionCount
	}
	window := time.Duration(auction.AntiSnipeWindowSeconds) * time.Second
	remaining := auction.EndsAt.Sub(now)
	if remaining > window {
		return auction.EndsAt, false, auction.ExtensionCount
	}

	base := auction.EndsAt
	if now.After(base) {
		base = now
	}
	newEndsAt := base.Add(time.Duration(auction.AntiSnipeExtendSeconds) * time.Second)
	return newEndsAt, true, auction.ExtensionCount + 1
}

func ValidatePasswordStrength(password string) error {
	runeLen := utf8.RuneCountInString(password)
	if runeLen < 12 || runeLen > 128 {
		return fmt.Errorf("%w: password must be between 12 and 128 characters", ErrInvalidInput)
	}
	if strings.TrimSpace(password) == "" {
		return fmt.Errorf("%w: password cannot be only whitespace", ErrInvalidInput)
	}
	return nil
}

func ValidateCurrency(currency string) error {
	if !currencyRegex.MatchString(currency) {
		return fmt.Errorf("%w: currency must be a 3-letter uppercase ISO-4217 code", ErrInvalidInput)
	}
	return nil
}

func ValidateAuctionCondition(condition AuctionCondition) error {
	switch condition {
	case ConditionForParts, ConditionFair, ConditionGood, ConditionExcellent, ConditionMint:
		return nil
	default:
		return fmt.Errorf("%w: condition must be one of For Parts / Not Working, Fair, Good, Excellent, Mint/ Like new", ErrInvalidInput)
	}
}

func ValidateIdempotencyKey(key string) error {
	if !idempotencyKeyRegex.MatchString(key) {
		return fmt.Errorf("%w: idempotency key must be 16-128 safe characters", ErrInvalidInput)
	}
	return nil
}

func CanonicalRequestHash(parts ...string) []byte {
	h := sha256.New()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum(nil)
}

func StatusToProto(status AuctionStatus) int32 {
	switch status {
	case AuctionStatusDraft:
		return 1
	case AuctionStatusScheduled:
		return 2
	case AuctionStatusActive:
		return 3
	case AuctionStatusSettling:
		return 4
	case AuctionStatusSettled:
		return 5
	case AuctionStatusNoBids:
		return 6
	case AuctionStatusCancelled:
		return 7
	default:
		return 0
	}
}
