package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/settingsfile"
	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
	"github.com/guilherme-grimm/agent-otel/internal/config"
	"github.com/guilherme-grimm/agent-otel/internal/domain/claudesettings"
)

const _healthTimeout = time.Second

// setupEnv is everything setup touches outside its arguments, so tests can
// point it at temporary directories.
type setupEnv struct {
	home, cwd, exe string
	now            func() time.Time
	client         *http.Client
}

func realSetupEnv() (setupEnv, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return setupEnv{}, fmt.Errorf("home dir: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return setupEnv{}, fmt.Errorf("working dir: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return setupEnv{}, fmt.Errorf("own path: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return setupEnv{home: home, cwd: cwd, exe: exe, now: time.Now, client: http.DefaultClient}, nil
}

func settingsPath(scope string, env setupEnv) (string, error) {
	switch scope {
	case "user":
		return filepath.Join(env.home, ".claude", "settings.json"), nil
	case "project":
		return filepath.Join(env.cwd, ".claude", "settings.json"), nil
	case "local":
		return filepath.Join(env.cwd, ".claude", "settings.local.json"), nil
	default:
		return "", fmt.Errorf("unknown scope %q (user, project or local)", scope)
	}
}

// runSetup wires a harness to the sidecar by editing its settings.
func runSetup(args []string, lookup config.LookupFunc, env setupEnv, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scope := fs.String("scope", "user", "settings to edit: user, project or local")
	uninstall := fs.Bool("uninstall", false, "remove the integration")
	force := fs.Bool("force", false, "replace an existing ANTHROPIC_BASE_URL")
	noProxy := fs.Bool("no-proxy", false, "install hooks only, leave ANTHROPIC_BASE_URL alone")
	dryRun := fs.Bool("dry-run", false, "print the changes without writing")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "usage: %s setup claude-code [flags]\n", buildinfo.Name)
		fs.PrintDefaults()
	}
	target, flags := splitTarget(args)
	if target != "claude-code" {
		fs.Usage()
		return 2
	}
	if err := fs.Parse(flags); err != nil {
		return 2
	}

	cfg, err := config.Load(lookup)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", buildinfo.Name, err)
		return 1
	}
	path, err := settingsPath(*scope, env)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", buildinfo.Name, err)
		return 2
	}
	sidecar := strings.TrimSuffix(cfg.HookEndpoint, "/")
	var hookEnv []string
	if cfg.HookEndpoint != config.Default().HookEndpoint {
		// Hooks run later, outside this shell: carry the endpoint along.
		hookEnv = append(hookEnv, buildinfo.EnvPrefix()+"HOOK_ENDPOINT="+cfg.HookEndpoint)
	}
	opts := claudesettings.Options{
		BaseURL:     sidecar + _anthropicPrefix,
		HookCommand: claudesettings.QuoteCommand(env.exe, hookEnv...),
		Force:       *force,
	}
	switch {
	case *noProxy:
		opts.BaseURL = ""
	case !cfg.Features.Proxy:
		// A base URL pointing at an unmounted proxy would break every call.
		opts.BaseURL = ""
		fmt.Fprintf(stdout, "proxy feature is disabled: installing hooks only.\n")
	}

	if err := applySettings(path, opts, *uninstall, *dryRun, env, stdout); err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", buildinfo.Name, err)
		return 1
	}
	if !*uninstall && !healthy(env.client, sidecar) {
		fmt.Fprintf(stdout, "\nwarning: the sidecar is not answering at %s/healthz\n"+
			"start it with `%s serve` (or `make up`) before starting Claude Code.\n", sidecar, buildinfo.Name)
	}
	return 0
}

func splitTarget(args []string) (target string, flags []string) {
	if len(args) == 0 {
		return "", nil
	}
	return args[0], args[1:]
}

func applySettings(
	path string, opts claudesettings.Options, uninstall, dryRun bool, env setupEnv, stdout io.Writer,
) error {
	current, err := settingsfile.Read(path)
	if err != nil {
		return err
	}
	var next []byte
	var changes []string
	if uninstall {
		next, changes, err = claudesettings.Uninstall(current, opts.BaseURL, opts.HookCommand)
	} else {
		next, changes, err = claudesettings.Install(current, opts)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(changes) == 0 {
		fmt.Fprintf(stdout, "%s is already up to date.\n", path)
		return nil
	}

	verb := "updated"
	if dryRun {
		verb = "would update"
	}
	fmt.Fprintf(stdout, "%s %s:\n", verb, path)
	for _, c := range changes {
		fmt.Fprintf(stdout, "  %s\n", c)
	}
	if dryRun {
		return nil
	}
	backup, err := settingsfile.Backup(path, env.now())
	if err != nil {
		return err
	}
	if err := settingsfile.WriteAtomic(path, next); err != nil {
		return err
	}
	if backup != "" {
		fmt.Fprintf(stdout, "backup: %s\n", backup)
	}
	return nil
}

func healthy(client *http.Client, sidecar string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), _healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sidecar+"/healthz", http.NoBody)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode == http.StatusOK
}
