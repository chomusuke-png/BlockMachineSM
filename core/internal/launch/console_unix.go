//go:build !windows

package launch

import "os/exec"

func OwnConsole(*exec.Cmd) {}
