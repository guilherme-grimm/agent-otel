package otelexport_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/otelexport"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

func TestRecordTool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		call       tool.Call
		wantName   string
		wantAttrs  map[attribute.Key]attribute.Value
		wantAbsent []attribute.Key
		wantStatus codes.Code
	}{
		{
			name: "subagent tool call",
			call: tool.Call{
				Harness: "claude-code", SessionID: "s1", TurnID: "p1", AgentID: "a1", AgentType: "general-purpose",
				ID: "toolu_1", Name: "Read", Start: _start, End: _start.Add(5 * time.Millisecond), Outcome: tool.OutcomeOK,
			},
			wantName: "execute_tool Read",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.GenAIOperationNameKey:  attribute.StringValue("execute_tool"),
				semconv.GenAIToolNameKey:       attribute.StringValue("Read"),
				semconv.GenAIToolCallIDKey:     attribute.StringValue("toolu_1"),
				semconv.SessionIDKey:           attribute.StringValue("s1"),
				semconv.GenAIConversationIDKey: attribute.StringValue("s1"),
				semconv.GenAIAgentIDKey:        attribute.StringValue("a1"),
				semconv.GenAIAgentNameKey:      attribute.StringValue("general-purpose"),
				"agent.turn.id":                attribute.StringValue("p1"),
				"agent.harness.name":           attribute.StringValue("claude-code"),
			},
			wantAbsent: []attribute.Key{semconv.ErrorTypeKey},
			wantStatus: codes.Unset,
		},
		{
			name: "failed root tool call without name",
			call: tool.Call{
				Harness: "claude-code", SessionID: "s1", ID: "toolu_2",
				Start: _start, End: _start.Add(time.Second), Outcome: tool.OutcomeError,
			},
			wantName: "execute_tool",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.ErrorTypeKey: attribute.StringValue("tool_error"),
			},
			wantAbsent: []attribute.Key{semconv.GenAIToolNameKey, semconv.GenAIAgentIDKey, "agent.turn.id"},
			wantStatus: codes.Error,
		},
		{
			name:     "denied tool call",
			call:     tool.Call{Harness: "claude-code", ID: "toolu_3", Name: "Bash", Start: _start, End: _start, Outcome: tool.OutcomeDenied},
			wantName: "execute_tool Bash",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.ErrorTypeKey: attribute.StringValue("tool_denied"),
				"agent.tool.outcome": attribute.StringValue("denied"),
			},
			wantStatus: codes.Error,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			exp := &recordingExporter{}
			tracing := otelexport.NewTracing(exp, otelexport.WithSyncExport())

			otelexport.NewToolRecorder(tracing, nil).RecordTool(t.Context(), tt.call)

			spans := exp.got()
			require.Len(t, spans, 1)
			s := spans[0]
			assert.Equal(t, tt.wantName, s.Name())
			assert.Equal(t, trace.SpanKindInternal, s.SpanKind())
			assert.Equal(t, tt.call.Start, s.StartTime())
			assert.Equal(t, tt.call.End, s.EndTime())
			assert.Equal(t, tt.wantStatus, s.Status().Code)
			got := attrs(s)
			for k, v := range tt.wantAttrs {
				assert.Equal(t, v, got[k], "attribute %s", k)
			}
			for _, k := range tt.wantAbsent {
				assert.NotContains(t, got, k)
			}
		})
	}
}
