package server_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/config"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/observability"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/orchestrator"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/server"
)

func TestControlServerAuthAndHealth(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	metrics := observability.NewMetrics()
	orch := orchestrator.New(config.Config{AppEnv: "test"}, logger, metrics)
	ctrl := server.NewControlServer(orch, "secret-control-token", metrics)

	ts := httptest.NewServer(ctrl.Handler())
	defer ts.Close()

	// Health & metrics
	hz, err := http.Get(ts.URL + "/healthz")
	if err != nil || hz.StatusCode != http.StatusOK {
		t.Fatalf("expected /healthz 200, got %v err=%v", hz, err)
	}
	_ = hz.Body.Close()

	// Unauthorized without Bearer token
	unauth, _ := http.Get(ts.URL + "/internal/demo/status")
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", unauth.StatusCode)
	}
	_ = unauth.Body.Close()

	// Authorized with Bearer token
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/internal/demo/status", nil)
	req.Header.Set("Authorization", "Bearer secret-control-token")
	authResp, _ := http.DefaultClient.Do(req)
	if authResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d", authResp.StatusCode)
	}
	_ = authResp.Body.Close()
}
