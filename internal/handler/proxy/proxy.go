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
	_defaultQueueBytes = 256 << 20
)

type Option func(*options)

type options struct {
	logger     *slog.Logger
	transport  http.RoundTripper
	maxCapture int
	maxChunks  int
	queueSize  int
	queueBytes int64
}

func WithLogger(l *slog.Logger) Option { return func(o *options) { o.logger = l } }

func WithTransport(rt http.RoundTripper) Option { return func(o *options) { o.transport = rt } }

func WithMaxCapture(n int) Option { return func(o *options) { o.maxCapture = n } }

func WithMaxChunks(n int) Option { return func(o *options) { o.maxChunks = n } }

func WithQueueSize(n int) Option { return func(o *options) { o.queueSize = n } }

func WithQueueBytes(n int64) Option { return func(o *options) { o.queueBytes = n } }

type Handler struct {
	rp         *httputil.ReverseProxy
	dispatch   *dispatcher
	logger     *slog.Logger
	maxCapture int
	maxChunks  int
}

func New(ctx context.Context, upstream *url.URL, obs exchange.Observer, opts ...Option) *Handler {
	o := options{
		logger:     slog.New(slog.DiscardHandler),
		transport:  defaultTransport(),
		maxCapture: _defaultMaxCapture,
		maxChunks:  _defaultMaxChunks,
		queueSize:  _defaultQueueSize,
		queueBytes: _defaultQueueBytes,
	}
	for _, opt := range opts {
		opt(&o)
	}

	h := &Handler{
		dispatch:   newDispatcher(ctx, obs, o.queueSize, o.queueBytes, o.logger),
		logger:     o.logger,
		maxCapture: o.maxCapture,
		maxChunks:  o.maxChunks,
	}
	h.rp = &httputil.ReverseProxy{
		Rewrite:        func(r *httputil.ProxyRequest) { rewrite(r, upstream) },
		Transport:      o.transport,
		FlushInterval:  -1,
		ModifyResponse: h.modifyResponse,
		ErrorHandler:   h.errorHandler,
		ErrorLog:       slog.NewLogLogger(o.logger.Handler(), slog.LevelWarn),
	}
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	st := &state{
		start:  time.Now(),
		method: r.Method,
		path:   r.URL.Path,
		reqHdr: exchange.RedactHeader(r.Header),
	}
	if r.Body != nil && r.Body != http.NoBody {
		st.req = &requestTee{
			body:    r.Body,
			capture: newCapture(h.maxCapture),
			length:  r.ContentLength,
		}
		r.Body = st.req
	}
	h.rp.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), stateKey{}, st)))
}

func (h *Handler) Dropped() uint64 {
	return h.dispatch.dropped.Load()
}

func (h *Handler) Close(ctx context.Context) error {
	return h.dispatch.close(ctx)
}

func (h *Handler) modifyResponse(resp *http.Response) (err error) {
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
	if resp.StatusCode == http.StatusSwitchingProtocols {
		h.finish(st, nil, nil)
		return nil
	}
	resp.Body = &responseTee{
		body:      resp.Body,
		capture:   newCapture(h.maxCapture),
		maxChunks: h.maxChunks,
		ctx:       resp.Request.Context(),
		done:      func(t *responseTee, err error) { h.finish(st, t, err) },
	}
	return nil
}

func rewrite(r *httputil.ProxyRequest, upstream *url.URL) {
	r.SetURL(upstream)
	r.Out.URL.RawQuery = r.In.URL.RawQuery
}

func defaultTransport() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}
	t := base.Clone()
	t.DisableCompression = true
	return t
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
