// Package logging builds the structured logger used across the Go backend.
//
// Spec §9 requires observability; Phase 0 establishes structured logs with a
// request correlation id. OpenTelemetry tracing is wired in later in Phase 0
// / early phases on top of this.
package logging

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

// correlationKey is the context key under which a request correlation id is
// stored. Using an unexported type avoids collisions with other packages.
type correlationKey struct{}

// New returns a slog.Logger configured by level ("debug"|"info"|"warn"|
// "error") and format ("json"|"text").
func New(level, format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: parseLevel(level)}

	var handler slog.Handler
	if strings.EqualFold(format, "text") {
		handler = slog.NewTextHandler(os.Stdout, opts)
	} else {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.New(handler)
}

// WithCorrelationID returns a context carrying the given correlation id.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationKey{}, id)
}

// CorrelationID extracts the correlation id from ctx, or "" if absent.
func CorrelationID(ctx context.Context) string {
	if v, ok := ctx.Value(correlationKey{}).(string); ok {
		return v
	}
	return ""
}

func parseLevel(level string) slog.Level {
	switch strings.ToLower(level) {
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
