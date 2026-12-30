//go:build !windows

package shutdown

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// el programa que se cierra es este mismo binario, porque el SIGPIPE lo mataria
func TestMain(m *testing.M) {
	saved := os.Getenv("MSM_TEST_SAVED")
	if saved == "" {
		os.Exit(m.Run())
	}
	signals := Signals()
	fmt.Println("listo")
	select {
	case <-signals:
	case <-time.After(2 * time.Second):
		os.Exit(4)
	}
	fmt.Println("guardando")
	_ = os.WriteFile(saved, nil, 0600)
	os.Exit(0)
}

func hangUp(t *testing.T) (code int, saved bool) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "saved")
	command := exec.Command(os.Args[0])
	command.Env = append(os.Environ(), "MSM_TEST_SAVED="+path)
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(output).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	output.Close()
	if err := command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	_ = command.Wait()
	_, err = os.Stat(path)
	return command.ProcessState.ExitCode(), err == nil
}

func TestClosingTheTerminalStillSaves(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("los tests corren con SIGHUP ignorada")
	}
	if code, saved := hangUp(t); code != 0 || !saved {
		t.Errorf("salio con %d, guardado: %v", code, saved)
	}
}

func TestNohupKeepsRunning(t *testing.T) {
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	if code, saved := hangUp(t); code != 4 || saved {
		t.Errorf("con nohup no tiene que cerrarse: salio con %d, guardado: %v", code, saved)
	}
}
