package web

import (
	"net/http"
	"strings"
	"testing"

	"minecraft-manager/internal/instance"
)

func TestTheFileLimitIsASetting(t *testing.T) {
	panel, _, c := setup(t)
	c.loginAsAdmin(panel)
	if _, view := c.do("GET", "/api/settings", nil); view["maxFileMB"] != 1024.0 {
		t.Errorf("got %v", view["maxFileMB"])
	}
	for _, wrong := range []int{0, 2049} {
		if _, body := c.do("PATCH", "/api/settings", map[string]any{"maxFileMB": wrong}); errorCode(body) != "settings.max_file_invalid" {
			t.Errorf("%d: got %v", wrong, body)
		}
	}
	if status, view := c.do("PATCH", "/api/settings", map[string]any{"maxFileMB": 1}); status != http.StatusOK || view["maxFileMB"] != 1.0 {
		t.Errorf("got %d %v", status, view)
	}

	c.do("POST", "/api/instances", map[string]any{"name": "mia"})
	upload := "/api/instances/mia/addons/mods"
	heavy := strings.Repeat("x", 1<<20+1)
	if status, body := c.upload(upload, "file", "pesado.jar", heavy); status != http.StatusRequestEntityTooLarge || errorCode(body) != "addon.too_large" {
		t.Errorf("got %d %v", status, body)
	}
	if status, body := c.upload(upload, "file", "justo.jar", heavy[1:]); status != http.StatusOK {
		t.Errorf("got %d %v", status, body)
	}
	if got := modFiles(instance.Dir("mia")); got != "justo.jar" {
		t.Errorf("got %s", got)
	}
}
