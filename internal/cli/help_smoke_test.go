package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestHelpWorksForAllCommands(t *testing.T) {
	t.Parallel()
	root, err := newHousehold(t).root()
	if err != nil {
		t.Fatalf("newRootCmd: %v", err)
	}

	paths := allCommandPaths(root)
	for _, path := range paths {
		t.Run(strings.Join(path, " "), func(t *testing.T) {
			// Use a fresh command tree per run to avoid cross-test state (flags, etc).
			t.Parallel()
			root, err := newHousehold(t).root()
			if err != nil {
				t.Fatalf("newRootCmd: %v", err)
			}

			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SilenceErrors = true

			root.SetArgs(append(path, "--help"))

			if err := root.ExecuteContext(t.Context()); err != nil {
				t.Fatalf("help failed for %v: %v\noutput:\n%s", path, err, out.String())
			}
			if got := out.String(); strings.TrimSpace(got) == "" {
				t.Fatalf("expected help output for %v", path)
			}
		})
	}
}

func allCommandPaths(root *cobra.Command) [][]string {
	// Return all command paths (excluding root) as argv slices (without --help).
	var out [][]string
	var walk func(cmd *cobra.Command, prefix []string)
	walk = func(cmd *cobra.Command, prefix []string) {
		for _, child := range cmd.Commands() {
			if child.Hidden {
				continue
			}
			p := append(append([]string{}, prefix...), child.Name())
			out = append(out, p)
			walk(child, p)
		}
	}
	walk(root, nil)
	return out
}
