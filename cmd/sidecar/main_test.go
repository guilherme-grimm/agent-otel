// Internal test package on purpose: package main cannot be imported, so a
// black-box main_test package has no way to reach run(). Only the CLI
// dispatch is tested here; all real logic lives in importable internal/
// packages with external _test suites.
package main

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func noEnv(string) (string, bool) { return "", false }

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "no args", args: nil, wantCode: 2, wantStderr: "usage"},
		{name: "unknown command", args: []string{"nope"}, wantCode: 2, wantStderr: "usage"},
		{name: "version", args: []string{"version"}, wantCode: 0, wantStdout: "dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			code := run(tt.args, noEnv, &stdout, &stderr)

			assert.Equal(t, tt.wantCode, code)
			assert.Contains(t, stdout.String(), tt.wantStdout)
			assert.Contains(t, stderr.String(), tt.wantStderr)
		})
	}
}
