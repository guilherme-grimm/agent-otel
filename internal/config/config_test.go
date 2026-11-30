package config_test

import (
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
			default:
				require.NoError(t, err)
				want := config.Default()
				tt.want(&want)
				assert.Equal(t, want, got)
			}
		})
	}
}
