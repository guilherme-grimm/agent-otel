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
	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

var (
	_trace  = span.TraceID{0xaa, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	_root   = span.ID{0xbb, 1, 2, 3, 4, 5, 6, 7}
	_child  = span.ID{0xcc, 1, 2, 3, 4, 5, 6, 7}
	_prevTr = span.TraceID{0xdd, 1}
	_prevSp = span.ID{0xee, 1}
)

func TestRefsBecomeExportedIDs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		record     func(*otelexport.Tracing)
		wantTrace  trace.TraceID
		wantSpan   trace.SpanID
		wantParent trace.SpanID
	}{
		{
			name: "turn root",
			record: func(tr *otelexport.Tracing) {
				otelexport.NewRunRecorder(tr, nil).RecordRun(t.Context(), agentrun.Run{
					Kind: agentrun.KindTurn, Ref: span.Ref{TraceID: _trace, SpanID: _root},
					Harness: "claude-code", Start: _start, End: _start.Add(time.Second),
				})
			},
			wantTrace: trace.TraceID(_trace), wantSpan: trace.SpanID(_root),
		},
		{
			name: "model call under the turn",
			record: func(tr *otelexport.Tracing) {
				otelexport.NewCallRecorder(tr, nil).RecordCall(t.Context(), llm.Call{
					Ref:     span.Ref{TraceID: _trace, SpanID: _child, ParentID: _root},
					Harness: "claude-code", Start: _start, End: _start,
				})
			},
			wantTrace: trace.TraceID(_trace), wantSpan: trace.SpanID(_child), wantParent: trace.SpanID(_root),
		},
		{
			name: "tool call under the turn",
			record: func(tr *otelexport.Tracing) {
				otelexport.NewToolRecorder(tr, nil).RecordTool(t.Context(), tool.Call{
					Ref:     span.Ref{TraceID: _trace, SpanID: _child, ParentID: _root},
					Harness: "claude-code", ID: "t", Start: _start, End: _start, Outcome: tool.OutcomeOK,
				})
			},
			wantTrace: trace.TraceID(_trace), wantSpan: trace.SpanID(_child), wantParent: trace.SpanID(_root),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			exp := &recordingExporter{}
			tt.record(otelexport.NewTracing(exp, otelexport.WithSyncExport()))

			spans := exp.got()
			require.Len(t, spans, 1)
			s := spans[0]
			assert.Equal(t, tt.wantTrace, s.SpanContext().TraceID())
			assert.Equal(t, tt.wantSpan, s.SpanContext().SpanID())
			assert.Equal(t, tt.wantParent, s.Parent().SpanID())
			assert.True(t, s.SpanContext().IsSampled())
		})
	}
}

func TestUncorrelatedSpansGetFreshRoots(t *testing.T) {
	t.Parallel()

	exp := &recordingExporter{}
	rec := otelexport.NewCallRecorder(otelexport.NewTracing(exp, otelexport.WithSyncExport()), nil)

	rec.RecordCall(t.Context(), llm.Call{Harness: "claude-code", Start: _start, End: _start})
	rec.RecordCall(t.Context(), llm.Call{Harness: "claude-code", Start: _start, End: _start})

	spans := exp.got()
	require.Len(t, spans, 2)
	for _, s := range spans {
		assert.True(t, s.SpanContext().IsValid())
		assert.False(t, s.Parent().IsValid())
	}
	assert.NotEqual(t, spans[0].SpanContext().TraceID(), spans[1].SpanContext().TraceID())
}

func TestRecordRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		run        agentrun.Run
		wantName   string
		wantAttrs  map[attribute.Key]attribute.Value
		wantAbsent []attribute.Key
		wantStatus codes.Code
		wantLinks  int
	}{
		{
			name: "turn linked to the previous one",
			run: agentrun.Run{
				Kind: agentrun.KindTurn, Ref: span.Ref{TraceID: _trace, SpanID: _root},
				Harness: "claude-code", SessionID: "s1", TurnID: "p2", Start: _start, End: _start.Add(time.Minute),
				Links: []span.Ref{{TraceID: _prevTr, SpanID: _prevSp}},
			},
			wantName: "invoke_agent claude-code",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.GenAIOperationNameKey: attribute.StringValue("invoke_agent"),
				semconv.GenAIAgentNameKey:     attribute.StringValue("claude-code"),
				semconv.SessionIDKey:          attribute.StringValue("s1"),
				"agent.turn.id":               attribute.StringValue("p2"),
				"agent.run.kind":              attribute.StringValue("turn"),
			},
			wantAbsent: []attribute.Key{semconv.GenAIAgentIDKey, "agent.run.interrupted"},
			wantStatus: codes.Unset,
			wantLinks:  1,
		},
		{
			name: "progress snapshot",
			run: agentrun.Run{
				Kind: agentrun.KindTurn, Ref: span.Ref{TraceID: _trace, SpanID: _child, ParentID: _root},
				Harness: "claude-code", Start: _start, End: _start.Add(5 * time.Minute), Partial: true, Seq: 1,
			},
			wantName: "progress claude-code",
			wantAttrs: map[attribute.Key]attribute.Value{
				"agent.span.partial":     attribute.BoolValue(true),
				"agent.span.partial.seq": attribute.IntValue(1),
			},
			wantAbsent: []attribute.Key{"agent.run.interrupted"},
			wantStatus: codes.Unset,
		},
		{
			name: "interrupted subagent",
			run: agentrun.Run{
				Kind: agentrun.KindSubagent, Ref: span.Ref{TraceID: _trace, SpanID: _child, ParentID: _root},
				Harness: "claude-code", SessionID: "s1", AgentID: "a1", AgentType: "Explore",
				Start: _start, End: _start.Add(time.Second), Interrupted: true,
			},
			wantName: "invoke_agent Explore",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.GenAIAgentNameKey: attribute.StringValue("Explore"),
				semconv.GenAIAgentIDKey:   attribute.StringValue("a1"),
				semconv.ErrorTypeKey:      attribute.StringValue("interrupted"),
				"agent.run.kind":          attribute.StringValue("subagent"),
				"agent.run.interrupted":   attribute.BoolValue(true),
			},
			wantStatus: codes.Error,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			exp := &recordingExporter{}
			otelexport.NewRunRecorder(otelexport.NewTracing(exp, otelexport.WithSyncExport()), nil).RecordRun(t.Context(), tt.run)

			spans := exp.got()
			require.Len(t, spans, 1)
			s := spans[0]
			assert.Equal(t, tt.wantName, s.Name())
			assert.Equal(t, tt.run.Start, s.StartTime())
			assert.Equal(t, tt.run.End, s.EndTime())
			assert.Equal(t, tt.wantStatus, s.Status().Code)
			require.Len(t, s.Links(), tt.wantLinks)
			if tt.wantLinks > 0 {
				assert.Equal(t, trace.TraceID(_prevTr), s.Links()[0].SpanContext.TraceID())
				assert.Equal(t, trace.SpanID(_prevSp), s.Links()[0].SpanContext.SpanID())
			}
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
