package config_test

import (
	"strings"
	"testing"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/config"
)

func TestLoadProductionSecurityValidation(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("BOT_FLEET_TOKEN", "short-token")
	t.Setenv("DEMO_ADMIN_EMAIL", "admin@example.com")
	t.Setenv("DEMO_ADMIN_PASSWORD", "super-strong-password-2026")
	t.Setenv("CORE_API_URL", "https://core.example.com")
	t.Setenv("REALTIME_WS_URL", "wss://ws.example.com/socket/websocket")

	if _, err := config.Load(nil); err == nil {
		t.Fatal("expected short BOT_FLEET_TOKEN in production to fail")
	}

	t.Setenv("BOT_FLEET_TOKEN", strings.Repeat("x", 32))
	t.Setenv("CORE_API_URL", "http://core.example.com")
	if _, err := config.Load(nil); err == nil {
		t.Fatal("expected plaintext http:// CORE_API_URL in production to fail")
	}

	t.Setenv("CORE_API_URL", "https://core.example.com")
	t.Setenv("REALTIME_WS_URL", "ws://ws.example.com/socket/websocket")
	if _, err := config.Load(nil); err == nil {
		t.Fatal("expected plaintext ws:// REALTIME_WS_URL in production to fail")
	}

	t.Setenv("REALTIME_WS_URL", "wss://ws.example.com/socket/websocket")
	if _, err := config.Load(nil); err != nil {
		t.Fatalf("expected valid TLS production config to load, got %v", err)
	}
}
