package proxy

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
)

type dispatcher struct {
	ctx      context.Context //nolint:containedctx // lifetime of the background worker
	obs      exchange.Observer
	logger   *slog.Logger
	queue    chan exchange.Exchange
	maxBytes int64
	mu       sync.RWMutex
	closed   bool
	done     chan struct{}
	bytes    atomic.Int64
	dropped  atomic.Uint64
}

func newDispatcher(
	ctx context.Context, obs exchange.Observer, size int, maxBytes int64, logger *slog.Logger,
) *dispatcher {
	d := &dispatcher{
		ctx:      ctx,
		obs:      obs,
		logger:   logger,
		queue:    make(chan exchange.Exchange, size),
		maxBytes: maxBytes,
		done:     make(chan struct{}),
	}
	go d.run()
	return d
}

func (d *dispatcher) enqueue(ex exchange.Exchange) {
	size := exchangeBytes(ex)
	if d.bytes.Add(size) > d.maxBytes {
		d.bytes.Add(-size)
		d.dropped.Add(1)
		return
	}

	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		d.release(size)
		return
	}
	select {
	case d.queue <- ex:
	default:
		d.release(size)
	}
}

func (d *dispatcher) release(size int64) {
	d.bytes.Add(-size)
	d.dropped.Add(1)
}

func (d *dispatcher) run() {
	defer close(d.done)
	for ex := range d.queue {
		d.observe(ex)
		d.bytes.Add(-exchangeBytes(ex))
	}
}

func (d *dispatcher) observe(ex exchange.Exchange) {
	defer func() {
		if rec := recover(); rec != nil {
			d.logger.Error("proxy: observer panicked",
				slog.String("path", ex.Path),
				slog.Any("panic", rec),
			)
		}
	}()
	d.obs.Observe(d.ctx, ex)
}

func (d *dispatcher) close(ctx context.Context) error {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.queue)
	}
	d.mu.Unlock()

	select {
	case <-d.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("proxy: drain observer queue: %w", ctx.Err())
	}
}

func exchangeBytes(ex exchange.Exchange) int64 {
	return int64(len(ex.RequestBody) + len(ex.ResponseBody))
}
