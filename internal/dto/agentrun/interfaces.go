package agentrun

import "context"

type Recorder interface {
	RunStarted(ctx context.Context, r Run)
	RecordRun(ctx context.Context, r Run)
}
