// Package settingsfile reads and safely rewrites a settings file.
package settingsfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const _newFileMode fs.FileMode = 0o600

// Read returns the file's content, or nil when it does not exist.
func Read(path string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read settings: %w", err)
	}
	return b, nil
}

// Backup copies an existing file next to itself and returns the copy's
// path, or "" when there was nothing to back up. It never overwrites an
// earlier backup.
func Backup(path string, now time.Time) (string, error) {
	b, err := Read(path)
	if err != nil || b == nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat settings: %w", err)
	}
	base := path + ".agent-otel-" + strconv.FormatInt(now.UnixNano(), 10)
	f, dst, err := createUnique(base, ".bak", info.Mode().Perm())
	if err != nil {
		return "", err
	}
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("write backup: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("close backup: %w", err)
	}
	return dst, nil
}

// _maxBackupSuffix bounds the search for a free backup name.
const _maxBackupSuffix = 100

// createUnique creates base+ext, or base.N+ext for the first free N.
func createUnique(base, ext string, mode fs.FileMode) (*os.File, string, error) {
	for i := range _maxBackupSuffix {
		name := base + ext
		if i > 0 {
			name = base + "." + strconv.Itoa(i) + ext
		}
		// The path is the user's own settings file, chosen via --scope.
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) //nolint:gosec // see above
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return nil, "", fmt.Errorf("create backup: %w", err)
		}
		return f, name, nil
	}
	return nil, "", fmt.Errorf("create backup: no free name for %s", base+ext)
}

// WriteAtomic replaces path with data through a temporary file and a
// rename, keeping an existing file's permissions. A crash never leaves a
// half-written settings file. A symlinked path (dotfiles) is followed: the
// target is replaced and the link stays.
func WriteAtomic(path string, data []byte) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	mode := _newFileMode
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create settings dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp settings: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp settings: %w", err)
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp settings: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp settings: %w", err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("replace settings: %w", err)
	}
	return nil
}
