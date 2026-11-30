package otelexport_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/otelexport"
	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
	"github.com/guilherme-grimm/agent-otel/internal/dto/span"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

// readers hands each service its own ManualReader.
type readers struct {
	mu sync.Mutex
	m  map[string]*sdkmetric.ManualReader
}

func (r *readers) get(service string) sdkmetric.Reader {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = map[string]*sdkmetric.ManualReader{}
	}
	rd := sdkmetric.NewManualReader()
	r.m[service] = rd
	return rd
}

func (r *readers) collect(t *testing.T, service string) map[string]metricdata.Metrics {
	t.Helper()
	r.mu.Lock()
	rd := r.m[service]
	r.mu.Unlock()
	require.NotNil(t, rd, "no meter provider for %s", service)
	var rm metricdata.ResourceMetrics
	require.NoError(t, rd.Collect(t.Context(), &rm))
	svc, ok := rm.Resource.Set().Value(semconv.ServiceNameKey)
	require.True(t, ok)
	assert.Equal(t, service, svc.AsString())
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

type fixture struct {
	readers *readers
	spans   *recordingExporter
	calls   *otelexport.CallRecorder
	tools   *otelexport.ToolRecorder
	runs    *otelexport.RunRecorder
}

func newFixture() *fixture {
	r := &readers{}
	exp := &recordingExporter{}
	tracing := otelexport.NewTracing(exp, otelexport.WithSyncExport())
	m := otelexport.NewMetrics(nil, otelexport.WithMetricReader(r.get))
	return &fixture{
		readers: r, spans: exp,
		calls: otelexport.NewCallRecorder(tracing, m),
		tools: otelexport.NewToolRecorder(tracing, m),
		runs:  otelexport.NewRunRecorder(tracing, m),
	}
}

var _turnRef = span.Ref{TraceID: span.TraceID{0xab, 1}, SpanID: span.ID{0xcd, 1}}

func child(id byte) span.Ref {
	return span.Ref{TraceID: _turnRef.TraceID, SpanID: span.ID{id, 2}, ParentID: _turnRef.SpanID}
}

func TestMetrics(t *testing.T) {
	t.Parallel()

	f := newFixture()
	ctx := t.Context()

	f.calls.RecordCall(ctx, llm.Call{
		Ref: child(1), Provider: llm.ProviderAnthropic, Harness: "claude-code", SessionID: "s1",
		RequestModel: "claude-haiku-5-5", ResponseModel: "claude-haiku-5-5", ResponseID: "msg_1",
		Usage: llm.Usage{InputTokens: 30261, OutputTokens: 184, CacheReadTokens: 30159, CacheCreationTokens: 100, ReasoningTokens: 122},
		Start: _start, FirstChunk: _start.Add(500 * time.Millisecond), End: _start.Add(2 * time.Second), HTTPStatus: 200,
	})
	f.calls.RecordCall(ctx, llm.Call{
		Provider: llm.ProviderAnthropic, Harness: "claude-code", RequestModel: "claude-haiku-5-5",
		Start: _start, End: _start.Add(time.Second), ErrorType: "overloaded_error", HTTPStatus: 529,
	})
	f.tools.RecordTool(ctx, tool.Call{Ref: child(2), Harness: "claude-code", ID: "t1", Name: "Read", Start: _start, End: _start.Add(4 * time.Millisecond), Outcome: tool.OutcomeOK})
	f.tools.RecordTool(ctx, tool.Call{Harness: "claude-code", ID: "t2", Name: "Bash", Start: _start, End: _start.Add(time.Second), Outcome: tool.OutcomeError})
	f.tools.RecordTool(ctx, tool.Call{Harness: "claude-code", ID: "t3", Name: "Bash", Start: _start, End: _start.Add(50 * time.Millisecond), Outcome: tool.OutcomeDenied})
	f.runs.RunStarted(ctx, agentrun.Run{Kind: agentrun.KindSubagent, Ref: child(3), Harness: "claude-code", AgentType: "Explore", Start: _start})
	f.runs.RecordRun(ctx, agentrun.Run{Kind: agentrun.KindTurn, Ref: _turnRef, Harness: "claude-code", Start: _start, End: _start.Add(8 * time.Second)})
	f.runs.RecordRun(ctx, agentrun.Run{Kind: agentrun.KindSubagent, Ref: child(3), Harness: "claude-code", AgentType: "Explore", Start: _start, End: _start.Add(3 * time.Second), Interrupted: true})

	got := f.readers.collect(t, "claude-code")

	tests := []struct {
		name      string
		metric    string
		match     attribute.KeyValue
		wantSum   float64
		wantCount uint64 // histograms only; 0 skips the check
	}{
		{name: "input tokens", metric: "gen_ai.client.token.usage", match: semconv.GenAITokenTypeInput, wantSum: 30261, wantCount: 1},
		{name: "output tokens", metric: "gen_ai.client.token.usage", match: semconv.GenAITokenTypeOutput, wantSum: 184, wantCount: 1},
		{name: "cache reads", metric: "agent.llm.cache.tokens", match: attribute.String("agent.cache.op", "read"), wantSum: 30159},
		{name: "cache writes", metric: "agent.llm.cache.tokens", match: attribute.String("agent.cache.op", "creation"), wantSum: 100},
		{name: "reasoning tokens", metric: "agent.llm.reasoning.tokens", match: semconv.GenAIOperationNameChat, wantSum: 122},
		{name: "model call duration", metric: "gen_ai.client.operation.duration", match: semconv.GenAIOperationNameChat, wantSum: 3, wantCount: 2},
		{name: "failed model calls carry error type", metric: "gen_ai.client.operation.duration", match: semconv.ErrorTypeKey.String("overloaded_error"), wantSum: 1, wantCount: 1},
		{name: "time to first chunk", metric: "gen_ai.client.operation.time_to_first_chunk", match: semconv.GenAIOperationNameChat, wantSum: 0.5, wantCount: 1},
		{name: "ok tool calls", metric: "agent.tool.calls", match: attribute.String("agent.outcome", "ok"), wantSum: 1},
		{name: "failed tool calls", metric: "agent.tool.calls", match: attribute.String("agent.outcome", "error"), wantSum: 1},
		{name: "tool duration", metric: "agent.tool.duration", match: semconv.GenAIToolName("Read"), wantSum: 0.004, wantCount: 1},
		{name: "completed turns", metric: "agent.turns", match: attribute.String("agent.outcome", "completed"), wantSum: 1},
		{name: "turn duration", metric: "agent.turn.duration", match: semconv.GenAIOperationNameInvokeAgent, wantSum: 8, wantCount: 1},
		{name: "subagent runs by type", metric: "agent.subagent.runs", match: semconv.GenAIAgentName("Explore"), wantSum: 1},
		{name: "interrupted subagents", metric: "agent.subagent.runs", match: attribute.String("agent.outcome", "interrupted"), wantSum: 1},
		{name: "subagent duration", metric: "agent.subagent.duration", match: semconv.GenAIAgentName("Explore"), wantSum: 3, wantCount: 1},
		{name: "subagent spawns counted at start", metric: "agent.subagent.spawns", match: semconv.GenAIAgentName("Explore"), wantSum: 1},
		{name: "model call errors by type", metric: "agent.llm.errors", match: semconv.ErrorTypeKey.String("overloaded_error"), wantSum: 1},
		{name: "denied tool calls", metric: "agent.tool.denials", match: semconv.GenAIToolName("Bash"), wantSum: 1},
		{name: "denied is its own tool outcome", metric: "agent.tool.calls", match: attribute.String("agent.outcome", "denied"), wantSum: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m, ok := got[tt.metric]
			require.True(t, ok, "metric %s not exported", tt.metric)
			sum, count := points(t, m, tt.match)
			assert.InDelta(t, tt.wantSum, sum, 1e-9)
			if tt.wantCount > 0 {
				assert.Equal(t, tt.wantCount, count)
			}
		})
	}
	units := map[string]string{
		"gen_ai.client.token.usage":                   "{token}",
		"gen_ai.client.operation.duration":            "s",
		"gen_ai.client.operation.time_to_first_chunk": "s",
		"agent.llm.cache.tokens":                      "{token}",
		"agent.llm.reasoning.tokens":                  "{token}",
		"agent.llm.errors":                            "{call}",
		"agent.turns":                                 "{turn}",
		"agent.turn.duration":                         "s",
		"agent.subagent.spawns":                       "{run}",
		"agent.subagent.runs":                         "{run}",
		"agent.subagent.duration":                     "s",
		"agent.tool.calls":                            "{call}",
		"agent.tool.duration":                         "s",
		"agent.tool.denials":                          "{call}",
	}
	for name, unit := range units {
		assert.Equal(t, unit, got[name].Unit, "unit of %s", name)
	}
	assert.Len(t, got, len(units), "every exported metric has its unit asserted")
}

// points sums the data points whose attributes include match: histogram
// sums and counts, or counter values (count is then zero).
func points(t *testing.T, m metricdata.Metrics, match attribute.KeyValue) (sum float64, count uint64) {
	t.Helper()
	has := func(set attribute.Set) bool {
		v, ok := set.Value(match.Key)
		return ok && v == match.Value
	}
	switch d := m.Data.(type) {
	case metricdata.Histogram[int64]:
		for _, dp := range d.DataPoints {
			if has(dp.Attributes) {
				sum, count = sum+float64(dp.Sum), count+dp.Count
			}
		}
	case metricdata.Histogram[float64]:
		for _, dp := range d.DataPoints {
			if has(dp.Attributes) {
				sum, count = sum+dp.Sum, count+dp.Count
			}
		}
	case metricdata.Sum[int64]:
		for _, dp := range d.DataPoints {
			if has(dp.Attributes) {
				sum += float64(dp.Value)
			}
		}
	default:
		t.Fatalf("unexpected metric type %T for %s", d, m.Name)
	}
	return sum, count
}

func TestMetricLabelsStayInTheAllowList(t *testing.T) {
	t.Parallel()

	f := newFixture()
	f.calls.RecordCall(t.Context(), llm.Call{
		Ref: child(1), Provider: llm.ProviderAnthropic, Harness: "claude-code", SessionID: "session-should-not-leak",
		AgentID: "agent-should-not-leak", RequestModel: "m", ResponseModel: "m", ResponseID: "msg_leak",
		Usage: llm.Usage{InputTokens: 1, OutputTokens: 1, CacheReadTokens: 1, CacheCreationTokens: 1, ReasoningTokens: 1},
		Start: _start, FirstChunk: _start, End: _start, ErrorType: "x",
		ToolUses: []llm.ToolUse{{ID: "toolu_leak", Name: "Read"}},
	})
	f.tools.RecordTool(t.Context(), tool.Call{Harness: "claude-code", SessionID: "session-should-not-leak", TurnID: "turn-leak", AgentID: "a", ID: "toolu_leak", Name: "Read", Start: _start, End: _start, Outcome: tool.OutcomeOK})
	f.runs.RecordRun(t.Context(), agentrun.Run{Kind: agentrun.KindTurn, Harness: "claude-code", SessionID: "session-should-not-leak", TurnID: "turn-leak", Start: _start, End: _start})

	for name, m := range f.readers.collect(t, "claude-code") {
		for _, set := range attributeSets(t, m) {
			for _, kv := range set.ToSlice() {
				assert.True(t, otelexport.AllowedMetricKeys[kv.Key], "%s carries label %s outside the allow-list", name, kv.Key)
			}
		}
	}
}

func attributeSets(t *testing.T, m metricdata.Metrics) []attribute.Set {
	t.Helper()
	var out []attribute.Set
	switch d := m.Data.(type) {
	case metricdata.Histogram[int64]:
		for _, dp := range d.DataPoints {
			out = append(out, dp.Attributes)
		}
	case metricdata.Histogram[float64]:
		for _, dp := range d.DataPoints {
			out = append(out, dp.Attributes)
		}
	case metricdata.Sum[int64]:
		for _, dp := range d.DataPoints {
			out = append(out, dp.Attributes)
		}
	default:
		t.Fatalf("unexpected metric type %T for %s", d, m.Name)
	}
	return out
}

func TestDurationHistogramsCarryExemplarsOfTheirSpans(t *testing.T) {
	t.Parallel()

	f := newFixture()
	ctx := t.Context()
	f.calls.RecordCall(ctx, llm.Call{
		Ref: child(1), Provider: llm.ProviderAnthropic, Harness: "claude-code", ResponseID: "msg_1",
		Start: _start, FirstChunk: _start.Add(time.Millisecond), End: _start.Add(time.Second),
	})
	f.tools.RecordTool(ctx, tool.Call{Ref: child(2), Harness: "claude-code", ID: "t1", Name: "Read", Start: _start, End: _start.Add(time.Millisecond), Outcome: tool.OutcomeOK})
	f.runs.RecordRun(ctx, agentrun.Run{Kind: agentrun.KindSubagent, Ref: child(3), Harness: "claude-code", Start: _start, End: _start.Add(time.Second)})
	f.runs.RecordRun(ctx, agentrun.Run{Kind: agentrun.KindTurn, Ref: _turnRef, Harness: "claude-code", Start: _start, End: _start.Add(time.Second)})
	got := f.readers.collect(t, "claude-code")

	tests := []struct {
		metric string
		ref    span.Ref
	}{
		{metric: "gen_ai.client.operation.duration", ref: child(1)},
		{metric: "gen_ai.client.operation.time_to_first_chunk", ref: child(1)},
		{metric: "agent.tool.duration", ref: child(2)},
		{metric: "agent.subagent.duration", ref: child(3)},
		{metric: "agent.turn.duration", ref: _turnRef},
	}

	for _, tt := range tests {
		t.Run(tt.metric, func(t *testing.T) {
			t.Parallel()

			h, ok := got[tt.metric].Data.(metricdata.Histogram[float64])
			require.True(t, ok)
			require.Len(t, h.DataPoints, 1)
			require.NotEmpty(t, h.DataPoints[0].Exemplars, "exemplars link a measurement to its trace")
			ex := h.DataPoints[0].Exemplars[0]
			assert.Equal(t, tt.ref.TraceID[:], ex.TraceID)
			assert.Equal(t, tt.ref.SpanID[:], ex.SpanID)
		})
	}
}

func TestEachHarnessIsItsOwnService(t *testing.T) {
	t.Parallel()

	f := newFixture()
	f.tools.RecordTool(t.Context(), tool.Call{Harness: "claude-code", ID: "a", Name: "Read", Start: _start, End: _start, Outcome: tool.OutcomeOK})
	f.tools.RecordTool(t.Context(), tool.Call{Harness: "codex", ID: "b", Name: "shell", Start: _start, End: _start, Outcome: tool.OutcomeOK})

	claude, _ := points(t, f.readers.collect(t, "claude-code")["agent.tool.calls"], semconv.GenAIToolName("Read"))
	codex, _ := points(t, f.readers.collect(t, "codex")["agent.tool.calls"], semconv.GenAIToolName("shell"))
	assert.InDelta(t, 1.0, claude, 0)
	assert.InDelta(t, 1.0, codex, 0)
}

func TestMetricsShutdownIsIdempotentAndRecordingAfterIsSafe(t *testing.T) {
	t.Parallel()

	r := &readers{}
	m := otelexport.NewMetrics(nil, otelexport.WithMetricReader(r.get))
	rec := otelexport.NewToolRecorder(otelexport.NewTracing(&recordingExporter{}, otelexport.WithSyncExport()), m)
	rec.RecordTool(t.Context(), tool.Call{Harness: "claude-code", ID: "a", Start: _start, End: _start, Outcome: tool.OutcomeOK})

	require.NoError(t, m.Shutdown(t.Context()))
	require.NoError(t, m.Shutdown(t.Context()))
	assert.NotPanics(t, func() {
		rec.RecordTool(t.Context(), tool.Call{Harness: "claude-code", ID: "b", Start: _start, End: _start, Outcome: tool.OutcomeOK})
	})
}

func TestProgressSnapshotsAreNotCountedAsRuns(t *testing.T) {
	t.Parallel()

	f := newFixture()
	f.runs.RecordRun(t.Context(), agentrun.Run{Kind: agentrun.KindTurn, Ref: child(4), Harness: "claude-code", Start: _start, End: _start.Add(time.Minute), Partial: true, Seq: 1})
	f.runs.RecordRun(t.Context(), agentrun.Run{Kind: agentrun.KindTurn, Ref: _turnRef, Harness: "claude-code", Start: _start, End: _start.Add(2 * time.Minute)})

	turns, _ := points(t, f.readers.collect(t, "claude-code")["agent.turns"], semconv.GenAIOperationNameInvokeAgent)
	assert.InDelta(t, 1.0, turns, 0)
}
