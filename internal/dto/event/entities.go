// Package event defines the normalized agent event contract shared by every
// ingestor (proxy, hooks) and the telemetry pipeline.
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
	KindLLMRequest    Kind = "llm_request"
	KindLLMResponse   Kind = "llm_response"
	KindSubagentStart Kind = "subagent_start"
	KindSubagentEnd   Kind = "subagent_end"
)

// Event is a single normalized occurrence from any harness.
type Event struct {
	Kind Kind
	// Harness names the source harness, e.g. "claude-code", "codex", "pi".
	Harness   string
	SessionID string
	// AgentID distinguishes subagents within one session; empty for the root.
	AgentID string
	// ToolUseID is the correlation key between proxy and hook events.
	ToolUseID string
	Time      time.Time
	Attrs     map[string]string
}
