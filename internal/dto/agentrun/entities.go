package agentrun

import (
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

type Kind string

const (
	KindTurn     Kind = "turn"
	KindSubagent Kind = "subagent"
)

type Run struct {
	Kind        Kind
	Ref         span.Ref
	Harness     string
	SessionID   string
	TurnID      string
	AgentID     string
	AgentType   string
	Start       time.Time
	End         time.Time
	Interrupted bool
	Links       []span.Ref
	Partial     bool
	Seq         int
}
