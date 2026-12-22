package cli

import (
	"log/slog"
	"strings"
	"testing"
)

func TestEnableDebugLoggingEmitsDebug(t *testing.T) {
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := newHousehold(t)

	h.must(t, "--debug", "config", "path")
	slog.Debug("hello", "k", "v")
	out := h.stderr.String()
	if !strings.Contains(out, "hello") {
		t.Fatalf("expected debug output to contain message, got: %q", out)
	}
}
