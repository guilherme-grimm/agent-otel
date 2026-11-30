// Package tool defines the contract for completed tool executions.
package tool

import (
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

// Outcome is how a tool execution ended.
type Outcome string

// Outcomes. Low cardinality on purpose: they become metric labels.
const (
	OutcomeOK    Outcome = "ok"
	OutcomeError Outcome = "error"
	// OutcomeDenied: the tool never ran; the harness reported an error
	// result without any end hook, which is how permission denials look.
	OutcomeDenied Outcome = "denied"
	// OutcomeUnknown: the tool never reported an end, e.g. the turn ended
	// first. Not an error: a denied tool looks the same to hooks.
	OutcomeUnknown Outcome = "unknown"
)

// Call is one completed tool execution, without inputs or outputs.
type Call struct {
	// Ref places the call in a turn trace; zero when uncorrelated.
	Ref       span.Ref
	Harness   string
	SessionID string
	TurnID    string
	// AgentID is set when a subagent ran the tool.
	AgentID   string
	AgentType string
	// ID is the tool_use id, shared with the model call that requested it.
	ID      string
	Name    string
	Start   time.Time
	End     time.Time
	Outcome Outcome
}
