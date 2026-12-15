package llm

import "context"

type Recorder interface {
	RecordCall(ctx context.Context, c Call)
}
