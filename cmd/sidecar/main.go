// Command sidecar is the composition root: it wires configuration, ingestors
// and exporters together. It holds no logic of its own.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/hookclient"
	"github.com/guilherme-grimm/agent-otel/internal/adapter/logobserver"
	"github.com/guilherme-grimm/agent-otel/internal/adapter/otelexport"
	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
	"github.com/guilherme-grimm/agent-otel/internal/config"
	"github.com/guilherme-grimm/agent-otel/internal/domain/anthropic"
	"github.com/guilherme-grimm/agent-otel/internal/domain/claudehooks"
	"github.com/guilherme-grimm/agent-otel/internal/domain/harness"
	"github.com/guilherme-grimm/agent-otel/internal/domain/turns"
	"github.com/guilherme-grimm/agent-otel/internal/dto/event"
	"github.com/guilherme-grimm/agent-otel/internal/dto/exchange"
	"github.com/guilherme-grimm/agent-otel/internal/handler/hookapi"
	"github.com/guilherme-grimm/agent-otel/internal/handler/httpapi"
	"github.com/guilherme-grimm/agent-otel/internal/handler/proxy"
)

const (
	_readHeaderTimeout = 5 * time.Second
	// _anthropicPrefix is where the Anthropic proxy is mounted; point
	// ANTHROPIC_BASE_URL at http://<listen addr>/anthropic.
	_anthropicPrefix = "/anthropic"
)

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, lookup config.LookupFunc, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}

	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "%s %s (commit %s, built %s)\n",
			buildinfo.Name, buildinfo.Version, buildinfo.Commit, buildinfo.Date)
		return 0
	case "hook":
		runHook(args[1:], lookup, stdin)
		return 0
	case "setup":
		env, err := realSetupEnv()
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", buildinfo.Name, err)
			return 1
		}
		return runSetup(args[1:], lookup, env, stdout, stderr)
	case "serve":
		if err := serve(lookup, stderr); err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", buildinfo.Name, err)
			return 1
		}
		return 0
	default:
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprintf(w, "usage: %s <serve|setup claude-code|hook [harness]|version>\n", buildinfo.Name)
}

// runHook forwards one hook payload from stdin to the sidecar. It runs on
// the agent's hot path for every hook event, so it never prints (some
// harnesses feed hook stdout back to the model) and never fails: telemetry
// is best effort, the agent is not.
func runHook(args []string, lookup config.LookupFunc, stdin io.Reader) {
	cfg, err := config.Load(lookup)
	if err != nil {
		cfg = config.Default()
	}
	name := harness.ClaudeCode
	if len(args) > 0 {
		name = args[0]
	}
	if !harness.ValidName(name) {
		return
	}
	// One deadline covers reading stdin too: a harness that never closes
	// it must not stall the agent.
	ctx, cancel := context.WithTimeout(context.Background(), cfg.HookTimeout)
	defer cancel()
	payload, err := readAll(ctx, io.LimitReader(stdin, hookapi.MaxBody))
	if err != nil {
		return
	}
	url := strings.TrimSuffix(cfg.HookEndpoint, "/") + "/hooks/" + name
	_ = hookclient.Send(ctx, hookclient.NewHTTPClient(), url, payload, cfg.HookTimeout)
}

// readAll reads r to EOF or until ctx ends. On timeout the reading
// goroutine is abandoned; the hook process exits right after.
func readAll(ctx context.Context, r io.Reader) ([]byte, error) {
	type result struct {
		b   []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		b, err := io.ReadAll(r)
		done <- result{b: b, err: err}
	}()
	select {
	case res := <-done:
		return res.b, res.err
	case <-ctx.Done():
		return nil, fmt.Errorf("read hook payload: %w", ctx.Err())
	}
}

func serve(lookup config.LookupFunc, stderr io.Writer) error {
	cfg, err := config.Load(lookup)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	otelexport.SetErrorLogger(logger)
	spanExp, err := otelexport.NewOTLPTraceExporter(ctx, cfg.OTLPEndpoint)
	if err != nil {
		return err
	}
	tracing := otelexport.NewTracing(spanExp)
	metricExp, err := otelexport.NewOTLPMetricExporter(ctx, cfg.OTLPEndpoint)
	if err != nil {
		return err
	}
	metrics := otelexport.NewMetrics(metricExp)
	// One correlator joins both ingestion paths into turn traces.
	var corrOpts []turns.Option
	if cfg.Features.PartialSpans {
		corrOpts = append(corrOpts, turns.WithPartialInterval(cfg.PartialSpanInterval))
	}
	corr := turns.New(
		otelexport.NewCallRecorder(tracing, metrics),
		otelexport.NewToolRecorder(tracing, metrics),
		otelexport.NewRunRecorder(tracing, metrics),
		corrOpts...,
	)
	tickCtx, stopTicks := context.WithCancel(context.WithoutCancel(ctx))
	defer stopTicks()
	var ticks sync.WaitGroup
	ticks.Go(func() { corr.Run(tickCtx) })

	// Observers outlive the signal so queued exchanges drain on shutdown;
	// Close bounds that with the shutdown timeout.
	px, err := newProxy(context.WithoutCancel(ctx), cfg, logger, exchange.Fanout(
		logobserver.New(logger),
		anthropic.NewObserver(corr),
	))
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           routes(cfg, px, corr, logger),
		ReadHeaderTimeout: _readHeaderTimeout,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logStarted(logger, cfg)

	select {
	case err := <-errc:
		return fmt.Errorf("listen: %w", err)
	case <-ctx.Done():
	}

	drains := []func(context.Context) error{
		func(context.Context) error { stopTicks(); ticks.Wait(); return nil },
		func(ctx context.Context) error { corr.Close(ctx); return nil },
	}
	if px != nil {
		// The proxy drains first: its last exchanges still land in turns.
		drains = append([]func(context.Context) error{px.Close}, drains...)
	}
	flushes := []func(context.Context) error{tracing.Shutdown, metrics.Shutdown}
	if err := shutdown(context.WithoutCancel(ctx), cfg.ShutdownTimeout, srv, errc, drains, flushes); err != nil {
		return err
	}
	logger.Info("stopped")
	return nil
}

// routes assembles the HTTP surface: health, hook receiver and proxy, each
// only when its feature is enabled.
func routes(cfg config.Config, px *proxy.Handler, sink event.Sink, logger *slog.Logger) http.Handler {
	mux := httpapi.NewMux()
	if cfg.Features.Hooks {
		mux.Handle(hookapi.Pattern, hookapi.New(map[string]event.Normalizer{
			harness.ClaudeCode: claudehooks.Normalizer{},
		}, sink, logger))
	}
	if px == nil {
		return mux
	}
	return httpapi.Prefixed(_anthropicPrefix, px, mux)
}

// shutdown stops traffic, runs the drains in order (proxy observers, then
// closing open runs), then the telemetry flushes, so the last spans are not
// lost. Every phase runs even if an earlier one failed, and the flushes get a
// reserved share of the budget, split between them, so a slow drain or flush
// cannot leave the next one an expired context.
func shutdown(
	parent context.Context, budget time.Duration, srv *http.Server, errc <-chan error,
	drains, flushes []func(context.Context) error,
) error {
	exportBudget := budget / 4
	ctx, cancel := context.WithTimeout(parent, budget-exportBudget)
	defer cancel()

	var errs []error
	if err := srv.Shutdown(ctx); err != nil {
		// Long-lived streams outlasted the budget: cut them, so their
		// exchanges end (as failed) and still get observed.
		errs = append(errs, fmt.Errorf("shutdown: %w", err))
		if err := srv.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close server: %w", err))
		}
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		errs = append(errs, fmt.Errorf("listen: %w", err))
	}
	for _, drain := range drains {
		if err := drain(ctx); err != nil {
			errs = append(errs, fmt.Errorf("drain: %w", err))
		}
	}
	for _, flush := range flushes {
		exportCtx, cancelExport := context.WithTimeout(parent, exportBudget/time.Duration(max(len(flushes), 1)))
		if err := flush(exportCtx); err != nil {
			errs = append(errs, err)
		}
		cancelExport()
	}
	return errors.Join(errs...)
}

func newProxy(
	ctx context.Context, cfg config.Config, logger *slog.Logger, obs exchange.Observer,
) (*proxy.Handler, error) {
	if !cfg.Features.Proxy {
		return nil, nil //nolint:nilnil // a disabled feature has no handler and no error
	}
	upstream, err := config.ParseHTTPURL("anthropic upstream", cfg.AnthropicUpstream)
	if err != nil {
		return nil, fmt.Errorf("anthropic upstream: %w", err)
	}
	return proxy.New(ctx, upstream, obs, proxy.WithLogger(logger)), nil
}

func logStarted(logger *slog.Logger, cfg config.Config) {
	logger.Info("started",
		slog.String("version", buildinfo.Version),
		slog.String("listen", cfg.ListenAddr),
		slog.String("otlp_endpoint", cfg.OTLPEndpoint),
		slog.Bool("feature_proxy", cfg.Features.Proxy),
		slog.Bool("feature_hooks", cfg.Features.Hooks),
		slog.Bool("feature_content_capture", cfg.Features.ContentCapture),
		slog.Bool("feature_partial_spans", cfg.Features.PartialSpans),
	)
}
