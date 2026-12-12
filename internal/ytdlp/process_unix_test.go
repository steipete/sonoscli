//go:build !windows

package ytdlp

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestDownloadCancelEndsChildProcesses(t *testing.T) {
	t.Parallel()

	pidFile := filepath.Join(t.TempDir(), "pid")
	path := writeFakeExecutable(t, "#!/bin/sh\nsleep 30 &\necho $! > '"+pidFile+".tmp'\nmv '"+pidFile+".tmp' '"+pidFile+"'\nwait\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := (Runner{Path: path}).Download(ctx, "https://example.com/live", "")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	var child int
	waitFor("the child to start", func() bool {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		child, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil
	})

	cancel()
	_ = cmd.Wait()
	waitFor("the child to end", func() bool { return syscall.Kill(child, 0) != nil })
}
