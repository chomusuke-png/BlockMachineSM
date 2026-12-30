//go:build !windows

package launch

import (
	"os/exec"
	"syscall"
)

// OwnConsole separa a Java de la terminal del programa. si no, el Ctrl+C o cerrar
// la terminal tambien le llegan a el, y se cierra por su cuenta antes del stop, lo
// que se toma como una caida
func OwnConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
