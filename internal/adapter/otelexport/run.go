package otelexport

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
)

const _interrupted = "interrupted"

// RunRecorder exports agent runs (turns and subagents) as invoke_agent spans.
type RunRecorder struct {
	tracing *Tracing
	metrics *Metrics
}

var _ agentrun.Recorder = (*RunRecorder)(nil)

// NewRunRecorder returns a recorder exporting spans through tracing and,
// when metrics is non-nil, measurements with the span as exemplar.
func NewRunRecorder(tracing *Tracing, metrics *Metrics) *RunRecorder {
	return &RunRecorder{tracing: tracing, metrics: metrics}
}

// RunStarted implements agentrun.Recorder. The span itself is exported
// when the run ends; starts only feed metrics.
func (r *RunRecorder) RunStarted(ctx context.Context, run agentrun.Run) {
	if r.metrics != nil {
		r.metrics.recordRunStart(ctx, run)
	}
}

// RecordRun implements agentrun.Recorder.
func (r *RunRecorder) RecordRun(ctx context.Context, run agentrun.Run) {
	ctx, opts := startOptions(ctx, run.Ref)
	links := make([]trace.Link, 0, len(run.Links))
	for _, l := range run.Links {
		links = append(links, trace.Link{SpanContext: toSpanContext(l)})
	}
	opts = append(opts,
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithTimestamp(run.Start),
		trace.WithAttributes(runAttributes(run)...),
		trace.WithLinks(links...),
	)
	name := "invoke_agent " + agentName(run)
	if run.Partial {
		name = "progress " + agentName(run)
	}
	ctx, span := r.tracing.Tracer(run.Harness).Start(ctx, name, opts...)
	if r.metrics != nil && !run.Partial {
		r.metrics.recordRun(ctx, run)
	}
	if run.Interrupted {
		span.SetStatus(codes.Error, _interrupted)
	}
	span.End(trace.WithTimestamp(run.End))
}

func agentName(run agentrun.Run) string {
	if run.Kind == agentrun.KindSubagent && run.AgentType != "" {
		return run.AgentType
	}
	return run.Harness
}

func runAttributes(run agentrun.Run) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		semconv.GenAIOperationNameInvokeAgent,
		semconv.GenAIAgentName(agentName(run)),
		attrHarnessName.String(run.Harness),
		attrRunKind.String(string(run.Kind)),
	}
	optional := []struct {
		ok bool
		kv attribute.KeyValue
	}{
		{run.SessionID != "", semconv.SessionID(run.SessionID)},
		{run.SessionID != "", semconv.GenAIConversationID(run.SessionID)},
		{run.TurnID != "", attrTurnID.String(run.TurnID)},
		{run.AgentID != "", semconv.GenAIAgentID(run.AgentID)},
		{run.Interrupted, attrRunInterrupted.Bool(true)},
		{run.Interrupted, semconv.ErrorTypeKey.String(_interrupted)},
		{run.Partial, attrPartial.Bool(true)},
		{run.Partial, attrPartialSeq.Int(run.Seq)},
	}
	for _, o := range optional {
		if o.ok {
			attrs = append(attrs, o.kv)
		}
	}
	return attrs
}
