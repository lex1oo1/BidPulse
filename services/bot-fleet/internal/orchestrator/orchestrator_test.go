package orchestrator_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/config"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/observability"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/orchestrator"
	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/strategy"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func TestOrchestratorRealWebSocketBotsAndCleanStop(t *testing.T) {
	var wsConns atomic.Int32
	var wsBids atomic.Int32
	upgrader := websocket.Upgrader{
		CheckOrigin:  func(_ *http.Request) bool { return true },
		Subprotocols: []string{"bidpulse.v1"},
	}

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
			"title":                "Demo Auction",
			"currency":             "USD",
			"starting_price_cents": 1000,
			"min_increment_cents":  100,
			"current_price_cents":  1000,
			"min_next_bid_cents":   1000,
			"status":               "ACTIVE",
			"ends_at":              time.Now().Add(4 * time.Second).UTC().Format(time.RFC3339),
		})
	})
	mux.HandleFunc("POST /api/v1/admin/wallets/{userId}/deposit", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"available_cents": 500000})
	})
	mux.HandleFunc("/socket/websocket", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ws_ticket") != "" {
			t.Errorf("ws_ticket must not be passed in URL query string")
		}
		if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), "bidpulse-ticket.") {
			t.Errorf("expected Sec-WebSocket-Protocol to carry bidpulse-ticket, got %q", r.Header.Get("Sec-WebSocket-Protocol"))
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		wsConns.Add(1)
		defer func() {
			wsConns.Add(-1)
			_ = conn.Close()
		}()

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
				reply := []any{joinRef, ref, topic, "phx_reply", map[string]any{
					"status": "ok",
					"response": map[string]any{
						"status":                 "ACTIVE",
						"min_next_bid_cents":     1000,
						"current_high_bidder_id": "human-starter",
						"ends_at":                time.Now().Add(4 * time.Second).UTC().Format(time.RFC3339Nano),
					},
				}}
				_ = conn.WriteJSON(reply)
			case "place_bid":
				wsBids.Add(1)
				reply := []any{nil, ref, topic, "phx_reply", map[string]any{
					"status": "ok",
					"response": map[string]any{
						"accepted": true,
					},
				}}
				_ = conn.WriteJSON(reply)
			}
		}
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/socket/websocket"
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	cfg := config.Config{
		AppEnv:            "test",
		CoreAPIURL:        srv.URL,
		RealtimeWSURL:     wsURL,
		DemoAdminEmail:    "admin@demo.local",
		DemoAdminPassword: "admin-password-1234",
	}
	orch := orchestrator.New(cfg, logger, observability.NewMetrics())

	st, err := orch.Start(context.Background(), orchestrator.StartConfig{
		AuctionCount: 1,
		BotCount:     3,
		Pace:         strategy.PaceIntense,
	})
	if err != nil {
		t.Fatalf("start demo: %v", err)
	}
	if !st.Running || st.ActiveBots != 3 {
		t.Fatalf("unexpected start status: %+v", st)
	}

	// Wait until bots connect and submit at least one real WebSocket bid
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if wsBids.Load() > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if wsBids.Load() == 0 {
		t.Fatal("expected bot fleet to submit bids over WebSocket")
	}

	stopped := orch.Stop()
	if stopped.Running || stopped.ActiveBots != 0 {
		t.Fatalf("expected clean stop, got %+v", stopped)
	}
	// Give server readLoops a moment to decrement active WS count
	time.Sleep(50 * time.Millisecond)
	if wsConns.Load() != 0 {
		t.Fatalf("expected all WebSocket connections closed after Stop, remaining=%d", wsConns.Load())
	}
}
