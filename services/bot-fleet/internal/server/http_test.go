package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/config"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/observability"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/orchestrator"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/server"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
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

func TestControlServerStartDemoPersistsAfterHTTPResponse(t *testing.T) {
	var missingJoinRef atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(_ *http.Request) bool { return true }}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-bidpulse_session",
			Value:    uuid.NewString(),
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
		})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user_id": uuid.NewString(), "display_name": "Admin", "role": "admin", "csrf_token": uuid.NewString(),
		})
	})
	mux.HandleFunc("POST /api/v1/auth/register", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-bidpulse_session",
			Value:    uuid.NewString(),
			Path:     "/",
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
		})
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user_id": uuid.NewString(), "display_name": "Bot", "role": "bidder", "csrf_token": uuid.NewString(),
		})
	})
	mux.HandleFunc("POST /api/v1/auth/ws-ticket", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ticket": uuid.NewString(), "expires_at": time.Now().Add(time.Minute).UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("POST /api/v1/admin/auctions", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":                   uuid.NewString(),
			"title":                "HTTP Demo Auction",
			"currency":             "USD",
			"starting_price_cents": 1000,
			"min_increment_cents":  100,
			"current_price_cents":  1000,
			"min_next_bid_cents":   1000,
			"status":               "ACTIVE",
			"ends_at":              time.Now().Add(30 * time.Second).UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("POST /api/v1/admin/wallets/{userId}/deposit", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"available_cents": 500000})
	})
	mux.HandleFunc("/socket/websocket", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()

		var mu sync.Mutex
		joinedRefs := make(map[string]string)

		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var frame []json.RawMessage
			if json.Unmarshal(raw, &frame) != nil || len(frame) < 5 {
				continue
			}
			var joinRef, ref, topic, event string
			_ = json.Unmarshal(frame[0], &joinRef)
			_ = json.Unmarshal(frame[1], &ref)
			_ = json.Unmarshal(frame[2], &topic)
			_ = json.Unmarshal(frame[3], &event)

			switch event {
			case "phx_join":
				mu.Lock()
				joinedRefs[topic] = joinRef
				mu.Unlock()
				_ = conn.WriteJSON([]any{joinRef, ref, topic, "phx_reply", map[string]any{
					"status": "ok",
					"response": map[string]any{
						"status":                 "ACTIVE",
						"min_next_bid_cents":     1000,
						"current_high_bidder_id": "starter",
						"ends_at":                time.Now().Add(30 * time.Second).UTC().Format(time.RFC3339Nano),
					},
				}})
			case "place_bid":
				mu.Lock()
				expectedJoin := joinedRefs[topic]
				mu.Unlock()
				if joinRef == "" || joinRef != expectedJoin {
					missingJoinRef.Add(1)
				}
				_ = conn.WriteJSON([]any{joinRef, ref, topic, "phx_reply", map[string]any{
					"status":   "ok",
					"response": map[string]any{"accepted": true},
				}})
			}
		}
	})

	fakeBackend := httptest.NewServer(mux)
	defer fakeBackend.Close()

	wsURL := "ws" + strings.TrimPrefix(fakeBackend.URL, "http") + "/socket/websocket"
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	metrics := observability.NewMetrics()
	orch := orchestrator.New(config.Config{
		AppEnv:            "test",
		CoreAPIURL:        fakeBackend.URL,
		RealtimeWSURL:     wsURL,
		DemoAdminEmail:    "admin@demo.local",
		DemoAdminPassword: "admin-password-1234",
	}, logger, metrics)
	ctrl := server.NewControlServer(orch, "secret-control-token", metrics)

	ts := httptest.NewServer(ctrl.Handler())
	defer ts.Close()

	startReq, _ := http.NewRequest(
		http.MethodPost,
		ts.URL+"/internal/demo/start",
		bytes.NewBufferString(`{"auction_count":1,"bot_count":3,"pace":"intense"}`),
	)
	startReq.Header.Set("Authorization", "Bearer secret-control-token")
	startReq.Header.Set("Content-Type", "application/json")
	startResp, err := http.DefaultClient.Do(startReq)
	if err != nil {
		t.Fatalf("start demo request failed: %v", err)
	}
	_ = startResp.Body.Close()
	if startResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted, got %d", startResp.StatusCode)
	}

	var status orchestrator.Status
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		stReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/internal/demo/status", nil)
		stReq.Header.Set("Authorization", "Bearer secret-control-token")
		stResp, err := http.DefaultClient.Do(stReq)
		if err != nil {
			t.Fatalf("status request failed: %v", err)
		}
		_ = json.NewDecoder(stResp.Body).Decode(&status)
		_ = stResp.Body.Close()
		if status.Running && status.ActiveBots == 3 && status.BidsAccepted > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	if !status.Running || status.ActiveBots != 3 || status.BidsAccepted == 0 {
		t.Fatalf("expected bots to remain active and bid after HTTP start returned, got %+v", status)
	}
	if missingJoinRef.Load() != 0 {
		t.Fatalf("expected all place_bid frames to include valid join_ref, mismatches=%d", missingJoinRef.Load())
	}

	stopReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/internal/demo/stop", nil)
	stopReq.Header.Set("Authorization", "Bearer secret-control-token")
	stopResp, err := http.DefaultClient.Do(stopReq)
	if err != nil {
		t.Fatalf("stop request failed: %v", err)
	}
	var stopped orchestrator.Status
	_ = json.NewDecoder(stopResp.Body).Decode(&stopped)
	_ = stopResp.Body.Close()
	if stopResp.StatusCode != http.StatusOK || stopped.Running || stopped.ActiveBots != 0 {
		t.Fatalf("expected clean stop via HTTP, status=%d body=%+v", stopResp.StatusCode, stopped)
	}
}

func TestControlServerMetricsRemovedSecurityHeadersAndPerBotPassword(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	metrics := observability.NewMetrics()
	orch := orchestrator.New(config.Config{AppEnv: "test", BotFleetToken: strings.Repeat("a", 32)}, logger, metrics)
	ctrl := server.NewControlServer(orch, "secret-control-token", metrics)

	ts := httptest.NewServer(ctrl.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for /metrics on control server, got %d", resp.StatusCode)
	}

	hz, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	_ = hz.Body.Close()
	if hz.Header.Get("X-Content-Type-Options") != "nosniff" || hz.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected security headers on control server responses")
	}

	if orch.BotPasswordFor("demo-bot-1@bidpulse.local") == orch.BotPasswordFor("demo-bot-2@bidpulse.local") {
		t.Fatal("expected distinct derived passwords per bot email")
	}
}
