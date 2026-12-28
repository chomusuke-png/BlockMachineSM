package web

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/supervisor"
)

func TestEventsSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	first := openAuth(t, path)
	log := newEventLog(first.db)
	log.add(supervisor.Event{Time: time.Now().Add(-eventsKept - time.Hour), Instance: "uno", Code: supervisor.CodeRunning})
	log.add(supervisor.Event{Time: time.Now(), Instance: "uno", Code: supervisor.CodeCrashed, Params: i18n.Params{"exitCode": 4294967295}})
	log.add(supervisor.Event{Time: time.Now(), Instance: "otro", Code: supervisor.CodeStopped})
	log.add(supervisor.Event{Time: time.Now(), Instance: "uno", Code: supervisor.CodeTunnelFailed, Params: i18n.Params{"provider": "ngrok", "error": errors.New("sin internet")}})
	log.add(supervisor.Event{Time: time.Now(), Instance: "uno", Code: supervisor.CodeStopping, By: "ana"})
	first.close()

	found, err := newEventLog(openAuth(t, path).db).find("uno", 0, 10)
	if err != nil || len(found) != 3 {
		t.Fatalf("got %+v %v", found, err)
	}
	for i, want := range []string{"ana detuvo el servidor", "sin internet", "4294967295"} {
		if message := found[i].Message("es"); !strings.Contains(message, want) {
			t.Errorf("got %q, want %q", message, want)
		}
	}
}

func TestEventsHaveALimitPerServer(t *testing.T) {
	panel, _, _ := setup(t)
	for _, name := range []string{"mucho", "poco"} {
		if _, err := panel.auth.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO events (time, instance, code, params, username) SELECT ?, ?, 'server.running', '{}', '' FROM n`,
			map[string]int{"mucho": eventsMax + 100, "poco": 10}[name], millis(time.Now()), name); err != nil {
			t.Fatal(err)
		}
	}
	panel.events.prune("mucho", time.Now())
	for name, want := range map[string]int{"mucho": eventsMax, "poco": 10} {
		if found, err := panel.events.find(name, 0, 2*eventsMax); err != nil || len(found) != want {
			t.Errorf("%s: got %d %v", name, len(found), err)
		}
	}
}

func TestEventsPagesAndNewServers(t *testing.T) {
	panel, fake, c := setup(t)
	c.loginAsAdmin(panel)
	c.do("POST", "/api/instances", map[string]any{"name": "mia", "tunnel": "none"})
	for i := range eventsPage + 3 {
		panel.events.add(supervisor.Event{Time: time.Now(), Instance: "mia", Code: supervisor.CodePlayerJoined, Params: i18n.Params{"player": fmt.Sprint("p", i)}})
	}
	_, body := c.do("GET", "/api/instances/mia/events", nil)
	first := body["events"].([]any)
	newest, last := first[0].(map[string]any), first[eventsPage-1].(map[string]any)
	if len(first) != eventsPage || body["more"] != true || newest["message"] != "p52 entró al servidor." {
		t.Fatalf("got %d %v %v", len(first), body["more"], newest)
	}
	_, body = c.do("GET", fmt.Sprintf("/api/instances/mia/events?before=%.0f", last["id"]), nil)
	if rest := body["events"].([]any); len(rest) != 3 || body["more"] != false {
		t.Errorf("got %v", body)
	}

	c.do("POST", "/api/instances/mia/start", nil)
	c.do("POST", "/api/instances/mia/command", map[string]any{"command": "/stop"})
	if fake.startedBy != "admin" || fake.stoppedBy != "admin" {
		t.Errorf("got %q %q", fake.startedBy, fake.stoppedBy)
	}

	if status, body := c.do("DELETE", "/api/instances/mia", map[string]any{"confirm": "mia"}); status != http.StatusNoContent {
		t.Fatalf("got %d %v", status, body)
	}
	c.do("POST", "/api/instances", map[string]any{"name": "mia", "tunnel": "none"})
	if _, body := c.do("GET", "/api/instances/mia/events", nil); len(body["events"].([]any)) != 0 {
		t.Errorf("no deberia heredar la actividad: %v", body)
	}
}
