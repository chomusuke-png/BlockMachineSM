package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func openAuth(t *testing.T, path string) *auth {
	t.Helper()
	a, err := newAuth(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.close() })
	return a
}

func databaseBytes(t *testing.T, path string) string {
	t.Helper()
	var all strings.Builder
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil && !missing(err) {
			t.Fatal(err)
		}
		all.Write(data)
	}
	return all.String()
}

// los archivos como los dejaba la 3.2.0
func writeOldFiles(t *testing.T, dir, token string) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users := `{
    "roles": [
        {"id": "aaa", "name": "Moderador", "permissions": ["stats.view", "console.read"]},
        {"id": "bbb", "name": "Encargado", "permissions": ["server.start"]}
    ],
    "users": [
        {"username": "Zumito", "password_hash": "` + string(hash) + `", "epoch": "e1", "admin": true,
         "appearance": {"msm.theme": "\"nether\""}, "totp_secret": "JBSWY3DPEHPK3PXP", "recovery_codes": ["h1", "h2"]},
        {"username": "ana", "password_hash": "` + string(hash) + `", "epoch": "e2", "must_change": true,
         "instances": {"uno": "aaa", "dos": "bbb", "tres": "borrado"}},
        {"username": "ANA", "password_hash": "otra", "epoch": "e3", "admin": true}
    ]
}`
	sessions, _ := json.Marshal(map[string]session{
		hashToken(token): {Username: "Zumito", Epoch: "e1", Expires: time.Now().Add(time.Hour), Device: "Firefox", IP: "10.0.0.1"},
	})
	for name, content := range map[string]string{oldUsersFile: users, oldSessionsFile: string(sessions)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestImportsTheOldFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "panel.db")
	writeOldFiles(t, dir, "galleta")

	check := func(a *auth) {
		t.Helper()
		if len(a.data.Roles) != 2 || len(a.data.Users) != 2 || a.SetupToken() != "" {
			t.Fatalf("got %d roles, %d usuarios", len(a.data.Roles), len(a.data.Users))
		}
		if got := *a.data.Roles[0]; got.ID != "aaa" || got.Name != "Moderador" || !slices.Equal(got.Permissions, []permission{permStats, permConsoleRead}) {
			t.Errorf("got %+v", got)
		}
		owner, ana := a.data.Users[0], a.data.Users[1]
		if owner.Username != "Zumito" || !owner.Admin || owner.TOTPSecret != "JBSWY3DPEHPK3PXP" || !slices.Equal(owner.RecoveryCodes, []string{"h1", "h2"}) || owner.Appearance["msm.theme"] != `"nether"` {
			t.Errorf("got %+v", owner)
		}
		// de los repetidos valia el primero, y un rol borrado no daba acceso
		if ana.Username != "ana" || ana.Admin || !ana.MustChange || ana.Appearance != nil || !reflect.DeepEqual(ana.Instances, map[string]string{"uno": "aaa", "dos": "bbb"}) {
			t.Errorf("got %+v", ana)
		}
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "galleta"})
		if id, ok := a.sessionFor(r); !ok || id.username != "Zumito" {
			t.Errorf("la sesion abierta deberia seguir: %+v %v", id, ok)
		}
	}

	first := openAuth(t, path)
	check(first)
	// si esta version no llega a abrir, la anterior sigue con sus archivos
	if _, err := os.Stat(filepath.Join(dir, oldUsersFile)); err != nil {
		t.Fatal(err)
	}
	first.close()

	second := openAuth(t, path)
	check(second)
	if err := second.retireFiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, oldUsersFile+".bak")); err != nil {
		t.Error(err)
	}
	for _, name := range []string{oldUsersFile, oldSessionsFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !missing(err) {
			t.Errorf("%s deberia haberse ido: %v", name, err)
		}
	}
	second.close()

	// uno que aparezca despues no pisa las cuentas
	if err := os.WriteFile(filepath.Join(dir, oldUsersFile), []byte(`{"users":[{"username":"otro","password_hash":"x","admin":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	check(openAuth(t, path))
}

func TestResetPasswordBeforeOpeningTheNewVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "panel.db")
	writeOldFiles(t, dir, "galleta")

	password, err := ResetPassword(path, "ana")
	if err != nil {
		t.Fatal(err)
	}
	a := openAuth(t, path)
	if _, _, err := a.login(httptest.NewRequest("POST", "/", nil), loginRequest{Username: "ana", Password: password}); err != nil {
		t.Errorf("el archivo no deberia volver a mandar: %v", err)
	}
}

func TestABrokenOldFileIsNotLost(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, oldUsersFile)
	if err := os.WriteFile(broken, []byte("{roto"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newAuth(filepath.Join(dir, "panel.db")); err == nil {
		t.Fatal("deberia avisar, y no abrir un panel sin cuentas")
	}
	if data, _ := os.ReadFile(broken); string(data) != "{roto" {
		t.Errorf("got %q", data)
	}
}

func TestAFailedChangeKeepsEverything(t *testing.T) {
	a := openAuth(t, filepath.Join(t.TempDir(), "panel.db"))
	if err := a.setup(a.SetupToken(), "admin", adminPassword); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	err := a.change(func(next *accounts) error {
		// el rol no existe: la base lo rechaza despues de escribir el usuario
		next.Users = append(next.Users, &user{Username: "ana", Instances: map[string]string{"uno": "nada"}})
		return nil
	})
	a.mu.Unlock()
	if err == nil || len(a.data.Users) != 1 {
		t.Fatalf("got %v con %d usuarios", err, len(a.data.Users))
	}
	if again := openAuth(t, a.path); len(again.data.Users) != 1 {
		t.Errorf("quedo a medias: %d usuarios", len(again.data.Users))
	}
}

func TestDatabaseOpensInOddFolders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "raro #1 100% ñ&b=c")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "panel.db")
	a := openAuth(t, path)
	if err := a.setup(a.SetupToken(), "admin", adminPassword); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Errorf("no quedo en su carpeta: %v", err)
	}
}
