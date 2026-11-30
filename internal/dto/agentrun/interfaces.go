package agentrun

import "context"

// Recorder consumes agent runs. Safe for concurrent use.
type Recorder interface {
	RecordRun(ctx context.Context, r Run)
}
