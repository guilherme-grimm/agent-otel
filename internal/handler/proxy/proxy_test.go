package proxy_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/handler/proxy"
)

const _wait = 2 * time.Second

// recorder is an Observer that forwards exchanges to a channel.
type recorder struct{ ch chan exchange.Exchange }

func newRecorder() *recorder { return &recorder{ch: make(chan exchange.Exchange, 64)} }

func (r *recorder) Observe(_ context.Context, ex exchange.Exchange) { r.ch <- ex }

func (r *recorder) next(t *testing.T) exchange.Exchange {
	t.Helper()
	select {
	case ex := <-r.ch:
		return ex
	case <-time.After(_wait):
		require.FailNow(t, "no exchange observed")
		return exchange.Exchange{}
	}
}

// setup starts upstream and a proxy in front of it, returning the proxy URL.
func setup(
	t *testing.T, upstream http.Handler, obs exchange.Observer, opts ...proxy.Option,
) (string, *proxy.Handler) {
	t.Helper()

	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	u, err := url.Parse(up.URL)
	require.NoError(t, err)

	return front(t, u, obs, opts...)
}

// front starts a proxy to u and closes it at the end of the test.
func front(
	t *testing.T, u *url.URL, obs exchange.Observer, opts ...proxy.Option,
) (string, *proxy.Handler) {
	t.Helper()

	h := proxy.New(t.Context(), u, obs, opts...)
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.Close()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), _wait)
		defer cancel()
		assert.NoError(t, h.Close(ctx))
	})
	return srv.URL, h
}

// closedPort returns a URL nothing listens on.
func closedPort(t *testing.T) *url.URL {
	t.Helper()
	var lc net.ListenConfig
	l, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return &url.URL{Scheme: "http", Host: addr}
}

func request(t *testing.T, method, target, body string, hdr http.Header) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	require.NoError(t, err)
	maps.Copy(req.Header, hdr)
	return req
}

type result struct {
	status int
	header http.Header
	body   string
}

// roundTrip sends a request and returns the response with its body fully
// read and closed.
func roundTrip(t *testing.T, method, target, body string, hdr http.Header) result {
	t.Helper()
	resp, err := http.DefaultClient.Do(request(t, method, target, body, hdr))
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return result{status: resp.StatusCode, header: resp.Header, body: string(b)}
}

func flush(w http.ResponseWriter) {
	_ = http.NewResponseController(w).Flush()
}

// echo replies with the request body and records what upstream saw.
type echo struct {
	mu   sync.Mutex
	path string
	qry  string
	body []byte
	hdr  http.Header
}

func (e *echo) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	e.mu.Lock()
	e.path, e.qry, e.body, e.hdr = r.URL.Path, r.URL.RawQuery, b, r.Header.Clone()
	e.mu.Unlock()
	w.Header().Set("X-Upstream", "yes")
	w.WriteHeader(http.StatusCreated)
	_, _ = w.Write(b)
}

func TestPassthrough(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "get hello", method: http.MethodGet, path: "/api/hello"},
		{name: "post messages", method: http.MethodPost, path: "/v1/messages", body: `{"model":"m","stream":true}`},
		{name: "query preserved", method: http.MethodGet, path: "/v1/models?limit=2&after=x"},
		{name: "large body", method: http.MethodPost, path: "/v1/messages", body: strings.Repeat("x", 1<<20)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			up := &echo{}
			base, _ := setup(t, up, newRecorder())

			got := roundTrip(t, tt.method, base+tt.path, tt.body,
				http.Header{"Anthropic-Version": {"2023-06-01"}})

			assert.Equal(t, http.StatusCreated, got.status)
			assert.Equal(t, "yes", got.header.Get("X-Upstream"))
			assert.Equal(t, tt.body, got.body)

			wantURL, err := url.Parse(tt.path)
			require.NoError(t, err)
			up.mu.Lock()
			defer up.mu.Unlock()
			assert.Equal(t, wantURL.Path, up.path)
			assert.Equal(t, wantURL.RawQuery, up.qry)
			assert.Equal(t, tt.body, string(up.body))
			assert.Equal(t, "2023-06-01", up.hdr.Get("Anthropic-Version"))
			assert.Empty(t, up.hdr.Get("X-Forwarded-For"), "client address must not leak upstream")
		})
	}
}

func TestStreamingIsNotBuffered(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {}\n\n")
		flush(w)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		_, _ = io.WriteString(w, "event: message_stop\ndata: {}\n\n")
	})
	base, _ := setup(t, upstream, newRecorder())

	//nolint:bodyclose // closed by the deferred body.Close; the analyzer cannot follow the goroutine read
	resp, err := http.DefaultClient.Do(request(t, http.MethodPost, base+"/v1/messages", "{}", nil))
	require.NoError(t, err)
	body := resp.Body
	defer body.Close()

	first := make(chan string, 1)
	go func() {
		buf := make([]byte, 64)
		n, _ := body.Read(buf)
		first <- string(buf[:n])
	}()

	select {
	case got := <-first:
		assert.Contains(t, got, "message_start")
	case <-time.After(_wait):
		require.FailNow(t, "first SSE chunk was buffered until upstream finished")
	}
	close(release)
	rest, err := io.ReadAll(body)
	require.NoError(t, err)
	assert.Contains(t, string(rest), "message_stop")
}

func TestObservedExchange(t *testing.T) {
	t.Parallel()

	upstream := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Set-Cookie", "session=secret")
		for _, ev := range []string{"a", "b", "c"} {
			_, _ = io.WriteString(w, "data: "+ev+"\n\n")
			flush(w)
			time.Sleep(5 * time.Millisecond)
		}
	})
	rec := newRecorder()
	base, _ := setup(t, upstream, rec)

	roundTrip(t, http.MethodPost, base+"/v1/messages", `{"q":1}`, http.Header{
		"Authorization":            {"Bearer sk-secret"},
		"X-Api-Key":                {"sk-ant-secret"},
		"X-Claude-Code-Session-Id": {"s1"},
	})

	ex := rec.next(t)

	assert.Equal(t, http.MethodPost, ex.Method)
	assert.Equal(t, "/v1/messages", ex.Path)
	assert.Equal(t, http.StatusOK, ex.Status)
	assert.JSONEq(t, `{"q":1}`, string(ex.RequestBody))
	assert.Equal(t, "data: a\n\ndata: b\n\ndata: c\n\n", string(ex.ResponseBody))
	assert.False(t, ex.RequestTruncated)
	assert.False(t, ex.ResponseTruncated)
	require.NoError(t, ex.Err)

	assert.Equal(t, exchange.Redacted, ex.RequestHeader.Get("Authorization"))
	assert.Equal(t, exchange.Redacted, ex.RequestHeader.Get("X-Api-Key"))
	assert.Equal(t, exchange.Redacted, ex.ResponseHeader.Get("Set-Cookie"))
	assert.Equal(t, "s1", ex.RequestHeader.Get("X-Claude-Code-Session-Id"))

	require.NotEmpty(t, ex.Chunks)
	assert.Zero(t, ex.Chunks[0].Offset)
	for i := 1; i < len(ex.Chunks); i++ {
		assert.Greater(t, ex.Chunks[i].Offset, ex.Chunks[i-1].Offset)
		assert.False(t, ex.Chunks[i].At.Before(ex.Chunks[i-1].At))
	}
	assert.False(t, ex.Headers.Before(ex.Start))
	assert.False(t, ex.End.Before(ex.Headers))
}

func TestPanickingObserverDoesNotAffectResponses(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	calls := 0
	seen := make(chan struct{}, 1)
	obs := exchange.ObserverFunc(func(context.Context, exchange.Exchange) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			panic("observer exploded")
		}
		seen <- struct{}{}
	})
	base, _ := setup(t, &echo{}, obs, proxy.WithLogger(slog.New(slog.DiscardHandler)))

	for range 2 {
		got := roundTrip(t, http.MethodPost, base+"/v1/messages", "ping", nil)
		assert.Equal(t, "ping", got.body)
	}

	select {
	case <-seen:
	case <-time.After(_wait):
		require.FailNow(t, "worker did not survive the observer panic")
	}
}

func TestUpstreamFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		upstream   func(t *testing.T) *url.URL
		wantStatus int
		wantErr    bool
	}{
		{
			name: "upstream 500 passes through",
			upstream: func(t *testing.T) *url.URL {
				t.Helper()
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, `{"error":"overloaded"}`, http.StatusInternalServerError)
				}))
				t.Cleanup(srv.Close)
				u, err := url.Parse(srv.URL)
				require.NoError(t, err)
				return u
			},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "connection refused is a 502 with error recorded",
			upstream:   closedPort,
			wantStatus: http.StatusBadGateway,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := newRecorder()
			base, _ := front(t, tt.upstream(t), rec, proxy.WithLogger(slog.New(slog.DiscardHandler)))

			got := roundTrip(t, http.MethodPost, base+"/v1/messages", "{}", nil)

			assert.Equal(t, tt.wantStatus, got.status)
			ex := rec.next(t)
			if tt.wantErr {
				require.Error(t, ex.Err)
				assert.Zero(t, ex.Status)
				return
			}
			require.NoError(t, ex.Err)
			assert.Equal(t, tt.wantStatus, ex.Status)
		})
	}
}

func TestClientCancelCancelsUpstream(t *testing.T) {
	t.Parallel()

	upstreamCanceled := make(chan struct{})
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: start\n\n")
		flush(w)
		<-r.Context().Done()
		close(upstreamCanceled)
	})
	rec := newRecorder()
	base, _ := setup(t, upstream, rec, proxy.WithLogger(slog.New(slog.DiscardHandler)))

	ctx, cancel := context.WithCancel(t.Context())
	req := request(t, http.MethodPost, base+"/v1/messages", "{}", nil).WithContext(ctx)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	buf := make([]byte, 32)
	_, err = resp.Body.Read(buf)
	require.NoError(t, err)

	cancel()

	select {
	case <-upstreamCanceled:
	case <-time.After(_wait):
		require.FailNow(t, "upstream request was not canceled")
	}
	ex := rec.next(t)
	require.Error(t, ex.Err, "a stream cut short must be recorded as failed")
}

func TestAuthHeadersNeverLogged(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	var mu sync.Mutex
	logger := slog.New(slog.NewTextHandler(&lockedWriter{w: &logs, mu: &mu},
		&slog.HandlerOptions{Level: slog.LevelDebug}))
	base, _ := front(t, closedPort(t), newRecorder(), proxy.WithLogger(logger))

	roundTrip(t, http.MethodPost, base+"/v1/messages", "{}", http.Header{
		"Authorization": {"Bearer sk-very-secret"},
		"X-Api-Key":     {"sk-ant-very-secret"},
	})

	mu.Lock()
	defer mu.Unlock()
	require.NotEmpty(t, logs.String(), "the upstream failure should have been logged")
	assert.NotContains(t, logs.String(), "very-secret")
}

func TestCaptureIsCappedButResponseIsComplete(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	base, _ := setup(t, &echo{}, rec, proxy.WithMaxCapture(8), proxy.WithMaxChunks(1))
	body := strings.Repeat("abcdefgh", 1000)

	got := roundTrip(t, http.MethodPost, base+"/v1/messages", body, nil)
	assert.Equal(t, body, got.body)

	ex := rec.next(t)
	assert.Equal(t, "abcdefgh", string(ex.RequestBody))
	assert.Equal(t, "abcdefgh", string(ex.ResponseBody))
	assert.True(t, ex.RequestTruncated)
	assert.True(t, ex.ResponseTruncated)
	assert.Len(t, ex.Chunks, 1)
}

func TestSlowObserverDropsInsteadOfBlocking(t *testing.T) {
	t.Parallel()

	block := make(chan struct{})
	obs := exchange.ObserverFunc(func(ctx context.Context, _ exchange.Exchange) {
		select {
		case <-block:
		case <-ctx.Done():
		}
	})
	base, h := setup(t, &echo{}, obs, proxy.WithQueueSize(1))
	defer close(block)

	const n = 10
	start := time.Now()
	for range n {
		roundTrip(t, http.MethodPost, base+"/v1/messages", "x", nil)
	}

	assert.Less(t, time.Since(start), _wait)
	assert.Eventually(t, func() bool { return h.Dropped() >= n-2 }, _wait, 10*time.Millisecond,
		"one exchange in the observer and one queued; the rest must be dropped")
}

func TestServesAfterClose(t *testing.T) {
	t.Parallel()

	rec := newRecorder()
	base, h := setup(t, &echo{}, rec)

	roundTrip(t, http.MethodPost, base+"/v1/messages", "before", nil)
	require.NoError(t, h.Close(t.Context()))
	assert.Equal(t, "before", string(rec.next(t).RequestBody), "Close drains queued exchanges")

	got := roundTrip(t, http.MethodPost, base+"/v1/messages", "after", nil)
	assert.Equal(t, "after", got.body, "fail-open: traffic still flows after Close")
	require.NoError(t, h.Close(t.Context()), "Close is idempotent")
}

func TestCloseHonorsContext(t *testing.T) {
	t.Parallel()

	block := make(chan struct{})
	defer close(block)
	obs := exchange.ObserverFunc(func(context.Context, exchange.Exchange) { <-block })
	up := httptest.NewServer(&echo{})
	t.Cleanup(up.Close)
	u, err := url.Parse(up.URL)
	require.NoError(t, err)
	h := proxy.New(t.Context(), u, obs)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	roundTrip(t, http.MethodPost, srv.URL+"/v1/messages", "x", nil)

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	assert.ErrorIs(t, h.Close(ctx), context.DeadlineExceeded)
}

type lockedWriter struct {
	w  io.Writer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestUnparsableQueryIsPreserved(t *testing.T) {
	t.Parallel()

	up := &echo{}
	base, _ := setup(t, up, newRecorder())

	roundTrip(t, http.MethodGet, base+"/v1/models?limit=2&after=a;b", "", nil)

	up.mu.Lock()
	defer up.mu.Unlock()
	assert.Equal(t, "limit=2&after=a;b", up.qry)
}

func TestEarlyResponseMarksRequestCaptureIncomplete(t *testing.T) {
	t.Parallel()

	upstream := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized) // body never read
	})
	rec := newRecorder()
	base, _ := setup(t, upstream, rec, proxy.WithLogger(slog.New(slog.DiscardHandler)))

	resp, err := http.DefaultClient.Do(request(t, http.MethodPost, base+"/v1/messages",
		strings.Repeat("x", 16<<20), nil))
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}

	ex := rec.next(t)
	assert.True(t, ex.RequestTruncated, "a request body upstream never finished reading is not complete")
}

func TestCompressionIsNotNegotiatedOnClientsBehalf(t *testing.T) {
	t.Parallel()

	gotEncoding := make(chan string, 1)
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotEncoding <- r.Header.Get("Accept-Encoding")
		_, _ = io.WriteString(w, "ok")
	})
	base, _ := setup(t, upstream, newRecorder())

	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	resp, err := client.Do(request(t, http.MethodGet, base+"/v1/models", "", nil))
	require.NoError(t, err)
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	assert.Empty(t, <-gotEncoding, "upstream must see exactly the client's Accept-Encoding")
}

func TestProtocolUpgradePassesThrough(t *testing.T) {
	t.Parallel()

	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "echo" {
			http.Error(w, "upgrade required", http.StatusUpgradeRequired)
			return
		}
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
		_ = rw.Flush()
		line, _ := rw.ReadString('\n')
		_, _ = rw.WriteString(line)
		_ = rw.Flush()
	})
	rec := newRecorder()
	base, _ := setup(t, upstream, rec)
	u, err := url.Parse(base)
	require.NoError(t, err)

	var d net.Dialer
	conn, err := d.DialContext(t.Context(), "tcp", u.Host)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(_wait)))
	_, err = io.WriteString(conn, "GET /v1/realtime HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
	require.NoError(t, err)

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)

	_, err = io.WriteString(conn, "ping\n")
	require.NoError(t, err)
	line, err := br.ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, "ping\n", line)
	assert.Equal(t, http.StatusSwitchingProtocols, rec.next(t).Status)
}

func TestQueueByteBudget(t *testing.T) {
	t.Parallel()

	block := make(chan struct{})
	obs := exchange.ObserverFunc(func(ctx context.Context, _ exchange.Exchange) {
		select {
		case <-block:
		case <-ctx.Done():
		}
	})
	base, h := setup(t, &echo{}, obs, proxy.WithQueueSize(100), proxy.WithQueueBytes(1024))
	defer close(block)

	for range 5 {
		roundTrip(t, http.MethodPost, base+"/v1/messages", strings.Repeat("x", 200), nil)
	}

	// Each exchange holds 400 bytes (request + echoed response). Bytes count
	// until observed, so two fit the 1024 byte budget and three are dropped.
	assert.Eventually(t, func() bool { return h.Dropped() == 3 }, _wait, 10*time.Millisecond)
}
