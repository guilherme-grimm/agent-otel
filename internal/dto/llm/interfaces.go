package llm

import "context"

// Recorder consumes completed model calls, e.g. to export them as spans.
// Implementations must be safe for concurrent use.
type Recorder interface {
	RecordCall(ctx context.Context, c Call)
}
