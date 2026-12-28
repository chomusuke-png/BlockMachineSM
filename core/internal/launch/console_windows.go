package launch

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// OwnConsole separa a Java de la consola del programa. al cerrar esa ventana
// Windows mata a los 5 segundos a todo lo que la usa, y un mundo grande tarda mas
// en guardarse: asi Java recibe el stop y termina aunque el programa ya no este
func OwnConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}
