package observability

import (
	"io"
	"log/slog"
	"os"
)

func NewLogger(out io.Writer, level slog.Level) *slog.Logger {
	if out == nil {
		out = os.Stdout
	}
	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{
		Level: level,
	}).WithAttrs([]slog.Attr{
		slog.String("service", "bot-fleet"),
	})
	return slog.New(handler)
}
