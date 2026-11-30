package otelexport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
	"github.com/guilherme-grimm/agent-otel/internal/dto/agentrun"
	"github.com/guilherme-grimm/agent-otel/internal/dto/llm"
	"github.com/guilherme-grimm/agent-otel/internal/dto/tool"
)

const _defaultMetricInterval = 15 * time.Second

// Metric attribute keys. Every metric label must be one of AllowedMetricKeys:
// all are low-cardinality. The harness is the resource's service.name, and
// session, turn, agent and tool_use ids never become labels; exemplars link
// measurements to their spans instead.
const (
	attrOutcome = attribute.Key("agent.outcome")
	attrCacheOp = attribute.Key("agent.cache.op")
)

// AllowedMetricKeys is the closed set of metric attribute keys.
var AllowedMetricKeys = map[attribute.Key]bool{
	semconv.GenAIOperationNameKey: true,
	semconv.GenAIProviderNameKey:  true,
	semconv.GenAIRequestModelKey:  true,
	semconv.GenAIResponseModelKey: true,
	semconv.GenAITokenTypeKey:     true,
	semconv.GenAIToolNameKey:      true,
	semconv.GenAIAgentNameKey:     true,
	semconv.ErrorTypeKey:          true,
	attrOutcome:                   true,
	attrCacheOp:                   true,
}

// Bucket boundaries: GenAI semconv recommendations for tokens and model
// latency; tools and agent runs span milliseconds to tens of minutes.
var (
	_tokenBuckets = []float64{1, 4, 16, 64, 256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864}
	_llmBuckets   = []float64{0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24, 20.48, 40.96, 81.92}
	_runBuckets   = []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600, 1800, 3600}
)

// NewOTLPMetricExporter returns an OTLP/HTTP metric exporter for a collector
// base endpoint such as http://localhost:4318.
func NewOTLPMetricExporter(ctx context.Context, endpoint string) (sdkmetric.Exporter, error) {
	exp, err := otlpmetrichttp.New(ctx,
		otlpmetrichttp.WithEndpointURL(strings.TrimSuffix(endpoint, "/")+"/v1/metrics"))
	if err != nil {
		return nil, fmt.Errorf("otlp metric exporter: %w", err)
	}
	return exp, nil
}

// MetricsOption configures Metrics.
type MetricsOption func(*Metrics)

// WithMetricReader replaces the periodic OTLP reader factory. For tests:
// a ManualReader per service lets them collect deterministically.
func WithMetricReader(newReader func(service string) sdkmetric.Reader) MetricsOption {
	return func(m *Metrics) { m.newReader = newReader }
}

// WithMetricInterval sets the export interval of the periodic reader.
func WithMetricInterval(d time.Duration) MetricsOption {
	return func(m *Metrics) { m.interval = d }
}

// Metrics hands out instruments per monitored service (harness), each on its
// own MeterProvider so the harness is the service.name, sharing one exporter.
type Metrics struct {
	exporter  sdkmetric.Exporter
	interval  time.Duration
	newReader func(service string) sdkmetric.Reader

	mu        sync.Mutex
	providers map[string]*sdkmetric.MeterProvider
	inst      map[string]*instruments
	closed    bool
}

// NewMetrics returns Metrics exporting to exp (nil when a test supplies its
// own readers). Call Shutdown to flush.
func NewMetrics(exp sdkmetric.Exporter, opts ...MetricsOption) *Metrics {
	m := &Metrics{
		exporter:  exp,
		interval:  _defaultMetricInterval,
		providers: make(map[string]*sdkmetric.MeterProvider),
		inst:      make(map[string]*instruments),
	}
	m.newReader = func(string) sdkmetric.Reader {
		return sdkmetric.NewPeriodicReader(sharedMetricExporter{m.exporter}, sdkmetric.WithInterval(m.interval))
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// Shutdown flushes every provider, then the shared exporter. Idempotent.
func (m *Metrics) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	providers := m.providers
	m.providers, m.inst = nil, nil
	m.mu.Unlock()

	var errs []error
	for _, p := range providers {
		if err := p.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if m.exporter != nil {
		if err := m.exporter.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("otel metrics shutdown: %w", err)
	}
	return nil
}

func (m *Metrics) instruments(service string) *instruments {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return newInstruments(noop.NewMeterProvider().Meter(buildinfo.Name))
	}
	if in, ok := m.inst[service]; ok {
		return in
	}
	p := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(m.newReader(service)),
		sdkmetric.WithResource(resource.NewWithAttributes(_schemaURL,
			semconv.ServiceName(service),
			semconv.TelemetryDistroName(buildinfo.Name),
			semconv.TelemetryDistroVersion(buildinfo.Version),
		)),
	)
	in := newInstruments(p.Meter(buildinfo.Name,
		metric.WithInstrumentationVersion(buildinfo.Version),
		metric.WithSchemaURL(_schemaURL),
	))
	m.providers[service] = p
	m.inst[service] = in
	return in
}

type instruments struct {
	tokenUsage    metric.Int64Histogram
	opDuration    metric.Float64Histogram
	firstChunk    metric.Float64Histogram
	cacheTokens   metric.Int64Counter
	reasonTokens  metric.Int64Counter
	llmErrors     metric.Int64Counter
	spawns        metric.Int64Counter
	denials       metric.Int64Counter
	turns         metric.Int64Counter
	turnDuration  metric.Float64Histogram
	subagents     metric.Int64Counter
	agentDuration metric.Float64Histogram
	toolCalls     metric.Int64Counter
	toolDuration  metric.Float64Histogram
}

// newInstruments creates every instrument. Creation only fails on invalid
// names or units, which are constants here, so errors fall back to no-ops.
func newInstruments(meter metric.Meter) *instruments {
	nop := noop.NewMeterProvider().Meter("")
	i64h := func(name, unit, desc string, b []float64) metric.Int64Histogram {
		h, err := meter.Int64Histogram(name, metric.WithUnit(unit), metric.WithDescription(desc), metric.WithExplicitBucketBoundaries(b...))
		if err != nil {
			h, _ = nop.Int64Histogram(name)
		}
		return h
	}
	f64h := func(name, desc string, b []float64) metric.Float64Histogram {
		h, err := meter.Float64Histogram(name, metric.WithUnit("s"), metric.WithDescription(desc), metric.WithExplicitBucketBoundaries(b...))
		if err != nil {
			h, _ = nop.Float64Histogram(name)
		}
		return h
	}
	i64c := func(name, unit, desc string) metric.Int64Counter {
		c, err := meter.Int64Counter(name, metric.WithUnit(unit), metric.WithDescription(desc))
		if err != nil {
			c, _ = nop.Int64Counter(name)
		}
		return c
	}
	return &instruments{
		tokenUsage:    i64h("gen_ai.client.token.usage", "{token}", "Tokens used per model call.", _tokenBuckets),
		opDuration:    f64h("gen_ai.client.operation.duration", "Model call duration.", _llmBuckets),
		firstChunk:    f64h("gen_ai.client.operation.time_to_first_chunk", "Time to the first streamed content chunk.", _llmBuckets),
		cacheTokens:   i64c("agent.llm.cache.tokens", "{token}", "Prompt-cache tokens read or written."),
		reasonTokens:  i64c("agent.llm.reasoning.tokens", "{token}", "Output tokens spent on reasoning."),
		llmErrors:     i64c("agent.llm.errors", "{call}", "Failed model calls, by error type."),
		spawns:        i64c("agent.subagent.spawns", "{run}", "Subagents started."),
		denials:       i64c("agent.tool.denials", "{call}", "Tool calls denied before running."),
		turns:         i64c("agent.turns", "{turn}", "User turns handled."),
		turnDuration:  f64h("agent.turn.duration", "User turn duration, prompt to stop.", _runBuckets),
		subagents:     i64c("agent.subagent.runs", "{run}", "Subagent runs."),
		agentDuration: f64h("agent.subagent.duration", "Subagent run duration.", _runBuckets),
		toolCalls:     i64c("agent.tool.calls", "{call}", "Tool calls."),
		toolDuration:  f64h("agent.tool.duration", "Tool execution duration.", _runBuckets),
	}
}

// recordCall records a model call. ctx must carry the call's span so the
// SDK attaches it as an exemplar.
func (m *Metrics) recordCall(ctx context.Context, c llm.Call) {
	in := m.instruments(c.Harness)
	base := []attribute.KeyValue{
		semconv.GenAIOperationNameChat,
		semconv.GenAIProviderNameKey.String(c.Provider),
	}
	if c.RequestModel != "" {
		base = append(base, semconv.GenAIRequestModel(c.RequestModel))
	}
	if c.ResponseModel != "" {
		base = append(base, semconv.GenAIResponseModel(c.ResponseModel))
	}

	durAttrs := base
	if c.ErrorType != "" {
		durAttrs = append(append([]attribute.KeyValue(nil), base...), semconv.ErrorTypeKey.String(c.ErrorType))
		in.llmErrors.Add(ctx, 1, metric.WithAttributes(durAttrs...))
	}
	in.opDuration.Record(ctx, c.End.Sub(c.Start).Seconds(), metric.WithAttributes(durAttrs...))
	if !c.FirstChunk.IsZero() {
		in.firstChunk.Record(ctx, c.FirstChunk.Sub(c.Start).Seconds(), metric.WithAttributes(base...))
	}
	if c.ResponseID == "" {
		return // no usage without a response
	}
	with := func(kv ...attribute.KeyValue) metric.MeasurementOption {
		return metric.WithAttributes(append(append([]attribute.KeyValue(nil), base...), kv...)...)
	}
	in.tokenUsage.Record(ctx, c.Usage.InputTokens, with(semconv.GenAITokenTypeInput))
	in.tokenUsage.Record(ctx, c.Usage.OutputTokens, with(semconv.GenAITokenTypeOutput))
	if c.Usage.CacheReadTokens > 0 {
		in.cacheTokens.Add(ctx, c.Usage.CacheReadTokens, with(attrCacheOp.String("read")))
	}
	if c.Usage.CacheCreationTokens > 0 {
		in.cacheTokens.Add(ctx, c.Usage.CacheCreationTokens, with(attrCacheOp.String("creation")))
	}
	if c.Usage.ReasoningTokens > 0 {
		in.reasonTokens.Add(ctx, c.Usage.ReasoningTokens, with())
	}
}

func (m *Metrics) recordTool(ctx context.Context, c tool.Call) {
	in := m.instruments(c.Harness)
	attrs := metric.WithAttributes(
		semconv.GenAIOperationNameExecuteTool,
		semconv.GenAIToolName(c.Name),
		attrOutcome.String(string(c.Outcome)),
	)
	in.toolCalls.Add(ctx, 1, attrs)
	in.toolDuration.Record(ctx, c.End.Sub(c.Start).Seconds(), attrs)
	if c.Outcome == tool.OutcomeDenied {
		in.denials.Add(ctx, 1, metric.WithAttributes(semconv.GenAIToolName(c.Name)))
	}
}

// recordRunStart counts subagents when they spawn, not when they end.
func (m *Metrics) recordRunStart(ctx context.Context, r agentrun.Run) {
	if r.Kind != agentrun.KindSubagent {
		return
	}
	m.instruments(r.Harness).spawns.Add(ctx, 1, metric.WithAttributes(
		semconv.GenAIOperationNameInvokeAgent,
		semconv.GenAIAgentName(agentName(r)),
	))
}

func (m *Metrics) recordRun(ctx context.Context, r agentrun.Run) {
	in := m.instruments(r.Harness)
	outcome := "completed"
	if r.Interrupted {
		outcome = _interrupted
	}
	attrs := metric.WithAttributes(
		semconv.GenAIOperationNameInvokeAgent,
		semconv.GenAIAgentName(agentName(r)),
		attrOutcome.String(outcome),
	)
	d := r.End.Sub(r.Start).Seconds()
	if r.Kind == agentrun.KindSubagent {
		in.subagents.Add(ctx, 1, attrs)
		in.agentDuration.Record(ctx, d, attrs)
		return
	}
	in.turns.Add(ctx, 1, attrs)
	in.turnDuration.Record(ctx, d, attrs)
}

// sharedMetricExporter lets several readers use one exporter without one
// reader's shutdown closing it for the others.
type sharedMetricExporter struct {
	sdkmetric.Exporter
}

func (sharedMetricExporter) Shutdown(context.Context) error { return nil }
