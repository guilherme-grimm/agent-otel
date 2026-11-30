// Package hookapi receives harness hook events over HTTP.
package hookapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
)

// MaxBody caps a hook payload. Tool inputs and responses can be large, but
// nothing past the identifiers is read.
const MaxBody = 1 << 20

// Pattern is the route the receiver is mounted on.
const Pattern = "POST /hooks/{harness}"

// Handler normalizes hook payloads and emits them to a Sink.
type Handler struct {
	normalizers map[string]event.Normalizer
	sink        event.Sink
	logger      *slog.Logger
	now         func() time.Time
}

// New returns a Handler. normalizers is keyed by the {harness} path value.
func New(normalizers map[string]event.Normalizer, sink event.Sink, logger *slog.Logger) *Handler {
	return &Handler{normalizers: normalizers, sink: sink, logger: logger, now: time.Now}
}

// ServeHTTP answers 202 when an event was accepted, 204 when it is valid but
// untracked, and 4xx for unknown harnesses, bad or oversized payloads.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	received := h.now()
	n, ok := h.normalizers[r.PathValue("harness")]
	if !ok {
		http.Error(w, "unknown harness", http.StatusNotFound)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		if mbe := (*http.MaxBytesError)(nil); errors.As(err, &mbe) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}

	ev, err := n.Normalize(body, received)
	switch {
	case errors.Is(err, event.ErrIgnored):
		w.WriteHeader(http.StatusNoContent)
		return
	case err != nil:
		h.logger.Debug("hook: rejected payload", slog.String("error", err.Error()))
		http.Error(w, "malformed hook payload", http.StatusBadRequest)
		return
	}

	if err := h.sink.Emit(r.Context(), ev); err != nil {
		h.logger.Warn("hook: sink failed", slog.String("kind", string(ev.Kind)), slog.String("error", err.Error()))
	}
	w.WriteHeader(http.StatusAccepted)
}
