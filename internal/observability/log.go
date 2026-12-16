package observability

import (
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// NewLogger is lore's JSON logger at level (debug, info, warn or
// error; info when empty), from LOG_LEVEL. A line logged with a context
// inside a span carries the span's trace_id and span_id.
func NewLogger(w io.Writer, level string) (*slog.Logger, error) {
	var l slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		l = slog.LevelDebug
	case "", "info":
		l = slog.LevelInfo
	case "warn", "warning":
		l = slog.LevelWarn
	case "error":
		l = slog.LevelError
	default:
		return nil, fmt.Errorf("observability: unknown log level %q", level)
	}
	return slog.New(traceHandler{slog.NewJSONHandler(w, &slog.HandlerOptions{Level: l})}), nil
}
