//go:build !windows

package launch

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestJavaDoesNotShareTheTerminal(t *testing.T) {
	cmd := exec.Command("sleep", "10")
	OwnConsole(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	group, err := syscall.Getpgid(cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if group != cmd.Process.Pid {
		t.Errorf("sigue en el grupo %d", group)
	}
}
