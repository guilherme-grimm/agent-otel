package exchange

import "context"

// Observer receives completed exchanges.
//
// It is called from a background worker, never on the request path, one
// exchange at a time. A slow Observer causes exchanges to be dropped, never
// the agent to slow down. Panics are recovered by the caller.
type Observer interface {
	Observe(ctx context.Context, ex Exchange)
}

// ObserverFunc adapts a function to the Observer interface.
type ObserverFunc func(ctx context.Context, ex Exchange)

// Observe calls f.
func (f ObserverFunc) Observe(ctx context.Context, ex Exchange) {
	f(ctx, ex)
}
