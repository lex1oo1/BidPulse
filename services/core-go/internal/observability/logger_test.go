package observability_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/bidpulse/bidpulse/services/core-go/internal/observability"
)

func TestLoggerFormatsRedactionAndContext(t *testing.T) {
	var buf bytes.Buffer
	logger := observability.NewLoggerWithOptions(&buf, observability.LoggerOptions{
		Level:  slog.LevelDebug,
		Format: "json",
	})

	ctx := observability.WithTraceContext(context.Background(), "trace-123", "req-456")
	logger.InfoContext(ctx, "auth attempt",
		slog.String("password", "super-secret-value"),
		slog.String("ws_ticket", "ticket-xyz"),
		slog.String("user_id", "user-1"),
	)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal json log: %v (raw=%s)", err, buf.String())
	}
	if entry["service"] != "core-go" {
		t.Fatalf("expected service=core-go, got %v", entry["service"])
	}
	if entry["trace_id"] != "trace-123" || entry["request_id"] != "req-456" {
		t.Fatalf("expected trace_id and request_id from context, got %v", entry)
	}
	if entry["password"] != "[REDACTED]" || entry["ws_ticket"] != "[REDACTED]" {
		t.Fatalf("expected sensitive fields redacted, got %v", entry)
	}
	if entry["user_id"] != "user-1" {
		t.Fatalf("expected user_id=user-1, got %v", entry["user_id"])
	}

	var textBuf bytes.Buffer
	textLogger := observability.NewLoggerWithOptions(&textBuf, observability.LoggerOptions{
		Level:  observability.ParseLevel("warn"),
		Format: "text",
	})
	textLogger.Info("filtered info")
	if textBuf.Len() != 0 {
		t.Fatalf("expected info log filtered at warn level, got %s", textBuf.String())
	}
	textLogger.WarnContext(ctx, "text warning", slog.String("token", "abc"))
	out := textBuf.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "token=[REDACTED]") || !strings.Contains(out, "trace_id=trace-123") {
		t.Fatalf("unexpected text log output: %s", out)
	}
}

func TestDefaultFormatForEnv(t *testing.T) {
	if got := observability.DefaultFormatForEnv("production"); got != "json" {
		t.Fatalf("expected json for production, got %q", got)
	}
	if got := observability.DefaultFormatForEnv("development"); got != "text" {
		t.Fatalf("expected text for development, got %q", got)
	}
}
