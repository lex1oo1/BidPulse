package domain_test

import (
	"math"
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/domain"
)

func TestMinNextBidCents(t *testing.T) {
	a := domain.Auction{
		StartingPriceCents: 1000,
		MinIncrementCents:  100,
		CurrentPriceCents:  1000,
		BidCount:           0,
	}
	if got := domain.MinNextBidCents(a); got != 1000 {
		t.Fatalf("expected 1000 for first bid, got %d", got)
	}

	a.BidCount = 1
	a.CurrentPriceCents = 1200
	if got := domain.MinNextBidCents(a); got != 1300 {
		t.Fatalf("expected 1300 after first bid, got %d", got)
	}
}

func TestEvaluateAntiSniping(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	base := domain.Auction{
		EndsAt:                 now.Add(20 * time.Second),
		AntiSnipeWindowSeconds: 10,
		AntiSnipeExtendSeconds: 15,
		MaxExtensions:          2,
		ExtensionCount:         0,
	}

	// Outside window (20s > 10s) -> no extension
	newEnds, ext, count := domain.EvaluateAntiSniping(base, now)
	if ext || count != 0 || !newEnds.Equal(base.EndsAt) {
		t.Fatalf("expected no extension outside window, got ext=%v count=%d", ext, count)
	}

	// Inside window (5s <= 10s) -> extends by 15s
	base.EndsAt = now.Add(5 * time.Second)
	newEnds, ext, count = domain.EvaluateAntiSniping(base, now)
	if !ext || count != 1 || !newEnds.Equal(now.Add(20*time.Second)) {
		t.Fatalf("expected +15s extension, got ext=%v count=%d ends=%s", ext, count, newEnds)
	}

	// Max extensions reached -> no further extension
	base.ExtensionCount = 2
	newEnds, ext, count = domain.EvaluateAntiSniping(base, now)
	if ext || count != 2 || !newEnds.Equal(base.EndsAt) {
		t.Fatalf("expected cap at max extensions, got ext=%v count=%d", ext, count)
	}
}

func TestValidatePasswordStrength(t *testing.T) {
	if err := domain.ValidatePasswordStrength("short123"); err == nil {
		t.Fatal("expected short password to fail")
	}
	if err := domain.ValidatePasswordStrength("            "); err == nil {
		t.Fatal("expected whitespace-only password to fail")
	}
	if err := domain.ValidatePasswordStrength("correct horse battery staple!"); err != nil {
		t.Fatalf("expected strong passphrase to pass, got %v", err)
	}
}

func TestCheckedAddAndAmountBounds(t *testing.T) {
	if _, err := domain.CheckedAddInt64(math.MaxInt64-5, 10); err == nil {
		t.Fatal("expected overflow error on CheckedAddInt64")
	}
	if sum, err := domain.CheckedAddInt64(1500, 2500); err != nil || sum != 4000 {
		t.Fatalf("unexpected CheckedAddInt64 result: %d, %v", sum, err)
	}
	if err := domain.ValidateAmountCents(0); err == nil {
		t.Fatal("expected zero amount to fail")
	}
	if err := domain.ValidateAmountCents(domain.MaxAmountCents); err != nil {
		t.Fatalf("expected max amount to pass, got %v", err)
	}
	if err := domain.ValidateAmountCents(domain.MaxAmountCents + 1); err == nil {
		t.Fatal("expected amount exceeding MaxAmountCents to fail")
	}

	overflowAuction := domain.Auction{
		CurrentPriceCents: math.MaxInt64 - 10,
		MinIncrementCents: 100,
		BidCount:          1,
	}
	if got := domain.MinNextBidCents(overflowAuction); got != math.MaxInt64 {
		t.Fatalf("expected MinNextBidCents to saturate at MaxInt64, got %d", got)
	}
}
