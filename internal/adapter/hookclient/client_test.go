package hookclient_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/hookclient"
)

func TestSend(t *testing.T) {
	t.Parallel()

	const timeout = 100 * time.Millisecond

	closedURL := func(t *testing.T) string {
		t.Helper()
		var lc net.ListenConfig
		l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
		require.NoError(t, err)
		addr := l.Addr().String()
		require.NoError(t, l.Close())
		return "http://" + addr + "/hooks/claude-code"
	}
	server := func(h http.HandlerFunc) func(t *testing.T) string {
		return func(t *testing.T) string {
			t.Helper()
			srv := httptest.NewServer(h)
			t.Cleanup(srv.Close)
			return srv.URL + "/hooks/claude-code"
		}
	}

	tests := []struct {
		name    string
		url     func(t *testing.T) string
		wantErr bool
	}{
		{
			name: "accepted",
			url: server(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				if string(b) != `{"hook_event_name":"Stop"}` || r.Header.Get("Content-Type") != "application/json" {
					w.WriteHeader(http.StatusTeapot)
					return
				}
				w.WriteHeader(http.StatusAccepted)
			}),
		},
		{name: "sidecar down", url: closedURL, wantErr: true},
		{
			name: "redirects are not followed",
			url: server(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/elsewhere" {
					http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
					return
				}
				w.WriteHeader(http.StatusAccepted) // must never be reached
			}),
			wantErr: true,
		},
		{
			name: "rejected",
			url: server(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
			}),
			wantErr: true,
		},
		{
			name: "slow sidecar is abandoned at the timeout",
			url: server(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-time.After(5 * time.Second):
				case <-r.Context().Done():
				}
				w.WriteHeader(http.StatusAccepted)
			}),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			url := tt.url(t)
			start := time.Now()

			err := hookclient.Send(t.Context(), hookclient.NewHTTPClient(), url, []byte(`{"hook_event_name":"Stop"}`), timeout)

			assert.Less(t, time.Since(start), timeout+200*time.Millisecond, "must never hold up the agent")
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}
