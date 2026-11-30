package harness_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/guilherme-grimm/agent-otel/internal/domain/harness"
)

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
