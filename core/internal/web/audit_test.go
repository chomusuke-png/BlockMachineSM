package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/supervisor"
)

func (c *client) audit(query string) []map[string]any {
	c.t.Helper()
	status, body := c.do("GET", "/api/audit"+query, nil)
	if status != http.StatusOK {
		c.t.Fatalf("got %d %v", status, body)
	}
	found := []map[string]any{}
	for _, each := range body["entries"].([]any) {
		found = append(found, each.(map[string]any))
	}
	return found
}

func TestEveryChangeIsAudited(t *testing.T) {
	locales := map[string]map[string]string{}
	for _, language := range []string{"es", "en"} {
		data, err := os.ReadFile("../../../web/src/locales/" + language + ".json")
		if err != nil {
			t.Fatal(err)
		}
		texts := map[string]string{}
		if err := json.Unmarshal(data, &texts); err != nil {
			t.Fatal(err)
		}
		locales[language] = texts
	}
	panel, _, _ := setup(t)
	// no cambian nada que le importe a otro, o se anotan solas
	quiet := []string{
		"POST /api/setup", "POST /api/login", "POST /api/logout", "PUT /api/me/appearance", "POST /api/me/two-factor",
		"POST /api/catalog/domain/check", "POST /api/instances/{name}/domain/check", "POST /api/instances/{name}/tabs/{integration}/open",
		"POST /api/modpacks/{source}/{project}/open", "POST /api/modpacks/upload", "POST /api/modpacks/{pack}/files",
	}
	actions := []string{"account.login", "account.logout", "account.setup", "user.password", "user.two_factor_off"}
	for action := range playerCommands {
		actions = append(actions, "player."+action)
	}
	for pattern, rule := range panel.rules {
		method, _, _ := strings.Cut(pattern, " ")
		if isMutation(method) && (rule.action == "") != slices.Contains(quiet, pattern) {
			t.Errorf("%s: tiene que quedar en el registro, o estar en la lista de las que no", pattern)
		}
		if rule.action != "" {
			actions = append(actions, rule.action)
		}
	}

	for language, texts := range locales {
		for _, action := range actions {
			kind, _, _ := strings.Cut(action, ".")
			for _, key := range []string{"audit.action." + action, "audit.kind." + kind} {
				if texts[key] == "" {
					t.Errorf("%s: falta %q", language, key)
				}
			}
		}
	}
}

func TestAuditSaysWhoDidWhat(t *testing.T) {
	panel, fake, c := setup(t)
	c.loginAsAdmin(panel)
	c.do("POST", "/api/instances", map[string]any{"name": "mia", "tunnel": "none"})
	fake.setState("mia", supervisor.StateRunning)
	ana := c.user("ana", map[string]any{"mia": c.role("Consola", permConsoleSend)})
	ana.do("POST", "/api/instances/mia/command", map[string]any{"command": "say hola"})
	ana.do("POST", "/api/instances/mia/stop", nil)
	c.do("PATCH", "/api/settings", map[string]any{"ngrokAuthToken": "muy-secreto"})
	c.do("PATCH", "/api/users/ana", map[string]any{"password": "otra-temporal", "admin": true})

	found := c.audit("")
	if got := found[0]; got["action"] != "user.update" || got["target"] != "ana" || fmt.Sprint(got["changes"]) != "[password admin]" || got["username"] != "admin" {
		t.Errorf("got %v", got)
	}
	if got := found[1]; got["action"] != "program.settings" || fmt.Sprint(got["changes"]) != "[ngrokToken]" {
		t.Errorf("got %v", got)
	}
	if got := found[2]; got["action"] != "server.stop" || got["username"] != "ana" || got["error"] != i18n.T("es", codeForbidden, nil) {
		t.Errorf("un intento sin permiso tambien se anota: %v", got)
	}
	if got := found[3]; got["action"] != "server.command" || got["detail"] != "say hola" || got["instance"] != "mia" || got["ip"] != "127.0.0.1" || got["error"] != nil {
		t.Errorf("got %v", got)
	}

	raw := databaseBytes(t, panel.auth.path)
	for _, secret := range []string{"muy-secreto", "otra-temporal", adminPassword} {
		if strings.Contains(raw, secret) {
			t.Errorf("%q no deberia quedar guardado", secret)
		}
	}
	if status, _ := ana.do("GET", "/api/audit", nil); status == http.StatusOK {
		t.Error("solo lo ven los administradores")
	}
}

func TestAuditOfLogins(t *testing.T) {
	panel, _, c := setup(t)
	c.loginAsAdmin(panel)
	other := c.another()
	other.login("ADMIN", "mala")
	other.login("mi-clave-en-otro-campo", "mala")

	failed := c.audit("?failed=1")
	if len(failed) != 2 || failed[0]["username"] != "" || failed[1]["username"] != "admin" || failed[1]["action"] != "account.login" {
		t.Errorf("got %v", failed)
	}
	if strings.Contains(databaseBytes(t, panel.auth.path), "mi-clave-en-otro-campo") {
		t.Error("lo escrito como usuario puede ser una contraseña")
	}
	if _, err := ResetPassword(panel.auth.path, "admin"); err != nil {
		t.Fatal(err)
	}
	found, err := panel.auth.audit.find(auditFilter{}, 1)
	if err != nil || found[0].Action != "user.password" || found[0].Target != "admin" || found[0].Username != "" || found[0].IP != "" {
		t.Errorf("lo hecho desde la consola: %+v %v", found, err)
	}
}

func TestAuditFiltersAndPages(t *testing.T) {
	panel, _, c := setup(t)
	c.loginAsAdmin(panel)
	for i := range auditPage + 5 {
		entry := auditEntry{Username: "ana", IP: "1.1.1.1", Action: "server.start", Instance: "uno"}
		if i%2 == 0 {
			entry.Action, entry.Instance = "file.edit", "dos"
		}
		panel.auth.audit.add(entry)
	}

	_, first := c.do("GET", "/api/audit?user=ana", nil)
	entries := first["entries"].([]any)
	if len(entries) != auditPage || first["more"] != true || fmt.Sprint(first["users"]) != "[admin ana]" || fmt.Sprint(first["instances"]) != "[dos uno]" {
		t.Fatalf("got %d %v %v %v", len(entries), first["more"], first["users"], first["instances"])
	}
	last := entries[auditPage-1].(map[string]any)["id"].(float64)
	if rest := c.audit(fmt.Sprintf("?user=ana&before=%.0f", last)); len(rest) != 5 {
		t.Errorf("got %d", len(rest))
	}
	if files := c.audit("?kind=file&instance=dos"); len(files) != 28 {
		t.Errorf("got %d", len(files))
	}
	if none := c.audit("?kind=file&instance=uno"); len(none) != 0 {
		t.Errorf("got %d", len(none))
	}
}

func TestAuditForgetsTheOldOnes(t *testing.T) {
	panel, _, _ := setup(t)
	log := panel.auth.audit
	log.add(auditEntry{Time: time.Now().Add(-auditKept - time.Hour), Username: "vieja", Action: "server.start"})
	log.add(auditEntry{Username: "nueva", Action: "server.start"})
	log.prune(time.Now())
	found, err := log.find(auditFilter{}, 10)
	if err != nil || len(found) != 1 || found[0].Username != "nueva" {
		t.Errorf("got %+v %v", found, err)
	}
}
