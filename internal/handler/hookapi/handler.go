package hookapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
)

const MaxBody = 1 << 20

const Pattern = "POST /hooks/{harness}"

type Handler struct {
	normalizers map[string]event.Normalizer
	sink        event.Sink
	logger      *slog.Logger
	now         func() time.Time
}

func New(normalizers map[string]event.Normalizer, sink event.Sink, logger *slog.Logger) *Handler {
	return &Handler{normalizers: normalizers, sink: sink, logger: logger, now: time.Now}
}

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
