package claudehooks_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/domain/claudehooks"
	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
)

var _now = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// Payload shapes as observed from Claude Code 2.1.332 (spike 0001), with
// identifiers and paths replaced.
const (
	_preRoot = `{"session_id":"s1","transcript_path":"/home/u/.claude/x.jsonl","cwd":"/w",
		"prompt_id":"p1","permission_mode":"default","effort":{"level":"medium"},
		"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"rm -rf secret"},
		"tool_use_id":"toolu_1"}`
	_postSub = `{"session_id":"s1","prompt_id":"p1","agent_id":"a1","agent_type":"general-purpose",
		"hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"/w/README.txt"},
		"tool_response":{"file":{"content":"top secret"}},"tool_use_id":"toolu_2","duration_ms":4.5}`
)

func TestNormalize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		payload string
		want    event.Event
		wantErr error
	}{
		{
			name:    "pre tool use by root agent",
			payload: _preRoot,
			want: event.Event{
				Kind: event.KindToolStart, Harness: "claude-code", SessionID: "s1", TurnID: "p1",
				ToolUseID: "toolu_1", ToolName: "Bash", Time: _now,
			},
		},
		{
			name:    "post tool use by subagent with duration",
			payload: _postSub,
			want: event.Event{
				Kind: event.KindToolEnd, Harness: "claude-code", SessionID: "s1", TurnID: "p1",
				AgentID: "a1", AgentType: "general-purpose", ToolUseID: "toolu_2", ToolName: "Read",
				Duration: 4500 * time.Microsecond, Measured: true, Time: _now,
			},
		},
		{
			name:    "post tool use failure",
			payload: `{"session_id":"s1","hook_event_name":"PostToolUseFailure","tool_name":"Bash","tool_use_id":"t9"}`,
			want: event.Event{
				Kind: event.KindToolEnd, Harness: "claude-code", SessionID: "s1",
				ToolUseID: "t9", ToolName: "Bash", Failed: true, Time: _now,
			},
		},
		{
			name:    "user prompt submit opens a turn",
			payload: `{"session_id":"s1","prompt_id":"p1","hook_event_name":"UserPromptSubmit","prompt":"secret plans"}`,
			want:    event.Event{Kind: event.KindTurnStart, Harness: "claude-code", SessionID: "s1", TurnID: "p1", Time: _now},
		},
		{
			name:    "stop closes a turn",
			payload: `{"session_id":"s1","prompt_id":"p1","hook_event_name":"Stop","last_assistant_message":"x"}`,
			want:    event.Event{Kind: event.KindTurnEnd, Harness: "claude-code", SessionID: "s1", TurnID: "p1", Time: _now},
		},
		{
			name:    "subagent start",
			payload: `{"session_id":"s1","prompt_id":"p1","agent_id":"a1","agent_type":"Explore","hook_event_name":"SubagentStart"}`,
			want: event.Event{
				Kind: event.KindSubagentStart, Harness: "claude-code", SessionID: "s1", TurnID: "p1",
				AgentID: "a1", AgentType: "Explore", Time: _now,
			},
		},
		{
			name:    "subagent stop",
			payload: `{"session_id":"s1","agent_id":"a1","hook_event_name":"SubagentStop"}`,
			want:    event.Event{Kind: event.KindSubagentEnd, Harness: "claude-code", SessionID: "s1", AgentID: "a1", Time: _now},
		},
		{
			name:    "measured zero duration",
			payload: `{"session_id":"s1","hook_event_name":"PostToolUse","tool_use_id":"t","duration_ms":0}`,
			want:    event.Event{Kind: event.KindToolEnd, Harness: "claude-code", SessionID: "s1", ToolUseID: "t", Measured: true, Time: _now},
		},
		{
			name:    "session start",
			payload: `{"session_id":"s1","hook_event_name":"SessionStart","source":"startup"}`,
			want:    event.Event{Kind: event.KindSessionStart, Harness: "claude-code", SessionID: "s1", Time: _now},
		},
		{
			name:    "session end",
			payload: `{"session_id":"s1","prompt_id":"p1","hook_event_name":"SessionEnd","reason":"other"}`,
			want:    event.Event{Kind: event.KindSessionEnd, Harness: "claude-code", SessionID: "s1", TurnID: "p1", Time: _now},
		},
		{
			name:    "untracked event is ignored",
			payload: `{"session_id":"s1","hook_event_name":"Notification","message":"hi"}`,
			wantErr: event.ErrIgnored,
		},
		{
			name:    "not json",
			payload: `PreToolUse`,
			wantErr: event.ErrMalformed,
		},
		{
			name:    "tool event without tool use id",
			payload: `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"Bash"}`,
			wantErr: event.ErrMalformed,
		},
		{
			name:    "missing session",
			payload: `{"hook_event_name":"Stop"}`,
			wantErr: event.ErrMalformed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := claudehooks.Normalizer{}.Normalize([]byte(tt.payload), _now)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
