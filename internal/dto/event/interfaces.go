package event

import (
	"context"
	"time"
)

type Sink interface {
	Emit(ctx context.Context, e Event) error
}

type Normalizer interface {
	Normalize(payload []byte, received time.Time) (Event, error)
}
