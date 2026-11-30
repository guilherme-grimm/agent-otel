package agentrun

import "context"

// Recorder consumes agent runs. Safe for concurrent use.
type Recorder interface {
	// RunStarted is called when a run begins; End is zero.
	RunStarted(ctx context.Context, r Run)
	// RecordRun is called once a run has ended (or was abandoned).
	RecordRun(ctx context.Context, r Run)
}
