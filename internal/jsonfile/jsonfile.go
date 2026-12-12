// Package jsonfile stores small JSON documents that several processes may write.
package jsonfile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func Read(path string, value any) error {
	raw, err := os.ReadFile(path) //nolint:gosec // Callers supply the path to their local JSON store.
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, value); err != nil {
		return fmt.Errorf("parse %q: %w", path, err)
	}
	return nil
}

// Write replaces the file atomically and keeps it private to the user.
func Write(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %q: %w", path, err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".json-*") // created with mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()

	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
