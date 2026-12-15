package tool

import (
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

type Outcome string

const (
	OutcomeOK      Outcome = "ok"
	OutcomeError   Outcome = "error"
	OutcomeDenied  Outcome = "denied"
	OutcomeUnknown Outcome = "unknown"
)

type Call struct {
	Ref       span.Ref
	Harness   string
	SessionID string
	TurnID    string
	AgentID   string
	AgentType string
	ID        string
	Name      string
	Start     time.Time
	End       time.Time
	Outcome   Outcome
}
