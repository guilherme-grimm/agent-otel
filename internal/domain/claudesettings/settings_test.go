package claudesettings_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/domain/claudesettings"
)

const (
	_cmd  = "/usr/local/bin/agent-otel hook"
	_base = "http://127.0.0.1:4820/anthropic"
)

var _opts = claudesettings.Options{BaseURL: _base, HookCommand: _cmd}

func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	return m
}

func hookCommands(t *testing.T, settings map[string]any, event string) []string {
	t.Helper()
	hooks, _ := settings["hooks"].(map[string]any)
	groups, _ := hooks[event].([]any)
	var out []string
	for _, g := range groups {
		gm, _ := g.(map[string]any)
		hs, _ := gm["hooks"].([]any)
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			c, _ := hm["command"].(string)
			out = append(out, c)
		}
	}
	return out
}

func TestInstall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		in          string
		opts        claudesettings.Options
		wantErr     error
		wantChanges int
		check       func(t *testing.T, out map[string]any, raw string)
	}{
		{
			name:        "new file",
			in:          "",
			opts:        _opts,
			wantChanges: 1 + len(claudesettings.Events),
			check: func(t *testing.T, out map[string]any, _ string) {
				t.Helper()
				env, _ := out["env"].(map[string]any)
				assert.Equal(t, _base, env["ANTHROPIC_BASE_URL"])
				for _, ev := range claudesettings.Events {
					assert.Equal(t, []string{_cmd}, hookCommands(t, out, ev), ev)
				}
			},
		},
		{
			name: "unrelated settings, env and hooks survive in order",
			in: `{"model":"opus","permissions":{"allow":["Bash(ls:*)"]},
				"env":{"FOO":"bar"},
				"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"my-linter"}]}]},
				"statusLine":{"type":"command","command":"x"}}`,
			opts:        _opts,
			wantChanges: 1 + len(claudesettings.Events),
			check: func(t *testing.T, out map[string]any, raw string) {
				t.Helper()
				assert.Equal(t, "opus", out["model"])
				env, _ := out["env"].(map[string]any)
				assert.Equal(t, "bar", env["FOO"])
				assert.Equal(t, []string{"my-linter", _cmd}, hookCommands(t, out, "PreToolUse"))
				assert.NotNil(t, out["statusLine"])
				assert.Less(t, strings.Index(raw, `"model"`), strings.Index(raw, `"permissions"`))
				assert.Less(t, strings.Index(raw, `"permissions"`), strings.Index(raw, `"statusLine"`))
			},
		},
		{
			name:        "already installed changes nothing",
			in:          mustInstall(t, "", _opts),
			opts:        _opts,
			wantChanges: 0,
		},
		{
			name:    "foreign base url is refused",
			in:      `{"env":{"ANTHROPIC_BASE_URL":"https://gateway.corp/anthropic"}}`,
			opts:    _opts,
			wantErr: claudesettings.ErrForeignBaseURL,
		},
		{
			name:        "foreign base url replaced with force, previous value kept",
			in:          `{"env":{"ANTHROPIC_BASE_URL":"https://gateway.corp/anthropic"}}`,
			opts:        claudesettings.Options{BaseURL: _base, HookCommand: _cmd, Force: true},
			wantChanges: 1 + len(claudesettings.Events),
			check: func(t *testing.T, out map[string]any, _ string) {
				t.Helper()
				env, _ := out["env"].(map[string]any)
				assert.Equal(t, _base, env["ANTHROPIC_BASE_URL"])
				assert.Equal(t, "https://gateway.corp/anthropic", env[claudesettings.PreviousBaseURLVar])
			},
		},
		{
			name:        "hooks only",
			in:          `{}`,
			opts:        claudesettings.Options{HookCommand: _cmd},
			wantChanges: len(claudesettings.Events),
			check: func(t *testing.T, out map[string]any, _ string) {
				t.Helper()
				assert.NotContains(t, out, "env")
			},
		},
		{
			name: "tool hooks get a match-all matcher, others none",
			in:   "",
			opts: _opts,
			check: func(t *testing.T, out map[string]any, _ string) {
				t.Helper()
				assert.Equal(t, "*", firstGroup(t, out, "PreToolUse")["matcher"])
				assert.NotContains(t, firstGroup(t, out, "Stop"), "matcher")
			},
			wantChanges: 1 + len(claudesettings.Events),
		},
		{
			name:        "a restrictive matcher running our command is not a catch-all",
			in:          `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"` + _cmd + `"}]}]}}`,
			opts:        claudesettings.Options{HookCommand: _cmd},
			wantChanges: len(claudesettings.Events),
			check: func(t *testing.T, out map[string]any, _ string) {
				t.Helper()
				assert.Equal(t, []string{_cmd, _cmd}, hookCommands(t, out, "PreToolUse"))
			},
		},
		{name: "trailing data", in: `{} []`, opts: _opts, wantErr: claudesettings.ErrInvalid},
		{name: "not json", in: `{nope`, opts: _opts, wantErr: claudesettings.ErrInvalid},
		{name: "array", in: `[]`, opts: _opts, wantErr: claudesettings.ErrInvalid},
		{name: "hooks is not an object", in: `{"hooks":[]}`, opts: _opts, wantErr: claudesettings.ErrInvalid},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out, changes, err := claudesettings.Install([]byte(tt.in), tt.opts)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, changes, tt.wantChanges)
			if tt.check != nil {
				tt.check(t, decode(t, out), string(out))
			}
		})
	}
}

func firstGroup(t *testing.T, settings map[string]any, event string) map[string]any {
	t.Helper()
	hooks, ok := settings["hooks"].(map[string]any)
	require.True(t, ok)
	groups, ok := hooks[event].([]any)
	require.True(t, ok)
	require.NotEmpty(t, groups)
	g, ok := groups[0].(map[string]any)
	require.True(t, ok)
	return g
}

func mustInstall(t *testing.T, in string, opts claudesettings.Options) string {
	t.Helper()
	out, _, err := claudesettings.Install([]byte(in), opts)
	require.NoError(t, err)
	return string(out)
}

func TestUninstallRestoresTheOriginal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
	}{
		{name: "empty", in: `{}`},
		{
			name: "with unrelated hooks and env",
			in: `{"env":{"FOO":"bar"},"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"my-linter"}]}],
				"Stop":[{"hooks":[{"type":"command","command":"notify"}]}]},"model":"opus"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			installed := mustInstall(t, tt.in, _opts)
			out, changes, err := claudesettings.Uninstall([]byte(installed), _base, _cmd)

			require.NoError(t, err)
			assert.NotEmpty(t, changes)
			assert.Equal(t, decode(t, []byte(tt.in)), decode(t, out))
		})
	}
}

func TestUninstallKeepsWhatIsNotOurs(t *testing.T) {
	t.Parallel()

	in := `{"env":{"ANTHROPIC_BASE_URL":"https://gateway.corp"},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"notify"},{"type":"command","command":"` + _cmd + `"}]}]}}`

	out, changes, err := claudesettings.Uninstall([]byte(in), _base, _cmd)

	require.NoError(t, err)
	assert.Equal(t, []string{"hooks.Stop -= " + _cmd}, changes)
	got := decode(t, out)
	env, _ := got["env"].(map[string]any)
	assert.Equal(t, "https://gateway.corp", env["ANTHROPIC_BASE_URL"], "a foreign base url is not ours to remove")
	assert.Equal(t, []string{"notify"}, hookCommands(t, got, "Stop"))
}

func TestQuoteCommandWithEnv(t *testing.T) {
	t.Parallel()

	got := claudesettings.QuoteCommand("/usr/bin/agent-otel", "AGENT_OTEL_HOOK_ENDPOINT=http://127.0.0.1:9000")

	assert.Equal(t, "AGENT_OTEL_HOOK_ENDPOINT=http://127.0.0.1:9000 /usr/bin/agent-otel hook", got)
	assert.Equal(t, "AGENT_OTEL_HOOK_ENDPOINT='http://h/?a=1&b=2' /usr/bin/agent-otel hook",
		claudesettings.QuoteCommand("/usr/bin/agent-otel", "AGENT_OTEL_HOOK_ENDPOINT=http://h/?a=1&b=2"))
}

func TestQuoteCommand(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "/usr/local/bin/agent-otel", want: "/usr/local/bin/agent-otel hook"},
		{name: "spaces", in: "/Users/me/My Tools/agent-otel", want: "'/Users/me/My Tools/agent-otel' hook"},
		{name: "single quote", in: "/tmp/it's/agent-otel", want: `'/tmp/it'\''s/agent-otel' hook`},
		{name: "command separator", in: "/opt/agent; touch /tmp/pwn", want: "'/opt/agent; touch /tmp/pwn' hook"},
		{name: "ampersand", in: "/opt/R&D/agent-otel", want: "'/opt/R&D/agent-otel' hook"},
		{name: "glob", in: "/opt/*/agent-otel", want: "'/opt/*/agent-otel' hook"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, claudesettings.QuoteCommand(tt.in))
		})
	}
}

func TestForcedInstallIsUndoneByUninstall(t *testing.T) {
	t.Parallel()

	original := `{"env":{"ANTHROPIC_BASE_URL":"https://gateway.corp/anthropic","FOO":"1"}}`
	forced := mustInstall(t, original, claudesettings.Options{BaseURL: _base, HookCommand: _cmd, Force: true})

	out, changes, err := claudesettings.Uninstall([]byte(forced), _base, _cmd)

	require.NoError(t, err)
	assert.Contains(t, changes, "env.ANTHROPIC_BASE_URL restored to https://gateway.corp/anthropic")
	assert.Equal(t, decode(t, []byte(original)), decode(t, out))
}
