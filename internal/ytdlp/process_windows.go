//go:build windows

package ytdlp

import "os/exec"

func cancelProcessGroup(*exec.Cmd) {}
