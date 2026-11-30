package anthropic_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/guilherme-grimm/agent-otel/internal/domain/anthropic"
	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

type callSink struct{ calls []llm.Call }

func (s *callSink) RecordCall(_ context.Context, c llm.Call) { s.calls = append(s.calls, c) }

func TestObserver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		ex        exchange.Exchange
		wantCalls int
	}{
		{name: "model call is recorded", ex: streamExchange(fixture(t, "end_turn_text.sse")), wantCalls: 1},
		{name: "health check is ignored", ex: exchange.Exchange{Method: http.MethodGet, Path: "/api/hello"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sink := &callSink{}

			anthropic.NewObserver(sink).Observe(t.Context(), tt.ex)

			assert.Len(t, sink.calls, tt.wantCalls)
		})
	}
}
