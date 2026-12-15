package exchange

import "context"

type Observer interface {
	Observe(ctx context.Context, ex Exchange)
}

type ObserverFunc func(ctx context.Context, ex Exchange)

func (f ObserverFunc) Observe(ctx context.Context, ex Exchange) {
	f(ctx, ex)
}
