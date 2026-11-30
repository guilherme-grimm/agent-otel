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
// path, or "" when there was nothing to back up.
func Backup(path string, now time.Time) (string, error) {
	b, err := Read(path)
	if err != nil || b == nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat settings: %w", err)
	}
	dst := path + ".agent-otel-" + strconv.FormatInt(now.Unix(), 10) + ".bak"
	if err := os.WriteFile(dst, b, info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("write backup: %w", err)
	}
	return dst, nil
}

// WriteAtomic replaces path with data through a temporary file and a
// rename, keeping an existing file's permissions. A crash never leaves a
// half-written settings file.
func WriteAtomic(path string, data []byte) error {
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
