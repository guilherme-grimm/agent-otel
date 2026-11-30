package otelexport_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/otelexport"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
)

// recordingExporter keeps exported spans and survives Shutdown, unlike the
// SDK's in-memory exporter, so tests can assert what a flush delivered.
type recordingExporter struct {
	mu       sync.Mutex
	spans    []sdktrace.ReadOnlySpan
	shutdown int
}

func (e *recordingExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spans = append(e.spans, spans...)
	return nil
}

func (e *recordingExporter) Shutdown(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.shutdown++
	return nil
}

func (e *recordingExporter) got() []sdktrace.ReadOnlySpan {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]sdktrace.ReadOnlySpan(nil), e.spans...)
}

func attrs(s sdktrace.ReadOnlySpan) map[attribute.Key]attribute.Value {
	m := make(map[attribute.Key]attribute.Value, len(s.Attributes()))
	for _, kv := range s.Attributes() {
		m[kv.Key] = kv.Value
	}
	return m
}

var _start = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func successCall() llm.Call {
	return llm.Call{
		Provider:       llm.ProviderAnthropic,
		Harness:        "claude-code",
		HarnessVersion: "2.1.332",
		SessionID:      "sess-1",
		AgentID:        "agent-7",
		RequestModel:   "claude-haiku-5-5",
		ResponseModel:  "claude-haiku-5-5",
		ResponseID:     "msg_1",
		Stream:         true,
		Usage: llm.Usage{
			InputTokens: 2, OutputTokens: 356, CacheReadTokens: 10, CacheCreationTokens: 29376, ReasoningTokens: 150,
		},
		FinishReasons: []string{"tool_use"},
		ToolUses:      []llm.ToolUse{{ID: "toolu_1", Name: "Agent"}, {ID: "toolu_2", Name: "Read"}},
		Start:         _start,
		FirstChunk:    _start.Add(1500 * time.Millisecond),
		End:           _start.Add(2 * time.Second),
		HTTPStatus:    200,
	}
}

func TestRecordCall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		call        llm.Call
		wantName    string
		wantAttrs   map[attribute.Key]attribute.Value
		wantAbsent  []attribute.Key
		wantStatus  codes.Code
		wantEvents  int
		wantService string
	}{
		{
			name:     "successful streamed call",
			call:     successCall(),
			wantName: "chat claude-haiku-5-5",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.GenAIOperationNameKey:                 attribute.StringValue("chat"),
				semconv.GenAIProviderNameKey:                  attribute.StringValue("anthropic"),
				semconv.GenAIRequestModelKey:                  attribute.StringValue("claude-haiku-5-5"),
				semconv.GenAIResponseModelKey:                 attribute.StringValue("claude-haiku-5-5"),
				semconv.GenAIResponseIDKey:                    attribute.StringValue("msg_1"),
				semconv.GenAIRequestStreamKey:                 attribute.BoolValue(true),
				semconv.GenAIResponseFinishReasonsKey:         attribute.StringSliceValue([]string{"tool_use"}),
				semconv.GenAIUsageInputTokensKey:              attribute.Int64Value(2),
				semconv.GenAIUsageOutputTokensKey:             attribute.Int64Value(356),
				semconv.GenAIUsageCacheReadInputTokensKey:     attribute.Int64Value(10),
				semconv.GenAIUsageCacheCreationInputTokensKey: attribute.Int64Value(29376),
				semconv.GenAIUsageReasoningOutputTokensKey:    attribute.Int64Value(150),
				semconv.GenAIResponseTimeToFirstChunkKey:      attribute.Float64Value(1.5),
				semconv.GenAIConversationIDKey:                attribute.StringValue("sess-1"),
				semconv.SessionIDKey:                          attribute.StringValue("sess-1"),
				semconv.GenAIAgentIDKey:                       attribute.StringValue("agent-7"),
				semconv.HTTPResponseStatusCodeKey:             attribute.IntValue(200),
				"agent.harness.name":                          attribute.StringValue("claude-code"),
				"agent.harness.version":                       attribute.StringValue("2.1.332"),
				"agent.tool_use.ids":                          attribute.StringSliceValue([]string{"toolu_1", "toolu_2"}),
				"agent.tool_use.names":                        attribute.StringSliceValue([]string{"Agent", "Read"}),
			},
			wantAbsent:  []attribute.Key{semconv.ErrorTypeKey},
			wantStatus:  codes.Unset,
			wantEvents:  1,
			wantService: "claude-code",
		},
		{
			name: "transport failure",
			call: llm.Call{
				Provider: llm.ProviderAnthropic, Harness: "unknown-agent", RequestModel: "m",
				Start: _start, End: _start.Add(time.Second), ErrorType: "transport",
			},
			wantName: "chat m",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.ErrorTypeKey: attribute.StringValue("transport"),
			},
			wantAbsent: []attribute.Key{
				semconv.GenAIUsageInputTokensKey, semconv.HTTPResponseStatusCodeKey, semconv.GenAIRequestStreamKey,
				semconv.GenAIResponseTimeToFirstChunkKey, semconv.GenAIAgentIDKey, semconv.SessionIDKey,
			},
			wantStatus:  codes.Error,
			wantService: "unknown-agent",
		},
		{
			name:     "no model",
			call:     llm.Call{Provider: llm.ProviderAnthropic, Harness: "claude-code", Start: _start, End: _start},
			wantName: "chat",
			wantAttrs: map[attribute.Key]attribute.Value{
				semconv.GenAIOperationNameKey: attribute.StringValue("chat"),
			},
			wantAbsent:  []attribute.Key{semconv.GenAIRequestModelKey, "agent.tool_use.ids"},
			wantStatus:  codes.Unset,
			wantService: "claude-code",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			exp := &recordingExporter{}
			tracing := otelexport.NewTracing(exp, otelexport.WithSyncExport())

			otelexport.NewCallRecorder(tracing).RecordCall(t.Context(), tt.call)

			spans := exp.got()
			require.Len(t, spans, 1)
			s := spans[0]
			assert.Equal(t, tt.wantName, s.Name())
			assert.Equal(t, trace.SpanKindClient, s.SpanKind())
			assert.Equal(t, tt.call.Start, s.StartTime())
			assert.Equal(t, tt.call.End, s.EndTime())
			assert.False(t, s.Parent().IsValid(), "each call is a root span until turn correlation lands")
			assert.Equal(t, tt.wantStatus, s.Status().Code)
			assert.Len(t, s.Events(), tt.wantEvents)

			got := attrs(s)
			for k, v := range tt.wantAttrs {
				assert.Equal(t, v, got[k], "attribute %s", k)
			}
			for _, k := range tt.wantAbsent {
				assert.NotContains(t, got, k)
			}
			svc, ok := s.Resource().Set().Value(semconv.ServiceNameKey)
			require.True(t, ok)
			assert.Equal(t, tt.wantService, svc.AsString())
			assert.Equal(t, semconv.SchemaURL, s.Resource().SchemaURL())
			assert.Equal(t, semconv.SchemaURL, s.InstrumentationScope().SchemaURL,
				"span attributes follow the pinned schema, so the scope must say so")
		})
	}
}

func TestFirstChunkEventTimestamp(t *testing.T) {
	t.Parallel()

	exp := &recordingExporter{}
	tracing := otelexport.NewTracing(exp, otelexport.WithSyncExport())
	c := successCall()

	otelexport.NewCallRecorder(tracing).RecordCall(t.Context(), c)

	spans := exp.got()
	require.Len(t, spans, 1)
	require.Len(t, spans[0].Events(), 1)
	assert.Equal(t, "gen_ai.first_chunk", spans[0].Events()[0].Name)
	assert.Equal(t, c.FirstChunk, spans[0].Events()[0].Time)
}

func TestShutdownFlushesBatchesAndIsIdempotent(t *testing.T) {
	t.Parallel()

	exp := &recordingExporter{}
	// Batching with a timer that cannot fire during the test.
	tracing := otelexport.NewTracing(exp, otelexport.WithBatchOptions(
		sdktrace.WithBatchTimeout(time.Hour), sdktrace.WithMaxExportBatchSize(1000)))
	rec := otelexport.NewCallRecorder(tracing)
	a := successCall()
	b := successCall()
	b.Harness = "codex"

	rec.RecordCall(t.Context(), a)
	rec.RecordCall(t.Context(), b)
	assert.Empty(t, exp.got(), "batched spans are not exported immediately")

	require.NoError(t, tracing.Shutdown(t.Context()))
	require.NoError(t, tracing.Shutdown(t.Context()))

	assert.Len(t, exp.got(), 2)
	assert.Equal(t, 1, exp.shutdown, "the shared exporter is shut down exactly once")
	assert.NotPanics(t, func() { rec.RecordCall(t.Context(), a) }, "recording after shutdown is a no-op")
	assert.Len(t, exp.got(), 2)
}
