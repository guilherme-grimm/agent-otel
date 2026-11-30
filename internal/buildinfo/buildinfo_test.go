package buildinfo_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/guilherme-grimm/agent-otel/internal/buildinfo"
)

func TestEnvPrefixFor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "dashed", in: "agent-otel", want: "AGENT_OTEL_"},
		{name: "single word", in: "tracehound", want: "TRACEHOUND_"},
		{name: "multiple dashes", in: "a-b-c", want: "A_B_C_"},
		{name: "already upper", in: "AO", want: "AO_"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, buildinfo.EnvPrefixFor(tt.in))
		})
	}
}

func TestEnvPrefixUsesName(t *testing.T) {
	t.Parallel()

	assert.Equal(t, buildinfo.EnvPrefixFor(buildinfo.Name), buildinfo.EnvPrefix())
}
