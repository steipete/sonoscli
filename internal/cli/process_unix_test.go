//go:build !windows

package cli

import (
	"os/exec"
	"testing"
)

func TestDetachProcessStartsNewSession(t *testing.T) {
	t.Parallel()

	cmd := &exec.Cmd{}
	detachProcess(cmd)
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid {
		t.Fatal("detached process must start a new session")
	}
}
