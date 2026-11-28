package security_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/security"
	"github.com/google/uuid"
)

func TestArgon2idPasswordHashing(t *testing.T) {
	pw := "bidpulse-secure-passphrase-2026!"
	h1, err := security.HashPassword(pw)
	if err != nil {
		t.Fatalf("hash 1 failed: %v", err)
	}
	h2, err := security.HashPassword(pw)
	if err != nil {
		t.Fatalf("hash 2 failed: %v", err)
	}
	if h1 == h2 {
		t.Fatal("expected unique salts to produce distinct Argon2id hashes")
	}
	if !strings.HasPrefix(h1, "$argon2id$v=19$") {
		t.Fatalf("unexpected PHC format: %s", h1)
	}

	ok, err := security.VerifyPassword(pw, h1)
	if err != nil || !ok {
		t.Fatalf("expected valid password to verify, ok=%v err=%v", ok, err)
	}
	ok, err = security.VerifyPassword("wrong-password-123456", h1)
	if err != nil || ok {
		t.Fatalf("expected wrong password to fail verification")
	}
}

func TestEncryptDecryptAndHMAC(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	ciphertext, err := security.EncryptSecret("whsec_super_secret_value_12345", key)
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	plain, err := security.DecryptSecret(ciphertext, key)
	if err != nil {
		t.Fatalf("decrypt failed: %v", err)
	}
	if plain != "whsec_super_secret_value_12345" {
		t.Fatalf("unexpected decrypted value: %q", plain)
	}

	sig1 := security.SignWebhookPayload("secret-key", []byte(`{"event":"outbid"}`))
	sig2 := security.SignWebhookPayload("secret-key", []byte(`{"event":"outbid"}`))
	if !strings.HasPrefix(sig1, "sha256=") || sig1 != sig2 {
		t.Fatalf("unexpected HMAC signature: %s", sig1)
	}
}

func TestMemoryWSTicketSingleUseAndExpiry(t *testing.T) {
	store := security.NewMemoryWSTicketStore()
	ctx := context.Background()
	uid := uuid.New()

	err := store.Issue(ctx, "ticket-1", security.WSTicketClaims{
		UserID:      uid,
		Role:        "bidder",
		DisplayName: "Alice",
		ExpiresAt:   time.Now().UTC().Add(30 * time.Second),
	}, 30*time.Second)
	if err != nil {
		t.Fatalf("issue ticket: %v", err)
	}

	claims, ok, err := store.Consume(ctx, "ticket-1")
	if err != nil || !ok || claims.UserID != uid {
		t.Fatalf("expected first consume to succeed, ok=%v err=%v", ok, err)
	}

	// Second consume MUST fail (single-use)
	_, ok, err = store.Consume(ctx, "ticket-1")
	if err != nil || ok {
		t.Fatalf("expected second consume of single-use ticket to fail, ok=%v err=%v", ok, err)
	}

	// Expired ticket MUST fail
	_ = store.Issue(ctx, "ticket-expired", security.WSTicketClaims{
		UserID:    uid,
		ExpiresAt: time.Now().UTC().Add(-1 * time.Second),
	}, 0)
	_, ok, err = store.Consume(ctx, "ticket-expired")
	if err != nil || ok {
		t.Fatalf("expected expired ticket to fail")
	}
}

func TestVerifyPasswordContextBoundsAndWSTicketRedisKey(t *testing.T) {
	forged := "$argon2id$v=19$m=99999999,t=99,p=32$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNo"
	ok, err := security.VerifyPasswordContext(context.Background(), "bidpulse-secure-passphrase-2026!", forged)
	if err == nil || ok {
		t.Fatalf("expected forged Argon2id parameters to be rejected, ok=%v err=%v", ok, err)
	}

	unpeppered := security.NewRedisWSTicketStore(nil)
	peppered := security.NewRedisWSTicketStore(nil, []byte("0123456789abcdef0123456789abcdef"))
	k1 := unpeppered.RedisKey("secret-ticket-value")
	k2 := peppered.RedisKey("secret-ticket-value")
	if !strings.HasPrefix(k1, "bidpulse:ws_ticket:") || !strings.HasPrefix(k2, "bidpulse:ws_ticket:") {
		t.Fatalf("unexpected redis key prefix: %q / %q", k1, k2)
	}
	if strings.Contains(k1, "secret-ticket-value") || strings.Contains(k2, "secret-ticket-value") {
		t.Fatalf("raw ticket must not appear in Redis key")
	}
	if k1 == k2 {
		t.Fatalf("expected HMAC-peppered key to differ from unpeppered key")
	}
}
