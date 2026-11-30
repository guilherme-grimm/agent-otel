// Package proxy is a transparent, fail-open reverse proxy for LLM APIs.
//
// It streams requests and responses through untouched and without added
// buffering, while teeing capped copies of both bodies into an
// exchange.Exchange that is handed to an Observer off the request path.
// Nothing on the observation side can fail or slow a proxied request.
package proxy

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
)

const (
	_defaultMaxCapture = 32 << 20
	_defaultMaxChunks  = 4096
	_defaultQueueSize  = 256
)

// Option configures a Handler.
type Option func(*options)

type options struct {
	logger     *slog.Logger
	transport  http.RoundTripper
	maxCapture int
	maxChunks  int
	queueSize  int
}

// WithLogger sets the logger. Headers are never logged.
func WithLogger(l *slog.Logger) Option { return func(o *options) { o.logger = l } }

// WithTransport sets the upstream RoundTripper.
func WithTransport(rt http.RoundTripper) Option { return func(o *options) { o.transport = rt } }

// WithMaxCapture caps how many bytes of each body are captured.
func WithMaxCapture(n int) Option { return func(o *options) { o.maxCapture = n } }

// WithMaxChunks caps how many response chunk timestamps are recorded.
func WithMaxChunks(n int) Option { return func(o *options) { o.maxChunks = n } }

// WithQueueSize sets how many completed exchanges may wait for the Observer
// before new ones are dropped.
func WithQueueSize(n int) Option { return func(o *options) { o.queueSize = n } }

// Handler is the proxy. Create it with New and release it with Close.
type Handler struct {
	rp         *httputil.ReverseProxy
	dispatch   *dispatcher
	logger     *slog.Logger
	maxCapture int
	maxChunks  int
}

// New returns a proxy forwarding to upstream. ctx bounds the background
// observer worker: canceling it aborts in-flight observations.
func New(ctx context.Context, upstream *url.URL, obs exchange.Observer, opts ...Option) *Handler {
	o := options{
		logger:     slog.New(slog.DiscardHandler),
		transport:  http.DefaultTransport,
		maxCapture: _defaultMaxCapture,
		maxChunks:  _defaultMaxChunks,
		queueSize:  _defaultQueueSize,
	}
	for _, opt := range opts {
		opt(&o)
	}

	h := &Handler{
		dispatch:   newDispatcher(ctx, obs, o.queueSize, o.logger),
		logger:     o.logger,
		maxCapture: o.maxCapture,
		maxChunks:  o.maxChunks,
	}
	h.rp = &httputil.ReverseProxy{
		Rewrite:        func(r *httputil.ProxyRequest) { r.SetURL(upstream) },
		Transport:      o.transport,
		FlushInterval:  -1,
		ModifyResponse: h.modifyResponse,
		ErrorHandler:   h.errorHandler,
		ErrorLog:       slog.NewLogLogger(o.logger.Handler(), slog.LevelWarn),
	}
	return h
}

// ServeHTTP proxies one request.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	st := &state{
		start:  time.Now(),
		method: r.Method,
		path:   r.URL.Path,
		reqHdr: exchange.RedactHeader(r.Header),
	}
	if r.Body != nil && r.Body != http.NoBody {
		st.req = &requestTee{body: r.Body, capture: newCapture(h.maxCapture)}
		r.Body = st.req
	}
	h.rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), stateKey{}, st)))
}

// Dropped reports how many exchanges were dropped because the observer
// could not keep up or the handler was closed.
func (h *Handler) Dropped() uint64 {
	return h.dispatch.dropped.Load()
}

// Close stops observation and waits for queued exchanges to be observed, or
// for ctx to end. The proxy keeps forwarding traffic after Close.
func (h *Handler) Close(ctx context.Context) error {
	return h.dispatch.close(ctx)
}

func (h *Handler) modifyResponse(resp *http.Response) (err error) {
	// Fail-open: a bug in our bookkeeping must never fail the request.
	defer func() {
		if rec := recover(); rec != nil {
			h.logger.Error("proxy: observation setup panicked", slog.Any("panic", rec))
			err = nil
		}
	}()

	st, ok := resp.Request.Context().Value(stateKey{}).(*state)
	if !ok {
		return nil
	}
	st.status = resp.StatusCode
	st.respHdr = exchange.RedactHeader(resp.Header)
	st.headers = time.Now()
	resp.Body = &responseTee{
		body:      resp.Body,
		capture:   newCapture(h.maxCapture),
		maxChunks: h.maxChunks,
		ctx:       resp.Request.Context(),
		done:      func(t *responseTee, err error) { h.finish(st, t, err) },
	}
	return nil
}

func (h *Handler) errorHandler(w http.ResponseWriter, r *http.Request, err error) {
	h.logger.Warn("proxy: upstream request failed",
		slog.String("method", r.Method),
		slog.String("path", r.URL.Path),
		slog.String("error", err.Error()),
	)
	if st, ok := r.Context().Value(stateKey{}).(*state); ok {
		st.status = 0
		h.finish(st, nil, err)
	}
	if !errors.Is(err, context.Canceled) {
		w.WriteHeader(http.StatusBadGateway)
	}
}

func (h *Handler) finish(st *state, resp *responseTee, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			h.logger.Error("proxy: building exchange panicked", slog.Any("panic", rec))
		}
	}()
	h.dispatch.enqueue(st.exchange(resp, err))
}

type stateKey struct{}

// state accumulates one exchange across the proxy callbacks.
type state struct {
	start   time.Time
	headers time.Time
	method  string
	path    string
	reqHdr  http.Header
	respHdr http.Header
	status  int
	req     *requestTee
}

func (s *state) exchange(resp *responseTee, err error) exchange.Exchange {
	ex := exchange.Exchange{
		Method:         s.method,
		Path:           s.path,
		RequestHeader:  s.reqHdr,
		Status:         s.status,
		ResponseHeader: s.respHdr,
		Start:          s.start,
		Headers:        s.headers,
		End:            time.Now(),
		Err:            err,
	}
	if s.req != nil {
		ex.RequestBody, ex.RequestTruncated = s.req.snapshot()
	}
	if resp != nil {
		ex.ResponseBody, ex.ResponseTruncated = resp.capture.snapshot()
		ex.Chunks = resp.chunks
	}
	return ex
}
