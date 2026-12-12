package appconfig

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestFileStore_SaveLoad(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	s, err := NewFileStore(path)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}

	cfg := Config{DefaultRoom: " Office ", DefaultTimeout: "15000ms", Format: "JSON"}
	if err := s.Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	got, err := s.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.DefaultRoom != "Office" {
		t.Fatalf("defaultRoom: %q", got.DefaultRoom)
	}
	if got.Format != "json" {
		t.Fatalf("format: %q", got.Format)
	}
	if got.DefaultTimeout != "15s" {
		t.Fatalf("defaultTimeout: %q", got.DefaultTimeout)
	}

	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected perms 0600, got %o", fi.Mode().Perm())
	}
}

func TestFileStoreSaveIgnoresFixedTempPath(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.Mkdir(path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Config{DefaultRoom: "Office"}); err != nil {
		t.Fatalf("save with an occupied former temp path: %v", err)
	}
}

func TestFileStoreConcurrentSaves(t *testing.T) {
	t.Parallel()

	s, err := NewFileStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var writers sync.WaitGroup
	for _, room := range []string{"Office", "Kitchen", "Hall"} {
		writers.Go(func() {
			for range 10 {
				if err := s.Save(Config{DefaultRoom: room}); err != nil {
					t.Errorf("save %q: %v", room, err)
				}
			}
		})
	}
	writers.Wait()
	cfg, err := s.Load()
	if err != nil || (cfg.DefaultRoom != "Office" && cfg.DefaultRoom != "Kitchen" && cfg.DefaultRoom != "Hall") {
		t.Fatalf("load after concurrent saves = %+v, %v", cfg, err)
	}
}

func TestFileStoreSaveCleansUpAfterFailedRename(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := NewFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Config{}); err == nil {
		t.Fatal("save over a directory succeeded")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() || entries[0].Name() != "config.json" {
		t.Fatalf("directory after failed save = %v, %v", entries, err)
	}
}

func TestConfigNormalize_InvalidDefaultTimeout(t *testing.T) {
	t.Parallel()

	for _, value := range []string{"nope", "0s", "-1s"} {
		cfg := Config{DefaultTimeout: value}
		got := cfg.Normalize()
		if got.DefaultTimeout != "" {
			t.Fatalf("DefaultTimeout for %q = %q, want empty", value, got.DefaultTimeout)
		}
	}
}

func TestConfigNormalize_InvalidFormat(t *testing.T) {
	t.Parallel()

	cfg := Config{Format: "nope"}
	got := cfg.Normalize()
	if got.Format != "plain" {
		t.Fatalf("expected plain fallback, got %q", got.Format)
	}
}
