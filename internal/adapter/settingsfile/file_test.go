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

func TestWriteAtomicKeepsSymlinks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "claude-settings.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o700))
	require.NoError(t, os.WriteFile(target, []byte("{}"), 0o600))
	link := filepath.Join(dir, "settings.json")
	require.NoError(t, os.Symlink(target, link))

	require.NoError(t, settingsfile.WriteAtomic(link, []byte(`{"a":1}`)))

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link must survive")
	got, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.JSONEq(t, `{"a":1}`, string(got), "the target carries the new content")
}

func TestBackupNeverOverwritesAnEarlierOne(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "settings.json")
	require.NoError(t, os.WriteFile(path, []byte("v1"), 0o600))
	at := time.Unix(1_700_000_000, 0)
	first, err := settingsfile.Backup(path, at)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(path, []byte("v2"), 0o600))
	second, err := settingsfile.Backup(path, at)

	require.NoError(t, err)
	assert.NotEqual(t, first, second, "a colliding name gets a suffix, never clobbers")
	got, err := os.ReadFile(first)
	require.NoError(t, err)
	assert.Equal(t, "v1", string(got))
	got, err = os.ReadFile(second)
	require.NoError(t, err)
	assert.Equal(t, "v2", string(got))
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
			assert.Equal(t, path+".agent-otel-1700000000000000000.bak", dst)
			got, err := os.ReadFile(dst)
			require.NoError(t, err)
			assert.Equal(t, tt.existing, string(got))
		})
	}
}
