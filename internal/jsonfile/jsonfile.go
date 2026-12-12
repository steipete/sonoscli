package jsonfile

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Read decodes one JSON file. A zero limit allows any file size.
func Read(path string, value any, limit int64) error {
	f, err := os.Open(path) //nolint:gosec // Callers supply the path to their local JSON store.
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	var reader io.Reader = f
	if limit > 0 {
		reader = io.LimitReader(f, limit+1)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		return err
	}
	if limit > 0 && int64(len(raw)) > limit {
		return fmt.Errorf("read %q: JSON file exceeds %d bytes", path, limit)
	}
	if err := json.Unmarshal(raw, value); err != nil {
		return fmt.Errorf("parse %q: %w", path, err)
	}
	return nil
}

// Write atomically replaces a JSON file. An empty indent writes compact JSON.
func Write(path string, value any, indent string) error {
	var raw []byte
	var err error
	if indent == "" {
		raw, err = json.Marshal(value)
	} else {
		raw, err = json.MarshalIndent(value, "", indent)
	}
	if err != nil {
		return fmt.Errorf("encode %q: %w", path, err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".json-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()

	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
