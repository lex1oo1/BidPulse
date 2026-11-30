package config_test

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/core-go/internal/config"
)

func TestLoadProductionFailClosed(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	setValidProdEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("APP_ENV", "production")
		t.Setenv("SESSION_HASH_PEPPER", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
		t.Setenv("WEBHOOK_ENCRYPTION_KEY", "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789")
		t.Setenv("DATABASE_URL", "postgres://bidpulse_app:pw@db.internal:5432/bidpulse?sslmode=verify-full&sslcert=/certs/client.crt&sslkey=/certs/client.key")
		t.Setenv("REDIS_ADDR", "redis.internal:6379")
		t.Setenv("REDIS_PASSWORD", "strong-redis-password")
		t.Setenv("REDIS_TLS_ENABLED", "true")
		t.Setenv("GRPC_AUTH_TOKEN", "strong-grpc-auth-token-0123456789abcdef")
		t.Setenv("GRPC_TLS_CERT_FILE", "/certs/grpc.crt")
		t.Setenv("GRPC_TLS_KEY_FILE", "/certs/grpc.key")
		t.Setenv("GRPC_TLS_CA_FILE", "/certs/ca.crt")
	}

	t.Run("valid production config loads", func(t *testing.T) {
		setValidProdEnv(t)
		cfg, err := config.Load(logger)
		if err != nil {
			t.Fatalf("expected valid prod config, got %v", err)
		}
		if !cfg.RedisTLSEnabled || cfg.GRPCAuthToken == "" {
			t.Fatalf("unexpected prod config flags: %+v", cfg)
		}
	})

	t.Run("rejects sslmode=disable in production", func(t *testing.T) {
		setValidProdEnv(t)
		t.Setenv("DATABASE_URL", "postgres://bidpulse_app:pw@db.internal:5432/bidpulse?sslmode=disable")
		if _, err := config.Load(logger); err == nil {
			t.Fatal("expected error for sslmode=disable in production")
		}
	})

	t.Run("rejects missing redis in production", func(t *testing.T) {
		setValidProdEnv(t)
		t.Setenv("REDIS_ADDR", "")
		if _, err := config.Load(logger); err == nil {
			t.Fatal("expected error for empty REDIS_ADDR in production")
		}
	})

	t.Run("rejects weak grpc auth token in production", func(t *testing.T) {
		setValidProdEnv(t)
		t.Setenv("GRPC_AUTH_TOKEN", "too-short")
		if _, err := config.Load(logger); err == nil {
			t.Fatal("expected error for short GRPC_AUTH_TOKEN in production")
		}
	})

	t.Run("rejects missing grpc mTLS files in production", func(t *testing.T) {
		setValidProdEnv(t)
		t.Setenv("GRPC_TLS_CERT_FILE", "")
		if _, err := config.Load(logger); err == nil {
			t.Fatal("expected error for missing GRPC_TLS_CERT_FILE in production")
		}
	})
}

func TestAuctionRetentionConfig(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	t.Setenv("APP_ENV", "test")

	cfg, err := config.Load(logger)
	if err != nil {
		t.Fatalf("load default config: %v", err)
	}
	if cfg.AuctionRetentionTTL != 15*time.Minute || cfg.AuctionCleanupInterval != time.Minute {
		t.Fatalf("unexpected defaults: ttl=%s interval=%s", cfg.AuctionRetentionTTL, cfg.AuctionCleanupInterval)
	}

	t.Setenv("AUCTION_RETENTION_TTL", "0s")
	t.Setenv("AUCTION_CLEANUP_INTERVAL", "30s")
	cfgDisabled, err := config.Load(logger)
	if err != nil {
		t.Fatalf("load zero TTL config: %v", err)
	}
	if cfgDisabled.AuctionRetentionTTL != 0 || cfgDisabled.AuctionCleanupInterval != 30*time.Second {
		t.Fatalf("unexpected custom retention config: ttl=%s interval=%s", cfgDisabled.AuctionRetentionTTL, cfgDisabled.AuctionCleanupInterval)
	}

	t.Setenv("AUCTION_RETENTION_TTL", "-5m")
	if _, err := config.Load(logger); err == nil {
		t.Fatal("expected error for negative AUCTION_RETENTION_TTL")
	}
}
