package proxy

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
)

var errClosedEarly = errors.New("proxy: response body closed before EOF")

// capture is a size-capped, concurrency-safe byte sink. Writes never fail.
type capture struct {
	mu        sync.Mutex
	buf       []byte
	max       int
	truncated bool
}

func newCapture(maxBytes int) *capture {
	return &capture{max: maxBytes}
}

func (c *capture) write(p []byte) {
	if len(p) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.max - len(c.buf)
	if len(p) > room {
		p = p[:max(room, 0)]
		c.truncated = true
	}
	c.buf = append(c.buf, p...)
}

func (c *capture) snapshot() ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf, c.truncated
}

// requestTee copies the request body into a capture as upstream reads it.
// The transport may still be reading when the response completes, so state
// is locked, and a body upstream never finished reading is reported as
// truncated.
type requestTee struct {
	body    io.ReadCloser
	capture *capture
	// length is the declared Content-Length, or -1 if unknown.
	length int64

	mu       sync.Mutex
	read     int64
	complete bool
}

func (t *requestTee) Read(p []byte) (int, error) {
	n, err := t.body.Read(p)
	t.capture.write(p[:n])
	t.mu.Lock()
	t.read += int64(n)
	if errors.Is(err, io.EOF) || (t.length >= 0 && t.read >= t.length) {
		t.complete = true
	}
	t.mu.Unlock()
	return n, err
}

func (t *requestTee) Close() error {
	return t.body.Close()
}

func (t *requestTee) snapshot() ([]byte, bool) {
	b, truncated := t.capture.snapshot()
	t.mu.Lock()
	defer t.mu.Unlock()
	return b, truncated || !t.complete
}

// responseTee copies the response body into a capture as the client reads
// it, recording chunk arrival times, and fires done exactly once when the
// body ends: at EOF, on a read error, or when closed early.
type responseTee struct {
	body      io.ReadCloser
	capture   *capture
	chunks    []exchange.Chunk
	maxChunks int
	offset    int
	ctx       context.Context //nolint:containedctx // request-scoped, used only to explain early termination
	once      sync.Once
	done      func(t *responseTee, err error)
}

func (t *responseTee) Read(p []byte) (int, error) {
	n, err := t.body.Read(p)
	if n > 0 {
		if len(t.chunks) < t.maxChunks {
			t.chunks = append(t.chunks, exchange.Chunk{Offset: t.offset, At: time.Now()})
		}
		t.offset += n
		t.capture.write(p[:n])
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			t.finish(nil)
		} else {
			t.finish(err)
		}
	}
	return n, err
}

func (t *responseTee) Close() error {
	err := t.body.Close()
	if ctxErr := t.ctx.Err(); ctxErr != nil {
		t.finish(ctxErr)
	} else {
		t.finish(errClosedEarly)
	}
	return err
}

func (t *responseTee) finish(err error) {
	t.once.Do(func() { t.done(t, err) })
}
