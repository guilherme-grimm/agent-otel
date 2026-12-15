package anthropic

import (
	"context"

	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

type Observer struct {
	rec llm.Recorder
}

var _ exchange.Observer = (*Observer)(nil)

func NewObserver(rec llm.Recorder) *Observer {
	return &Observer{rec: rec}
}

func (o *Observer) Observe(ctx context.Context, ex exchange.Exchange) {
	c, err := Parse(ex)
	if err != nil {
		return
	}
	o.rec.RecordCall(ctx, c)
}
