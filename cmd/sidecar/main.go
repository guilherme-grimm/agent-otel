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
	"syscall"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/logobserver"
	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
	"github.com/guilherme-grimm/agent-otel/internal/config"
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
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr))
}

func run(args []string, lookup config.LookupFunc, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}

	switch args[0] {
	case "version":
		fmt.Fprintf(stdout, "%s %s (commit %s, built %s)\n",
			buildinfo.Name, buildinfo.Version, buildinfo.Commit, buildinfo.Date)
		return 0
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
	fmt.Fprintf(w, "usage: %s <serve|version>\n", buildinfo.Name)
}

func serve(lookup config.LookupFunc, stderr io.Writer) error {
	cfg, err := config.Load(lookup)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mux := httpapi.NewMux()
	// Observers outlive the signal so queued exchanges drain on shutdown;
	// Close bounds that with the shutdown timeout.
	px, err := mountProxy(context.WithoutCancel(ctx), cfg, mux, logger)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           mux,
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

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("listen: %w", err)
	}
	if px != nil {
		if err := px.Close(shutdownCtx); err != nil {
			return fmt.Errorf("close proxy: %w", err)
		}
	}
	logger.Info("stopped")
	return nil
}

func mountProxy(
	ctx context.Context, cfg config.Config, mux *http.ServeMux, logger *slog.Logger,
) (*proxy.Handler, error) {
	if !cfg.Features.Proxy {
		return nil, nil //nolint:nilnil // a disabled feature has no handler and no error
	}
	upstream, err := config.ParseUpstream(cfg.AnthropicUpstream)
	if err != nil {
		return nil, fmt.Errorf("anthropic upstream: %w", err)
	}
	px := proxy.New(ctx, upstream, logobserver.New(logger), proxy.WithLogger(logger))
	mux.Handle(_anthropicPrefix+"/", http.StripPrefix(_anthropicPrefix, px))
	return px, nil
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
