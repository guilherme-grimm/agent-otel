// Internal test package on purpose: package main cannot be imported, so a
// black-box main_test package has no way to reach run(). Only the CLI
// dispatch and the shutdown sequence are tested here; all other logic lives
// in importable internal/ packages with external _test suites.
package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/otelexport"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

func noEnv(string) (string, bool) { return "", false }

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "no args", args: nil, wantCode: 2, wantStderr: "usage"},
		{name: "unknown command", args: []string{"nope"}, wantCode: 2, wantStderr: "usage"},
		{name: "version", args: []string{"version"}, wantCode: 0, wantStdout: "dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			code := run(tt.args, noEnv, &stdout, &stderr)

			assert.Equal(t, tt.wantCode, code)
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
}

type countingExporter struct {
	mu    sync.Mutex
	spans int
}

func (e *countingExporter) ExportSpans(_ context.Context, s []sdktrace.ReadOnlySpan) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spans += len(s)
	return nil
}

func (*countingExporter) Shutdown(context.Context) error { return nil }

func (e *countingExporter) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.spans
}

func TestShutdownFlushesTelemetryEvenWhenStreamsOutlastTheBudget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		longStream bool
		wantErr    error
	}{
		{name: "idle server", longStream: false},
		{name: "stream outlasts budget", longStream: true, wantErr: context.DeadlineExceeded},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			started := make(chan struct{})
			srv := &http.Server{
				ReadHeaderTimeout: time.Second,
				Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusOK)
					_ = http.NewResponseController(w).Flush()
					close(started)
					<-r.Context().Done() // a stream that never ends on its own
				}),
			}
			var lc net.ListenConfig
			ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
			require.NoError(t, err)
			errc := make(chan error, 1)
			go func() { errc <- srv.Serve(ln) }()

			if tt.longStream {
				req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String(), http.NoBody)
				require.NoError(t, reqErr)
				go func() {
					resp, doErr := http.DefaultClient.Do(req)
					if doErr != nil {
						return
					}
					defer resp.Body.Close()
					_, _ = io.Copy(io.Discard, resp.Body) // keep streaming until the server cuts us off
				}()
				<-started
			}

			exp := &countingExporter{}
			tracing := otelexport.NewTracing(exp, otelexport.WithBatchOptions(sdktrace.WithBatchTimeout(time.Hour)))
			otelexport.NewCallRecorder(tracing).RecordCall(t.Context(), llm.Call{Harness: "claude-code"})

			err = shutdown(t.Context(), 200*time.Millisecond, srv, errc, nil, tracing)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, 1, exp.count(), "the batched span must be flushed in every case")
		})
	}
}
