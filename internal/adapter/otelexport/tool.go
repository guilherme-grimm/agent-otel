package otelexport

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

const (
	_toolErrorType  = "tool_error"
	_toolDeniedType = "tool_denied"
)

// ToolRecorder exports each completed tool call as an execute_tool span.
type ToolRecorder struct {
	tracing *Tracing
	metrics *Metrics
}

var _ tool.Recorder = (*ToolRecorder)(nil)

// NewToolRecorder returns a recorder exporting spans through tracing and,
// when metrics is non-nil, measurements with the span as exemplar.
func NewToolRecorder(tracing *Tracing, metrics *Metrics) *ToolRecorder {
	return &ToolRecorder{tracing: tracing, metrics: metrics}
}

// RecordTool implements tool.Recorder.
func (r *ToolRecorder) RecordTool(ctx context.Context, c tool.Call) {
	ctx, opts := startOptions(ctx, c.Ref)
	opts = append(opts,
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithTimestamp(c.Start),
		trace.WithAttributes(toolAttributes(c)...),
	)
	ctx, span := r.tracing.Tracer(c.Harness).Start(ctx, toolSpanName(c), opts...)
	if r.metrics != nil {
		r.metrics.recordTool(ctx, c)
	}
	if et := toolErrorType(c.Outcome); et != "" {
		span.SetStatus(codes.Error, et)
	}
	span.End(trace.WithTimestamp(c.End))
}

func toolErrorType(o tool.Outcome) string {
	switch o {
	case tool.OutcomeError:
		return _toolErrorType
	case tool.OutcomeDenied:
		return _toolDeniedType
	case tool.OutcomeOK, tool.OutcomeUnknown:
	}
	return ""
}

func toolSpanName(c tool.Call) string {
	if c.Name == "" {
		return "execute_tool"
	}
	return "execute_tool " + c.Name
}

func toolAttributes(c tool.Call) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		semconv.GenAIOperationNameExecuteTool,
		semconv.GenAIToolCallID(c.ID),
		attrHarnessName.String(c.Harness),
		attrToolOutcome.String(string(c.Outcome)),
	}
	optional := []struct {
		ok bool
		kv attribute.KeyValue
	}{
		{c.Name != "", semconv.GenAIToolName(c.Name)},
		{c.SessionID != "", semconv.SessionID(c.SessionID)},
		{c.SessionID != "", semconv.GenAIConversationID(c.SessionID)},
		{c.TurnID != "", attrTurnID.String(c.TurnID)},
		{c.AgentID != "", semconv.GenAIAgentID(c.AgentID)},
		{c.AgentType != "", semconv.GenAIAgentName(c.AgentType)},
		{toolErrorType(c.Outcome) != "", semconv.ErrorTypeKey.String(toolErrorType(c.Outcome))},
	}
	for _, o := range optional {
		if o.ok {
			attrs = append(attrs, o.kv)
		}
	}
	return attrs
}
