// Package event defines the normalized lifecycle events harnesses report
// through hooks (sessions, turns, tools, subagents), independent of any
// harness's wire format.
package event

import "time"

// Kind identifies what happened in the agent lifecycle.
type Kind string

// Known event kinds.
const (
	KindSessionStart  Kind = "session_start"
	KindSessionEnd    Kind = "session_end"
	KindTurnStart     Kind = "turn_start"
	KindTurnEnd       Kind = "turn_end"
	KindToolStart     Kind = "tool_start"
	KindToolEnd       Kind = "tool_end"
	KindSubagentStart Kind = "subagent_start"
	KindSubagentEnd   Kind = "subagent_end"
)

// Event is a single normalized occurrence from any harness. It never carries
// prompt text, tool inputs or tool outputs.
type Event struct {
	Kind Kind
	// Harness names the source harness, e.g. "claude-code".
	Harness   string
	SessionID string
	// TurnID identifies the user turn (Claude Code's prompt_id).
	TurnID string
	// AgentID identifies a subagent; empty for the root agent.
	AgentID string
	// AgentType is the subagent's type, e.g. "general-purpose".
	AgentType string
	// ToolUseID is the correlation key between hook and proxy events.
	ToolUseID string
	ToolName  string
	// Failed reports a tool that ended in error, when the harness says so.
	Failed bool
	// Duration is the harness-measured duration; Measured says whether the
	// harness reported one (zero is a valid measurement).
	Duration time.Duration
	Measured bool
	// Time is when the sidecar received the event.
	Time time.Time
}
