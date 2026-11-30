package exchange_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
)

func TestRedactHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   http.Header
		want http.Header
	}{
		{
			name: "nil",
			in:   nil,
			want: http.Header{},
		},
		{
			name: "no sensitive headers",
			in:   http.Header{"Content-Type": {"application/json"}},
			want: http.Header{"Content-Type": {"application/json"}},
		},
		{
			name: "all sensitive headers",
			in: http.Header{
				"Authorization":       {"Bearer sk-secret"},
				"Proxy-Authorization": {"Basic abc"},
				"X-Api-Key":           {"sk-ant-secret"},
				"Cookie":              {"a=b"},
				"Set-Cookie":          {"c=d", "e=f"},
				"Anthropic-Version":   {"2023-06-01"},
			},
			want: http.Header{
				"Authorization":       {exchange.Redacted},
				"Proxy-Authorization": {exchange.Redacted},
				"X-Api-Key":           {exchange.Redacted},
				"Cookie":              {exchange.Redacted},
				"Set-Cookie":          {exchange.Redacted},
				"Anthropic-Version":   {"2023-06-01"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			before := tt.in.Clone()

			got := exchange.RedactHeader(tt.in)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, before, tt.in, "input must not be modified")
		})
	}
}

func TestFanout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		observers int
	}{
		{name: "none", observers: 0},
		{name: "one", observers: 1},
		{name: "several in order", observers: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got []int
			obs := make([]exchange.Observer, 0, tt.observers)
			for i := range tt.observers {
				obs = append(obs, exchange.ObserverFunc(func(_ context.Context, ex exchange.Exchange) {
					assert.Equal(t, "/v1/messages", ex.Path)
					got = append(got, i)
				}))
			}

			exchange.Fanout(obs...).Observe(t.Context(), exchange.Exchange{Path: "/v1/messages"})

			assert.Len(t, got, tt.observers)
			for i, v := range got {
				assert.Equal(t, i, v)
			}
		})
	}
}
