package hookapi_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
	"github.com/guilherme-grimm/agent-otel/internal/handler/hookapi"
)

// fakeNormalizer maps payload text to outcomes so the handler is tested in
// isolation from any harness format.
type fakeNormalizer struct{}

func (fakeNormalizer) Normalize(raw []byte, received time.Time) (event.Event, error) {
	switch string(raw) {
	case "ignored":
		return event.Event{}, event.ErrIgnored
	case "bad":
		return event.Event{}, event.ErrMalformed
	default:
		return event.Event{Kind: event.KindTurnStart, SessionID: string(raw), Time: received}, nil
	}
}

type sink struct {
	mu     sync.Mutex
	events []event.Event
	err    error
}

func (s *sink) Emit(_ context.Context, e event.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	return s.err
}

func TestHandler(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		harness    string
		body       string
		sinkErr    error
		wantStatus int
		wantEvents int
	}{
		{name: "accepted", harness: "fake", body: "s1", wantStatus: http.StatusAccepted, wantEvents: 1},
		{name: "ignored event", harness: "fake", body: "ignored", wantStatus: http.StatusNoContent},
		{name: "malformed payload", harness: "fake", body: "bad", wantStatus: http.StatusBadRequest},
		{name: "unknown harness", harness: "nope", body: "s1", wantStatus: http.StatusNotFound},
		{name: "oversized payload", harness: "fake", body: strings.Repeat("x", hookapi.MaxBody+1), wantStatus: http.StatusRequestEntityTooLarge},
		{name: "sink failure still accepted", harness: "fake", body: "s1", sinkErr: errors.New("boom"), wantStatus: http.StatusAccepted, wantEvents: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &sink{err: tt.sinkErr}
			mux := http.NewServeMux()
			mux.Handle(hookapi.Pattern, hookapi.New(
				map[string]event.Normalizer{"fake": fakeNormalizer{}}, s, slog.New(slog.DiscardHandler)))
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/"+tt.harness, strings.NewReader(tt.body))

			mux.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
			s.mu.Lock()
			defer s.mu.Unlock()
			assert.Len(t, s.events, tt.wantEvents)
			for _, e := range s.events {
				assert.False(t, e.Time.IsZero(), "receipt time is stamped")
			}
		})
	}
}

func TestOnlyPostIsRouted(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.Handle(hookapi.Pattern, hookapi.New(map[string]event.Normalizer{"fake": fakeNormalizer{}}, &sink{}, slog.New(slog.DiscardHandler)))
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hooks/fake", http.NoBody))

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}
