package proxy

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
)

// dispatcher delivers exchanges to the Observer on a single background
// worker. Enqueue never blocks: when the queue is full or the dispatcher is
// closed, the exchange is dropped and counted.
type dispatcher struct {
	ctx     context.Context //nolint:containedctx // lifetime of the background worker
	obs     exchange.Observer
	logger  *slog.Logger
	queue   chan exchange.Exchange
	mu      sync.RWMutex
	closed  bool
	wg      sync.WaitGroup
	dropped atomic.Uint64
}

func newDispatcher(
	ctx context.Context, obs exchange.Observer, size int, logger *slog.Logger,
) *dispatcher {
	d := &dispatcher{
		ctx:    ctx,
		obs:    obs,
		logger: logger,
		queue:  make(chan exchange.Exchange, size),
	}
	d.wg.Go(d.run)
	return d
}

func (d *dispatcher) enqueue(ex exchange.Exchange) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		d.dropped.Add(1)
		return
	}
	select {
	case d.queue <- ex:
	default:
		d.dropped.Add(1)
	}
}

func (d *dispatcher) run() {
	for ex := range d.queue {
		d.observe(ex)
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

// close stops accepting exchanges and waits for the queue to drain.
// It is idempotent.
func (d *dispatcher) close(ctx context.Context) error {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.queue)
	}
	d.mu.Unlock()

	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("proxy: drain observer queue: %w", ctx.Err())
	}
}
