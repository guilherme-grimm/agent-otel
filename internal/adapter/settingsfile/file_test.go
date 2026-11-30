package settingsfile_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/guilherme-grimm/agent-otel/internal/adapter/settingsfile"
)

func TestReadMissingFileIsEmpty(t *testing.T) {
	t.Parallel()

	b, err := settingsfile.Read(filepath.Join(t.TempDir(), "nope.json"))

	require.NoError(t, err)
	assert.Nil(t, b)
}

func TestWriteAtomic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		existing *os.FileMode
		wantMode os.FileMode
	}{
		{name: "new file is private, parent dir created", wantMode: 0o600},
		{name: "existing permissions kept", existing: new(os.FileMode(0o640)), wantMode: 0o640},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), ".claude", "settings.json")
			if tt.existing != nil {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				require.NoError(t, os.WriteFile(path, []byte("{}"), *tt.existing))
				require.NoError(t, os.Chmod(path, *tt.existing))
			}

			require.NoError(t, settingsfile.WriteAtomic(path, []byte(`{"a":1}`)))

			got, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.JSONEq(t, `{"a":1}`, string(got))
			info, err := os.Stat(path)
			require.NoError(t, err)
			assert.Equal(t, tt.wantMode, info.Mode().Perm())
			leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".settings-*.tmp"))
			require.NoError(t, err)
			assert.Empty(t, leftovers, "temp file must not linger")
		})
	}
}

func TestBackup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		existing string
		wantPath bool
	}{
		{name: "nothing to back up", existing: ""},
		{name: "copies the current content", existing: `{"model":"opus"}`, wantPath: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "settings.json")
			if tt.existing != "" {
				require.NoError(t, os.WriteFile(path, []byte(tt.existing), 0o600))
			}

			dst, err := settingsfile.Backup(path, time.Unix(1_700_000_000, 0))

			require.NoError(t, err)
			if !tt.wantPath {
				assert.Empty(t, dst)
				return
			}
			assert.Equal(t, path+".agent-otel-1700000000.bak", dst)
			got, err := os.ReadFile(dst)
			require.NoError(t, err)
			assert.Equal(t, tt.existing, string(got))
		})
	}
}
