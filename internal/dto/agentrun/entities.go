// Package agentrun defines the contract for one agent run: a user turn of the
// root agent, or a subagent's lifetime.
package agentrun

import (
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
)

// Kind distinguishes a turn of the root agent from a subagent run.
type Kind string

// Run kinds.
const (
	KindTurn     Kind = "turn"
	KindSubagent Kind = "subagent"
)

// Run is one completed (or abandoned) agent run.
type Run struct {
	Kind      Kind
	Ref       span.Ref
	Harness   string
	SessionID string
	TurnID    string
	// AgentID and AgentType are set for subagent runs.
	AgentID   string
	AgentType string
	Start     time.Time
	End       time.Time
	// Interrupted reports a run closed without its end event (shutdown,
	// eviction, or the session ending first).
	Interrupted bool
	// Links point at related runs, e.g. the session's previous turn.
	Links []span.Ref
}
