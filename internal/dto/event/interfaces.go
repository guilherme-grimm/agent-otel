package event

import (
	"context"
	"time"
)

// Sink consumes normalized events.
//
// Implementations must be safe for concurrent use and must never block the
// caller on a slow downstream: the agent's hook path depends on it.
type Sink interface {
	Emit(ctx context.Context, e Event) error
}

// Normalizer turns one harness's raw hook payload into an Event.
type Normalizer interface {
	// Normalize returns ErrIgnored for payloads that are valid but carry
	// nothing we track.
	Normalize(payload []byte, received time.Time) (Event, error)
}
