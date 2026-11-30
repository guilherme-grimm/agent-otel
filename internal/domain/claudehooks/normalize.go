// Package claudehooks normalizes Claude Code hook payloads into events.
// Only identifiers and timings are read; prompts, tool inputs and tool
// responses are never decoded.
package claudehooks

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/domain/harness"
	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
)

var _kinds = map[string]event.Kind{
	"SessionStart":       event.KindSessionStart,
	"SessionEnd":         event.KindSessionEnd,
	"UserPromptSubmit":   event.KindTurnStart,
	"Stop":               event.KindTurnEnd,
	"PreToolUse":         event.KindToolStart,
	"PostToolUse":        event.KindToolEnd,
	"PostToolUseFailure": event.KindToolEnd,
	"SubagentStart":      event.KindSubagentStart,
	"SubagentStop":       event.KindSubagentEnd,
}

// payload lists only the fields we read. Unknown fields are skipped by the
// decoder without being materialized.
type payload struct {
	HookEventName string   `json:"hook_event_name"`
	SessionID     string   `json:"session_id"`
	PromptID      string   `json:"prompt_id"`
	AgentID       string   `json:"agent_id"`
	AgentType     string   `json:"agent_type"`
	ToolName      string   `json:"tool_name"`
	ToolUseID     string   `json:"tool_use_id"`
	DurationMS    *float64 `json:"duration_ms"`
}

// Normalizer implements event.Normalizer for Claude Code.
type Normalizer struct{}

var _ event.Normalizer = Normalizer{}

// Normalize implements event.Normalizer.
func (Normalizer) Normalize(raw []byte, received time.Time) (event.Event, error) {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return event.Event{}, fmt.Errorf("%w: %w", event.ErrMalformed, err)
	}
	kind, ok := _kinds[p.HookEventName]
	if !ok {
		return event.Event{}, fmt.Errorf("%w: %q", event.ErrIgnored, p.HookEventName)
	}

	e := event.Event{
		Kind:      kind,
		Harness:   harness.ClaudeCode,
		SessionID: p.SessionID,
		TurnID:    p.PromptID,
		AgentID:   p.AgentID,
		AgentType: p.AgentType,
		ToolUseID: p.ToolUseID,
		ToolName:  p.ToolName,
		Failed:    p.HookEventName == "PostToolUseFailure",
		Time:      received,
	}
	if p.DurationMS != nil && *p.DurationMS >= 0 {
		e.Duration = time.Duration(*p.DurationMS * float64(time.Millisecond))
		e.Measured = true
	}
	if err := event.Validate(e); err != nil {
		return event.Event{}, fmt.Errorf("%w: %w", event.ErrMalformed, err)
	}
	return e, nil
}
