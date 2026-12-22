package cli

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
)

func TestNormalizeFormat(t *testing.T) {
	t.Parallel()
	for _, f := range []string{formatPlain, formatJSON, formatTSV} {
		got, err := normalizeFormat(f)
		if err != nil {
			t.Fatalf("normalizeFormat(%q): %v", f, err)
		}
		if got != f {
			t.Fatalf("normalizeFormat(%q): got %q", f, got)
		}
	}
	if _, err := normalizeFormat("nope"); err == nil {
		t.Fatalf("expected error")
	}
}

func TestWriteJSONLine(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	if err := writeJSONLine(cmd, map[string]any{"ok": true}); err != nil {
		t.Fatalf("writeJSONLine: %v", err)
	}
	if got := out.String(); got == "" || got[0] != '{' {
		t.Fatalf("json output: %q", got)
	}
}
