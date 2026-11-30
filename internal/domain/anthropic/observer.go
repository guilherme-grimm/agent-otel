package anthropic

import (
	"context"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

// Observer parses proxied exchanges and hands model calls to a Recorder.
// Exchanges that are not model calls are ignored.
type Observer struct {
	rec llm.Recorder
}

var _ exchange.Observer = (*Observer)(nil)

// NewObserver returns an Observer recording to rec.
func NewObserver(rec llm.Recorder) *Observer {
	return &Observer{rec: rec}
}

// Observe implements exchange.Observer.
func (o *Observer) Observe(ctx context.Context, ex exchange.Exchange) {
	c, err := Parse(ex)
	if err != nil {
		return
	}
	o.rec.RecordCall(ctx, c)
}
