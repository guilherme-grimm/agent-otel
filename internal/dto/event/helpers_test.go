package event_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
)

func TestValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		in      event.Event
		wantErr error
	}{
		{name: "valid turn", in: event.Event{Kind: event.KindTurnStart, SessionID: "s1"}},
		{name: "valid tool", in: event.Event{Kind: event.KindToolStart, SessionID: "s1", ToolUseID: "t1"}},
		{name: "valid subagent", in: event.Event{Kind: event.KindSubagentEnd, SessionID: "s1", AgentID: "a1"}},
		{
			name:    "unknown kind",
			in:      event.Event{Kind: "nope", SessionID: "s1"},
			wantErr: event.ErrUnknownKind,
		},
		{
			name:    "tool without tool use id",
			in:      event.Event{Kind: event.KindToolEnd, SessionID: "s1"},
			wantErr: event.ErrMissingToolUse,
		},
		{
			name:    "subagent without agent id",
			in:      event.Event{Kind: event.KindSubagentStart, SessionID: "s1"},
			wantErr: event.ErrMissingAgent,
		},
		{
			name:    "missing session",
			in:      event.Event{Kind: event.KindTurnEnd},
			wantErr: event.ErrMissingSession,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := event.Validate(tt.in)

			if tt.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
