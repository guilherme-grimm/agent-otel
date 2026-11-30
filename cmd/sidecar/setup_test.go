// Internal test package for the same reason as main_test.go: package main
// cannot be imported. The settings logic itself is tested black-box in
// internal/domain/claudesettings.
package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testEnv(t *testing.T) setupEnv {
	t.Helper()
	return setupEnv{
		home:   t.TempDir(),
		cwd:    t.TempDir(),
		exe:    "/opt/agent otel/agent-otel",
		now:    func() time.Time { return time.Unix(1_700_000_000, 0) },
		client: http.DefaultClient,
	}
}

func sidecarEnv(endpoint string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		if k == "AGENT_OTEL_HOOK_ENDPOINT" {
			return endpoint, true
		}
		return "", false
	}
}

func readSettings(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	return m
}

func TestSetup(t *testing.T) {
	t.Parallel()

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(up.Close)

	tests := []struct {
		name       string
		args       []string
		existing   string
		sidecarUp  bool
		wantCode   int
		wantFile   string // relative to home ("~/") or cwd ("./")
		wantBase   string // expected env.ANTHROPIC_BASE_URL; "-" means absent
		wantOut    []string
		wantNoFile bool
		proxyOff   bool
	}{
		{
			name: "user scope install", args: []string{"claude-code"}, sidecarUp: true,
			wantFile: "~/.claude/settings.json", wantBase: "SIDECAR/anthropic",
			wantOut: []string{"updated", "hooks.PreToolUse += AGENT_OTEL_HOOK_ENDPOINT=", "'/opt/agent otel/agent-otel' hook"},
		},
		{
			name: "project scope", args: []string{"claude-code", "--scope", "project"}, sidecarUp: true,
			wantFile: "./.claude/settings.json", wantBase: "SIDECAR/anthropic",
		},
		{
			name: "local scope, hooks only", args: []string{"claude-code", "--scope", "local", "--no-proxy"}, sidecarUp: true,
			wantFile: "./.claude/settings.local.json", wantBase: "-",
		},
		{
			name: "dry run writes nothing", args: []string{"claude-code", "--dry-run"}, sidecarUp: true,
			wantNoFile: true, wantOut: []string{"would update"},
		},
		{
			name: "foreign base url fails", args: []string{"claude-code"}, sidecarUp: true,
			existing: `{"env":{"ANTHROPIC_BASE_URL":"https://gateway"}}`, wantCode: 1,
		},
		{
			name: "sidecar down warns but installs", args: []string{"claude-code"},
			wantFile: "~/.claude/settings.json", wantBase: "SIDECAR/anthropic",
			wantOut: []string{"warning: the sidecar is not answering"},
		},
		{
			name: "proxy feature disabled installs hooks only", args: []string{"claude-code"}, sidecarUp: true,
			proxyOff: true, wantFile: "~/.claude/settings.json", wantBase: "-",
			wantOut: []string{"proxy feature is disabled"},
		},
		{name: "unknown scope", args: []string{"claude-code", "--scope", "galaxy"}, wantCode: 2},
		{name: "unknown harness", args: []string{"cursor"}, wantCode: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := testEnv(t)
			endpoint := "http://127.0.0.1:1"
			if tt.sidecarUp {
				endpoint = up.URL
			}
			userFile := filepath.Join(env.home, ".claude", "settings.json")
			if tt.existing != "" {
				require.NoError(t, os.MkdirAll(filepath.Dir(userFile), 0o700))
				require.NoError(t, os.WriteFile(userFile, []byte(tt.existing), 0o600))
			}
			var stdout, stderr bytes.Buffer

			lookup := sidecarEnv(endpoint)
			if tt.proxyOff {
				base := lookup
				lookup = func(k string) (string, bool) {
					if k == "AGENT_OTEL_FEATURE_PROXY" {
						return "false", true
					}
					return base(k)
				}
			}

			code := runSetup(tt.args, lookup, env, &stdout, &stderr)

			require.Equal(t, tt.wantCode, code, "stderr: %s", stderr.String())
			for _, s := range tt.wantOut {
				assert.Contains(t, stdout.String(), s)
			}
			if tt.wantNoFile {
				assert.NoFileExists(t, userFile)
			}
			if tt.wantFile == "" {
				return
			}
			path := filepath.Join(env.home, tt.wantFile[2:])
			if tt.wantFile[0] == '.' {
				path = filepath.Join(env.cwd, tt.wantFile[2:])
			}
			got := readSettings(t, path)
			envVars, _ := got["env"].(map[string]any)
			if tt.wantBase == "-" {
				assert.NotContains(t, envVars, "ANTHROPIC_BASE_URL")
			} else {
				assert.Equal(t, endpoint+"/anthropic", envVars["ANTHROPIC_BASE_URL"])
			}
		})
	}
}

func TestSetupIsIdempotentAndReversible(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	path := filepath.Join(env.home, ".claude", "settings.json")
	original := `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"notify"}]}]}}`
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))
	lookup := sidecarEnv("http://127.0.0.1:1")
	var out bytes.Buffer

	require.Equal(t, 0, runSetup([]string{"claude-code"}, lookup, env, &out, &out))
	assert.Contains(t, out.String(), "backup: "+path+".agent-otel-1700000000000000000.bak")
	backup, err := os.ReadFile(path + ".agent-otel-1700000000000000000.bak")
	require.NoError(t, err)
	assert.Equal(t, original, string(backup), "the backup is the file before any change")

	out.Reset()
	require.Equal(t, 0, runSetup([]string{"claude-code"}, lookup, env, &out, &out))
	assert.Contains(t, out.String(), "already up to date")

	out.Reset()
	require.Equal(t, 0, runSetup([]string{"claude-code", "--uninstall"}, lookup, env, &out, &out))
	var want map[string]any
	require.NoError(t, json.Unmarshal([]byte(original), &want))
	assert.Equal(t, want, readSettings(t, path))
}

func TestSetupCarriesANonDefaultEndpointIntoTheHookCommand(t *testing.T) {
	t.Parallel()

	env := testEnv(t)
	var out bytes.Buffer

	code := runSetup([]string{"claude-code", "--scope", "project"}, sidecarEnv("http://127.0.0.1:9123"), env, &out, &out)

	require.Equal(t, 0, code, out.String())
	got := readSettings(t, filepath.Join(env.cwd, ".claude", "settings.json"))
	hooks, ok := got["hooks"].(map[string]any)
	require.True(t, ok)
	raw, err := json.Marshal(hooks["Stop"])
	require.NoError(t, err)
	assert.Contains(t, string(raw), "AGENT_OTEL_HOOK_ENDPOINT=http://127.0.0.1:9123 '/opt/agent otel/agent-otel' hook")
}
