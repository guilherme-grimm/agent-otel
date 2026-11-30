package tool

import "context"

// Recorder consumes completed tool calls. Safe for concurrent use.
type Recorder interface {
	RecordTool(ctx context.Context, c Call)
}
