package observability

import (
	"context"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
)

var (
	dsnCredPattern        = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^:\s/@]+:)[^@\s/]+(@)`)
	secretQueryArgPattern = regexp.MustCompile(`(?i)((?:ws_ticket|token|password|secret)=)[^&\s"']+`)
)

type ctxKey string

const (
	traceIDKey   ctxKey = "trace_id"
	requestIDKey ctxKey = "request_id"
)

var sensitiveAttrKeys = map[string]struct{}{
	"password":               {},
	"token":                  {},
	"secret":                 {},
	"authorization":          {},
	"cookie":                 {},
	"ws_ticket":              {},
	"csrf_token":             {},
	"webhook_secret":         {},
	"database_url":           {},
	"redis_password":         {},
	"session_hash_pepper":    {},
	"webhook_encryption_key": {},
	"bot_fleet_token":        {},
	"grpc_auth_token":        {},
}

// LoggerOptions configures structured slog initialization.
type LoggerOptions struct {
	Level  slog.Level
	Format string
}

// ParseLevel converts a string log level into slog.Level, defaulting to slog.LevelInfo.
func ParseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// DefaultFormatForEnv returns "json" for production and "text" for local/dev/test.
func DefaultFormatForEnv(appEnv string) string {
	if strings.EqualFold(strings.TrimSpace(appEnv), "production") {
		return "json"
	}
	return "text"
}

// NewLogger creates a JSON slog.Logger with secret redaction and context propagation.
func NewLogger(out io.Writer, level slog.Level) *slog.Logger {
	return NewLoggerWithOptions(out, LoggerOptions{
		Level:  level,
		Format: "json",
	})
}

// NewLoggerWithOptions creates a slog.Logger configured with the given level and format ("json" or "text").
func NewLoggerWithOptions(out io.Writer, opts LoggerOptions) *slog.Logger {
	if out == nil {
		out = os.Stdout
	}
	handlerOpts := &slog.HandlerOptions{
		Level:       opts.Level,
		ReplaceAttr: redactSensitiveAttr,
	}

	var base slog.Handler
	if strings.EqualFold(strings.TrimSpace(opts.Format), "text") {
		base = slog.NewTextHandler(out, handlerOpts)
	} else {
		base = slog.NewJSONHandler(out, handlerOpts)
	}
	base = base.WithAttrs([]slog.Attr{slog.String("service", "core-go")})
	return slog.New(&contextHandler{next: base})
}

func redactSensitiveAttr(_ []string, a slog.Attr) slog.Attr {
	if _, redacted := sensitiveAttrKeys[strings.ToLower(strings.TrimSpace(a.Key))]; redacted {
		return slog.String(a.Key, "[REDACTED]")
	}
	if a.Value.Kind() == slog.KindString {
		val := a.Value.String()
		scrubbed := dsnCredPattern.ReplaceAllString(val, "$1[REDACTED]$2")
		scrubbed = secretQueryArgPattern.ReplaceAllString(scrubbed, "$1[REDACTED]")
		if scrubbed != val {
			return slog.String(a.Key, scrubbed)
		}
	}
	return a
}

type contextHandler struct {
	next     slog.Handler
	hasTrace bool
	hasReqID bool
}

func (h *contextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *contextHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx != nil {
		traceID := TraceIDFromContext(ctx)
		reqID := RequestIDFromContext(ctx)
		if (traceID != "" && !h.hasTrace) || (reqID != "" && !h.hasReqID) {
			hasTraceAttr := h.hasTrace
			hasReqAttr := h.hasReqID
			r.Attrs(func(a slog.Attr) bool {
				switch a.Key {
				case "trace_id":
					hasTraceAttr = true
				case "request_id":
					hasReqAttr = true
				}
				return !hasTraceAttr || !hasReqAttr
			})
			rec := r.Clone()
			if traceID != "" && !hasTraceAttr {
				rec.AddAttrs(slog.String("trace_id", traceID))
			}
			if reqID != "" && !hasReqAttr {
				rec.AddAttrs(slog.String("request_id", reqID))
			}
			return h.next.Handle(ctx, rec)
		}
	}
	return h.next.Handle(ctx, r)
}

func (h *contextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	hasTrace := h.hasTrace
	hasReqID := h.hasReqID
	for _, a := range attrs {
		switch a.Key {
		case "trace_id":
			hasTrace = true
		case "request_id":
			hasReqID = true
		}
	}
	return &contextHandler{
		next:     h.next.WithAttrs(attrs),
		hasTrace: hasTrace,
		hasReqID: hasReqID,
	}
}

func (h *contextHandler) WithGroup(name string) slog.Handler {
	return &contextHandler{
		next:     h.next.WithGroup(name),
		hasTrace: h.hasTrace,
		hasReqID: h.hasReqID,
	}
}

func WithTraceContext(ctx context.Context, traceID, requestID string) context.Context {
	if traceID != "" {
		ctx = context.WithValue(ctx, traceIDKey, traceID)
	}
	if requestID != "" {
		ctx = context.WithValue(ctx, requestIDKey, requestID)
	}
	return ctx
}

func TraceIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(traceIDKey).(string); ok {
		return v
	}
	return ""
}

func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}

func LoggerFromContext(ctx context.Context, base *slog.Logger) *slog.Logger {
	if base == nil {
		base = slog.Default()
	}
	traceID := TraceIDFromContext(ctx)
	requestID := RequestIDFromContext(ctx)
	if traceID == "" && requestID == "" {
		return base
	}
	return base.With(
		slog.String("trace_id", traceID),
		slog.String("request_id", requestID),
	)
}
