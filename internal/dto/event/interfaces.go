package event

import "context"

// Sink consumes normalized events.
//
// Implementations must be safe for concurrent use and must never block the
// caller on a slow downstream: the agent's hot path depends on it.
type Sink interface {
	Emit(ctx context.Context, e Event) error
}
