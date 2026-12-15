package tool

import "context"

type Recorder interface {
	RecordTool(ctx context.Context, c Call)
}
