package logobserver_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/logobserver"
	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
)

func TestObserve(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		ex          exchange.Exchange
		wantContain []string
		wantAbsent  []string
	}{
		{
			name: "success",
			ex: exchange.Exchange{
				Method: http.MethodPost, Path: "/v1/messages", Status: http.StatusOK,
				Start: start, Headers: start.Add(100 * time.Millisecond), End: start.Add(time.Second),
				RequestHeader: http.Header{"Authorization": {exchange.Redacted}},
				RequestBody:   []byte(`{"prompt":"top secret prompt"}`),
			},
			wantContain: []string{"path=/v1/messages", "status=200", "duration=1s", "ttfb=100ms"},
			wantAbsent:  []string{"error=", "truncated", "top secret prompt", "Authorization"},
		},
		{
			name: "failure",
			ex: exchange.Exchange{
				Method: http.MethodPost, Path: "/v1/messages",
				Start: start, End: start.Add(time.Second), Err: errors.New("connection refused"),
			},
			wantContain: []string{"status=0", `error="connection refused"`},
			wantAbsent:  []string{"ttfb="},
		},
		{
			name: "truncated",
			ex: exchange.Exchange{
				Path: "/v1/messages", Start: start, End: start, ResponseTruncated: true,
			},
			wantContain: []string{"truncated=true"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			logobserver.New(logger).Observe(t.Context(), tt.ex)

			for _, s := range tt.wantContain {
				assert.Contains(t, buf.String(), s)
			}
			for _, s := range tt.wantAbsent {
				assert.NotContains(t, buf.String(), s)
			}
		})
	}
}
