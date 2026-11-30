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

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
	"github.com/guilherme-grimm/agent-otel/internal/config"
	"github.com/guilherme-grimm/agent-otel/internal/handler/httpapi"
)

const _readHeaderTimeout = 5 * time.Second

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
		logger := slog.New(slog.NewJSONHandler(stderr, nil))
		if err := serve(lookup, logger); err != nil {
			logger.Error("fatal", slog.Any("error", err))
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

func serve(lookup config.LookupFunc, logger *slog.Logger) error {
	cfg, err := config.Load(lookup)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           httpapi.NewMux(),
		ReadHeaderTimeout: _readHeaderTimeout,
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()

	logger.Info("started",
		slog.String("version", buildinfo.Version),
		slog.String("listen", cfg.ListenAddr),
		slog.String("otlp_endpoint", cfg.OTLPEndpoint),
		slog.Bool("feature_proxy", cfg.Features.Proxy),
		slog.Bool("feature_hooks", cfg.Features.Hooks),
		slog.Bool("feature_content_capture", cfg.Features.ContentCapture),
		slog.Bool("feature_partial_spans", cfg.Features.PartialSpans),
	)

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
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
	logger.Info("stopped")
	return nil
}
