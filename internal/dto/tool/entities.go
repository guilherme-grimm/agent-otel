// Package tool defines the contract for completed tool executions.
package tool

import "time"

// Outcome is how a tool execution ended.
type Outcome string

// Outcomes. Low cardinality on purpose: they become metric labels.
const (
	OutcomeOK    Outcome = "ok"
	OutcomeError Outcome = "error"
)

// Call is one completed tool execution, without inputs or outputs.
type Call struct {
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
