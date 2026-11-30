package otelexport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
)

// NewOTLPTraceExporter returns an OTLP/HTTP span exporter for a collector
// base endpoint such as http://localhost:4318.
func NewOTLPTraceExporter(ctx context.Context, endpoint string) (sdktrace.SpanExporter, error) {
	exp, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpointURL(strings.TrimSuffix(endpoint, "/")+"/v1/traces"))
	if err != nil {
		return nil, fmt.Errorf("otlp trace exporter: %w", err)
	}
	return exp, nil
}

// SetErrorLogger routes OTel SDK internal errors (e.g. export failures) to
// logger instead of the default stderr printer.
func SetErrorLogger(logger *slog.Logger) {
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("otel: sdk error", slog.String("error", err.Error()))
	}))
}

// TracingOption configures Tracing.
type TracingOption func(*Tracing)

// WithBatchOptions configures the batch span processor.
func WithBatchOptions(opts ...sdktrace.BatchSpanProcessorOption) TracingOption {
	return func(t *Tracing) {
		t.newProcessor = func(e sdktrace.SpanExporter) sdktrace.SpanProcessor {
			return sdktrace.NewBatchSpanProcessor(e, opts...)
		}
	}
}

// WithSyncExport exports each span as it ends instead of batching. For tests.
func WithSyncExport() TracingOption {
	return func(t *Tracing) {
		t.newProcessor = sdktrace.NewSimpleSpanProcessor
	}
}

// Tracing hands out one TracerProvider per monitored service (harness), so
// each agent appears as its own service.name, while all of them share a
// single exporter.
type Tracing struct {
	exporter     sdktrace.SpanExporter
	newProcessor func(sdktrace.SpanExporter) sdktrace.SpanProcessor

	mu        sync.Mutex
	providers map[string]*sdktrace.TracerProvider
	closed    bool
}

// NewTracing returns a Tracing exporting to exp. Call Shutdown to flush.
func NewTracing(exp sdktrace.SpanExporter, opts ...TracingOption) *Tracing {
	t := &Tracing{
		exporter:     exp,
		newProcessor: func(e sdktrace.SpanExporter) sdktrace.SpanProcessor { return sdktrace.NewBatchSpanProcessor(e) },
		providers:    make(map[string]*sdktrace.TracerProvider),
	}
	for _, opt := range opts {
		opt(t)
	}
	return t
}

// Tracer returns the tracer for service. After Shutdown it returns a no-op
// tracer.
func (t *Tracing) Tracer(service string) trace.Tracer {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return noop.NewTracerProvider().Tracer(buildinfo.Name)
	}
	p, ok := t.providers[service]
	if !ok {
		p = sdktrace.NewTracerProvider(
			sdktrace.WithSpanProcessor(t.newProcessor(sharedExporter{t.exporter})),
			sdktrace.WithIDGenerator(refIDs{}),
			// Turn trees are assembled from spans exported independently
			// under synthetic sampled parents. A head sampler (e.g. from
			// OTEL_TRACES_SAMPLER) would drop roots and keep children, so
			// sampling is pinned on; sample in the collector instead.
			sdktrace.WithSampler(sdktrace.AlwaysSample()),
			sdktrace.WithResource(resource.NewWithAttributes(_schemaURL,
				semconv.ServiceName(service),
				semconv.TelemetryDistroName(buildinfo.Name),
				semconv.TelemetryDistroVersion(buildinfo.Version),
			)),
		)
		t.providers[service] = p
	}
	return p.Tracer(buildinfo.Name,
		trace.WithInstrumentationVersion(buildinfo.Version),
		trace.WithSchemaURL(_schemaURL),
	)
}

// Shutdown flushes every provider, then shuts the exporter down. It is
// idempotent.
func (t *Tracing) Shutdown(ctx context.Context) error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	providers := t.providers
	t.providers = nil
	t.mu.Unlock()

	var errs []error
	for _, p := range providers {
		if err := p.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if err := t.exporter.Shutdown(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("otel tracing shutdown: %w", err)
	}
	return nil
}

// sharedExporter lets several span processors use one exporter: shutting a
// processor down must not shut the shared exporter down.
type sharedExporter struct {
	sdktrace.SpanExporter
}

func (sharedExporter) Shutdown(context.Context) error { return nil }
