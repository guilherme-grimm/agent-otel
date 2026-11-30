package config_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
	"github.com/guilherme-grimm/agent-otel/internal/config"
)

// env returns a LookupFunc over unprefixed keys, so tests survive a rename.
func env(kv map[string]string) config.LookupFunc {
	prefix := buildinfo.EnvPrefix()
	return func(key string) (string, bool) {
		v, ok := kv[strings.TrimPrefix(key, prefix)]
		return v, ok
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		env          map[string]string
		want         func(*config.Config)
		wantErrIs    error
		wantFieldErr bool
	}{
		{
			name: "defaults",
			want: func(*config.Config) {},
		},
		{
			name: "overrides",
			env: map[string]string{
				"LISTEN_ADDR":             "0.0.0.0:9000",
				"FEATURE_CONTENT_CAPTURE": "true",
				"FEATURE_PROXY":           "false",
				"PARTIAL_SPAN_INTERVAL":   "30s",
			},
			want: func(c *config.Config) {
				c.ListenAddr = "0.0.0.0:9000"
				c.Features.ContentCapture = true
				c.Features.Proxy = false
				c.PartialSpanInterval = 30 * time.Second
			},
		},
		{
			name:         "bad bool",
			env:          map[string]string{"FEATURE_HOOKS": "yes please"},
			wantFieldErr: true,
		},
		{
			name:         "bad duration",
			env:          map[string]string{"SHUTDOWN_TIMEOUT": "soon"},
			wantFieldErr: true,
		},
		{
			name:      "empty listen addr",
			env:       map[string]string{"LISTEN_ADDR": ""},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "malformed otlp endpoint",
			env:       map[string]string{"OTLP_ENDPOINT": "%"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "relative otlp endpoint",
			env:       map[string]string{"OTLP_ENDPOINT": "localhost:4318"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "empty otlp endpoint",
			env:       map[string]string{"OTLP_ENDPOINT": ""},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "zero partial interval with partial spans on",
			env:       map[string]string{"PARTIAL_SPAN_INTERVAL": "0s"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "relative upstream",
			env:       map[string]string{"ANTHROPIC_UPSTREAM": "/v1"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "credentials in invalid upstream are not echoed",
			env:       map[string]string{"ANTHROPIC_UPSTREAM": "ftp://alice:s3cret@example.com"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "credentials in unparsable upstream are not echoed",
			env:       map[string]string{"ANTHROPIC_UPSTREAM": "https://alice:s3cret@host:bad"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "non-http upstream",
			env:       map[string]string{"ANTHROPIC_UPSTREAM": "ftp://example.com"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name: "bad upstream ignored when proxy is off",
			env: map[string]string{
				"ANTHROPIC_UPSTREAM": "nope",
				"FEATURE_PROXY":      "false",
			},
			want: func(c *config.Config) {
				c.AnthropicUpstream = "nope"
				c.Features.Proxy = false
			},
		},
		{
			name: "hook client settings",
			env:  map[string]string{"HOOK_ENDPOINT": "http://10.0.0.2:4820", "HOOK_TIMEOUT": "250ms"},
			want: func(c *config.Config) {
				c.HookEndpoint = "http://10.0.0.2:4820"
				c.HookTimeout = 250 * time.Millisecond
			},
		},
		{
			name:      "bad hook endpoint",
			env:       map[string]string{"HOOK_ENDPOINT": "4820"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name:      "zero hook timeout",
			env:       map[string]string{"HOOK_TIMEOUT": "0s"},
			wantErrIs: config.ErrInvalid,
		},
		{
			name: "log level",
			env:  map[string]string{"LOG_LEVEL": "debug"},
			want: func(c *config.Config) { c.LogLevel = slog.LevelDebug },
		},
		{
			name:         "bad log level",
			env:          map[string]string{"LOG_LEVEL": "loud"},
			wantFieldErr: true,
		},
		{
			name: "custom upstream",
			env:  map[string]string{"ANTHROPIC_UPSTREAM": "http://gateway.internal:8080"},
			want: func(c *config.Config) { c.AnthropicUpstream = "http://gateway.internal:8080" },
		},
		{
			name: "zero partial interval with partial spans off",
			env: map[string]string{
				"PARTIAL_SPAN_INTERVAL": "0s",
				"FEATURE_PARTIAL_SPANS": "false",
			},
			want: func(c *config.Config) {
				c.PartialSpanInterval = 0
				c.Features.PartialSpans = false
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := config.Load(env(tt.env))

			switch {
			case tt.wantFieldErr:
				var fe *config.FieldError
				require.ErrorAs(t, err, &fe)
				assert.True(t, strings.HasPrefix(fe.Key, buildinfo.EnvPrefix()))
			case tt.wantErrIs != nil:
				require.ErrorIs(t, err, tt.wantErrIs)
				assert.NotContains(t, err.Error(), "s3cret", "errors must not echo credentials")
			default:
				require.NoError(t, err)
				want := config.Default()
				tt.want(&want)
				assert.Equal(t, want, got)
			}
		})
	}
}
