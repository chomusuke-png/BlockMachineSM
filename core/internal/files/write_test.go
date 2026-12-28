package files

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, ".msm-*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestWriteReplacesAndLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	for _, content := range []string{"primero, bastante mas largo", "segundo", ""} {
		if err := Write(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != content {
			t.Errorf("got %q %v", got, err)
		}
	}
	if found := leftovers(t, dir); len(found) != 0 {
		t.Errorf("quedaron %v", found)
	}
	if err := Write(filepath.Join(dir, "no-existe", "x"), nil); err == nil {
		t.Error("no deberia crear carpetas")
	}
}

func TestWriteRespectsAReadOnlyFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root puede escribir igual")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "server.properties")
	if err := os.WriteFile(path, []byte("intocable"), 0444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0644) })
	if err := Write(path, []byte("otra cosa")); err == nil {
		t.Error("deberia avisar")
	}
	if got, _ := os.ReadFile(path); string(got) != "intocable" {
		t.Errorf("got %q", got)
	}
}

func TestWriteKeepsTheModeAndFollowsLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("crear enlaces pide permisos, y no hay modos")
	}
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.json"), filepath.Join(dir, "config.json")
	if err := os.WriteFile(real, []byte("a"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := Write(link, []byte("b")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("deberia seguir siendo un enlace: %v %v", info, err)
	}
	if info, err = os.Stat(real); err != nil || info.Mode().Perm() != 0600 {
		t.Errorf("got %v %v", info, err)
	}
	if got, _ := os.ReadFile(real); string(got) != "b" {
		t.Errorf("got %q", got)
	}
}

const writerEnv = "MSM_TEST_WRITER"

// no es un test: es el programa que el de abajo mata mientras escribe
func TestWriterProcess(t *testing.T) {
	path := os.Getenv(writerEnv)
	if path == "" {
		return
	}
	for i := 0; ; i++ {
		_ = Write(path, []byte(whole(i)))
	}
}

func whole(i int) string { return "{" + strings.Repeat(fmt.Sprint(i%10), 300_000) + "}" }

func TestAKilledWriteNeverLeavesHalfAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(whole(0)), 0644); err != nil {
		t.Fatal(err)
	}
	for round := range 12 {
		command := exec.Command(os.Args[0], "-test.run=^TestWriterProcess$")
		command.Env = append(os.Environ(), writerEnv+"="+path)
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(60+round*13) * time.Millisecond)
		_ = command.Process.Kill()
		_ = command.Wait()

		got, err := os.ReadFile(path)
		if err != nil || len(got) != len(whole(0)) || string(got) != whole(int(got[1]-'0')) {
			t.Fatalf("vuelta %d: quedo a medias, %d bytes: %v", round, len(got), err)
		}
	}
}
