package proxy_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/handler/proxy"
)

// sseBody approximates a short streamed model response.
var _sseBody = strings.Repeat("event: content_block_delta\ndata: {\"delta\":{\"text\":\"hello\"}}\n\n", 200)

// BenchmarkOverhead compares a direct round trip to one through the proxy.
// The difference is the proxy's per-request overhead.
func BenchmarkOverhead(b *testing.B) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, _sseBody)
	}))
	b.Cleanup(upstream.Close)
	u, err := url.Parse(upstream.URL)
	if err != nil {
		b.Fatal(err)
	}

	nop := exchange.ObserverFunc(func(context.Context, exchange.Exchange) {})
	h := proxy.New(b.Context(), u, nop)
	front := httptest.NewServer(h)
	b.Cleanup(front.Close)

	reqBody := strings.Repeat("x", 64<<10)

	for _, bc := range []struct {
		name   string
		target string
	}{
		{name: "direct", target: upstream.URL},
		{name: "proxied", target: front.URL},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				req, err := http.NewRequestWithContext(b.Context(), http.MethodPost,
					bc.target+"/v1/messages", strings.NewReader(reqBody))
				if err != nil {
					b.Fatal(err)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					b.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		})
	}
}
