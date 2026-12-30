package shutdown

import (
	"os"
	"os/signal"
	"syscall"
)

// Signals avisa cuando hay que cerrar guardando los mundos
func Signals() chan os.Signal {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	// en Linux llega al cerrar la terminal. con nohup viene ignorada, justamente
	// para seguir corriendo, y escucharla la volveria a activar
	if !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(signals, syscall.SIGHUP)
	}
	// si la salida iba a otro programa que se cerro antes, como en "msm serve | tee",
	// el primer mensaje mataria a este sin terminar de guardar
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	return signals
}
