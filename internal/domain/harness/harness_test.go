package harness_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/guilherme-grimm/agent-otel/internal/domain/harness"
)

func TestValidName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want bool
	}{
		{name: "claude-code", in: "claude-code", want: true},
		{name: "digits", in: "pi2", want: true},
		{name: "empty", in: ""},
		{name: "path traversal", in: "../anthropic/v1/messages"},
		{name: "slash", in: "a/b"},
		{name: "upper case", in: "Codex"},
		{name: "too long", in: string(make([]byte, 65))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, harness.ValidName(tt.in))
		})
	}
}

func TestDetect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		hdr         http.Header
		wantName    string
		wantVersion string
	}{
		{
			name:        "claude code user agent",
			hdr:         http.Header{"User-Agent": {"claude-cli/2.1.332 (external, sdk-cli)"}},
			wantName:    harness.ClaudeCode,
			wantVersion: "2.1.332",
		},
		{
			name:     "claude code session header without user agent",
			hdr:      http.Header{"X-Claude-Code-Session-Id": {"s1"}},
			wantName: harness.ClaudeCode,
		},
		{
			name:     "claude code x-app header without user agent",
			hdr:      http.Header{"X-App": {"cli"}},
			wantName: harness.ClaudeCode,
		},
		{
			name:     "other x-app value",
			hdr:      http.Header{"X-App": {"web"}},
			wantName: harness.Unknown,
		},
		{
			name:     "bun default user agent",
			hdr:      http.Header{"User-Agent": {"Bun/1.4.6"}},
			wantName: harness.Unknown,
		},
		{
			name:     "no headers",
			hdr:      http.Header{},
			wantName: harness.Unknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			name, version := harness.Detect(tt.hdr)

			assert.Equal(t, tt.wantName, name)
			assert.Equal(t, tt.wantVersion, version)
		})
	}
}
