package httpapi_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/handler/httpapi"
)

func TestPrefixed(t *testing.T) {
	t.Parallel()

	proxied := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "proxy:"+r.URL.Path)
	})
	h := httpapi.Prefixed("/anthropic", proxied, httpapi.NewMux())

	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantBody   string
	}{
		{
			name: "proxied", method: http.MethodPost, target: "/anthropic/v1/messages",
			wantStatus: http.StatusOK, wantBody: "proxy:/v1/messages",
		},
		{
			name: "double slash is not redirected", method: http.MethodPost, target: "/anthropic//v1/messages",
			wantStatus: http.StatusOK, wantBody: "proxy://v1/messages",
		},
		{
			name: "dot segments are not redirected", method: http.MethodPost, target: "/anthropic/v1/../v1/messages",
			wantStatus: http.StatusOK, wantBody: "proxy:/v1/../v1/messages",
		},
		{
			name: "health still served", method: http.MethodGet, target: "/healthz",
			wantStatus: http.StatusOK,
		},
		{
			name: "bare prefix is not proxied", method: http.MethodGet, target: "/anthropic",
			wantStatus: http.StatusNotFound,
		},
		{
			name: "similar prefix is not proxied", method: http.MethodGet, target: "/anthropicx/v1",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(t.Context(), tt.method, tt.target, http.NoBody)

			h.ServeHTTP(rec, req)

			require.Equal(t, tt.wantStatus, rec.Code)
			if tt.wantBody != "" {
				assert.Equal(t, tt.wantBody, rec.Body.String())
			}
		})
	}
}
