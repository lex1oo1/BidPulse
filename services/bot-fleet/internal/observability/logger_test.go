package observability_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/bidpulse/bidpulse/services/bot-fleet/internal/observability"
)

func TestLoggerFormatsRedactionAndContext(t *testing.T) {
	var buf bytes.Buffer
	logger := observability.NewLoggerWithOptions(&buf, observability.LoggerOptions{
		Level:  slog.LevelDebug,
		Format: "json",
	})

	ctx := observability.WithTraceContext(context.Background(), "trace-bot-1", "req-bot-2")
	logger.InfoContext(ctx, "bot connected",
		slog.String("bot_fleet_token", "secret-token"),
		slog.String("bot_id", "bot-7"),
	)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal json log: %v", err)
	}
	if entry["service"] != "bot-fleet" {
		t.Fatalf("expected service=bot-fleet, got %v", entry["service"])
	}
	if entry["trace_id"] != "trace-bot-1" || entry["request_id"] != "req-bot-2" {
		t.Fatalf("expected trace_id/request_id in log entry, got %v", entry)
	}
	if entry["bot_fleet_token"] != "[REDACTED]" {
		t.Fatalf("expected secret redacted, got %v", entry["bot_fleet_token"])
	}

	var textBuf bytes.Buffer
	textLogger := observability.NewLoggerWithOptions(&textBuf, observability.LoggerOptions{
		Level:  observability.ParseLevel("debug"),
		Format: observability.DefaultFormatForEnv("development"),
	})
	textLogger.DebugContext(ctx, "debug trace", slog.String("password", "hunter2"))
	out := textBuf.String()
	if !strings.Contains(out, "level=DEBUG") || !strings.Contains(out, "password=[REDACTED]") {
		t.Fatalf("unexpected text log output: %s", out)
	}

	var ticketBuf bytes.Buffer
	ticketLogger := observability.NewLoggerWithOptions(&ticketBuf, observability.LoggerOptions{
		Level:  slog.LevelWarn,
		Format: "json",
	})
	ticketLogger.WarnContext(ctx, "dial failed",
		slog.String("error", `Get "ws://127.0.0.1:4000/socket/websocket?vsn=2.0.0&ws_ticket=secret-ticket-123": EOF`),
		slog.String("header", "bidpulse.v1, bidpulse-ticket.secret-ticket-456"),
	)
	ticketOut := ticketBuf.String()
	if strings.Contains(ticketOut, "secret-ticket-123") || strings.Contains(ticketOut, "secret-ticket-456") {
		t.Fatalf("expected ws_ticket values scrubbed from log output: %s", ticketOut)
	}
}
