// Package logobserver is an exchange.Observer that logs a one-line summary
// of every proxied exchange at debug level. It never logs headers or bodies.
package logobserver

import (
	"context"
	"log/slog"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
)

// Observer logs exchange summaries.
type Observer struct {
	logger *slog.Logger
}

// New returns an Observer writing to logger.
func New(logger *slog.Logger) *Observer {
	return &Observer{logger: logger}
}

// Observe logs one exchange.
func (o *Observer) Observe(ctx context.Context, ex exchange.Exchange) {
	attrs := []slog.Attr{
		slog.String("method", ex.Method),
		slog.String("path", ex.Path),
		slog.Int("status", ex.Status),
		slog.Duration("duration", ex.End.Sub(ex.Start)),
		slog.Int("request_bytes", len(ex.RequestBody)),
		slog.Int("response_bytes", len(ex.ResponseBody)),
		slog.Int("chunks", len(ex.Chunks)),
	}
	if !ex.Headers.IsZero() {
		attrs = append(attrs, slog.Duration("ttfb", ex.Headers.Sub(ex.Start)))
	}
	if ex.RequestTruncated || ex.ResponseTruncated {
		attrs = append(attrs, slog.Bool("truncated", true))
	}
	if ex.Err != nil {
		attrs = append(attrs, slog.String("error", ex.Err.Error()))
	}
	o.logger.LogAttrs(ctx, slog.LevelDebug, "proxy exchange", attrs...)
}
