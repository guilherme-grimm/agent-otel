package event

import "time"

type Kind string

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

type Event struct {
	Kind      Kind
	Harness   string
	SessionID string
	TurnID    string
	AgentID   string
	AgentType string
	ToolUseID string
	ToolName  string
	Failed    bool
	Duration  time.Duration
	Measured  bool
	Time      time.Time
}
