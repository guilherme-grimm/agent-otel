package otelexport

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

// _firstChunkEvent marks when the first content chunk arrived.
const _firstChunkEvent = "gen_ai.first_chunk"

// CallRecorder exports each model call as a GenAI client span.
type CallRecorder struct {
	tracing *Tracing
	metrics *Metrics
}

var _ llm.Recorder = (*CallRecorder)(nil)

// NewCallRecorder returns a recorder exporting spans through tracing and,
// when metrics is non-nil, measurements with the span as exemplar.
func NewCallRecorder(tracing *Tracing, metrics *Metrics) *CallRecorder {
	return &CallRecorder{tracing: tracing, metrics: metrics}
}

// RecordCall implements llm.Recorder.
func (r *CallRecorder) RecordCall(ctx context.Context, c llm.Call) {
	ctx, opts := startOptions(ctx, c.Ref)
	opts = append(opts,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithTimestamp(c.Start),
		trace.WithAttributes(callAttributes(c)...),
	)
	ctx, span := r.tracing.Tracer(c.Harness).Start(ctx, spanName(c), opts...)
	if r.metrics != nil {
		r.metrics.recordCall(ctx, c)
	}
	if !c.FirstChunk.IsZero() {
		span.AddEvent(_firstChunkEvent, trace.WithTimestamp(c.FirstChunk))
	}
	if c.ErrorType != "" {
		span.SetStatus(codes.Error, c.ErrorType)
	}
	span.End(trace.WithTimestamp(c.End))
}

func spanName(c llm.Call) string {
	if c.RequestModel == "" {
		return "chat"
	}
	return "chat " + c.RequestModel
}

func callAttributes(c llm.Call) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		semconv.GenAIOperationNameChat,
		semconv.GenAIProviderNameKey.String(c.Provider),
		attrHarnessName.String(c.Harness),
	}
	optional := []struct {
		ok bool
		kv attribute.KeyValue
	}{
		// Semconv: set if and only if the request streams.
		{c.Stream, semconv.GenAIRequestStream(true)},
		{c.HarnessVersion != "", attrHarnessVersion.String(c.HarnessVersion)},
		{c.RequestModel != "", semconv.GenAIRequestModel(c.RequestModel)},
		{c.ResponseModel != "", semconv.GenAIResponseModel(c.ResponseModel)},
		{c.ResponseID != "", semconv.GenAIResponseID(c.ResponseID)},
		{len(c.FinishReasons) > 0, semconv.GenAIResponseFinishReasons(c.FinishReasons...)},
		{c.SessionID != "", semconv.SessionID(c.SessionID)},
		{c.SessionID != "", semconv.GenAIConversationID(c.SessionID)},
		{c.AgentID != "", semconv.GenAIAgentID(c.AgentID)},
		{c.HTTPStatus != 0, semconv.HTTPResponseStatusCode(c.HTTPStatus)},
		{c.ErrorType != "", semconv.ErrorTypeKey.String(c.ErrorType)},
		{!c.FirstChunk.IsZero(), semconv.GenAIResponseTimeToFirstChunk(c.FirstChunk.Sub(c.Start).Seconds())},
		{c.Usage.ReasoningTokens > 0, semconv.GenAIUsageReasoningOutputTokensKey.Int64(c.Usage.ReasoningTokens)},
	}
	for _, o := range optional {
		if o.ok {
			attrs = append(attrs, o.kv)
		}
	}
	if c.ResponseID != "" {
		attrs = append(attrs,
			semconv.GenAIUsageInputTokensKey.Int64(c.Usage.InputTokens),
			semconv.GenAIUsageOutputTokensKey.Int64(c.Usage.OutputTokens),
			semconv.GenAIUsageCacheReadInputTokensKey.Int64(c.Usage.CacheReadTokens),
			semconv.GenAIUsageCacheCreationInputTokensKey.Int64(c.Usage.CacheCreationTokens),
		)
	}
	if len(c.ToolUses) > 0 {
		ids := make([]string, 0, len(c.ToolUses))
		names := make([]string, 0, len(c.ToolUses))
		for _, u := range c.ToolUses {
			ids = append(ids, u.ID)
			names = append(names, u.Name)
		}
		attrs = append(attrs, attrToolUseIDs.StringSlice(ids), attrToolUseNames.StringSlice(names))
	}
	return attrs
}
