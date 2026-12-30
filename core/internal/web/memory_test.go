package web

import (
	"net/http"
	"testing"

	"minecraft-manager/internal/instance"
)

func TestStartingWithLittleMemoryAsksFirst(t *testing.T) {
	panel, _, c := setup(t)
	c.loginAsAdmin(panel)
	c.do("POST", "/api/instances", map[string]any{"name": "mia", "ramGB": 6})
	panel.ops.machineMemory = func() (uint64, uint64, error) { return 11 << 30, 16 << 30, nil }

	status, body := c.do("POST", "/api/instances/mia/start", nil)
	if status != http.StatusConflict || errorCode(body) != codeMemoryLow {
		t.Fatalf("got %d %v", status, body)
	}
	if status, body := c.do("POST", "/api/instances/mia/start", map[string]any{"ignoreLowMemory": true}); status != http.StatusAccepted {
		t.Errorf("got %d %v", status, body)
	}
	if status, body := c.do("POST", "/api/instances/nada/start", nil); errorCode(body) == codeMemoryLow {
		t.Errorf("got %d %v", status, body)
	}
}

func TestInitialRAMIsSaved(t *testing.T) {
	panel, _, c := setup(t)
	c.loginAsAdmin(panel)
	c.do("POST", "/api/instances", map[string]any{"name": "mia", "ramGB": 8})
	if status, view := c.do("PATCH", "/api/instances/mia/settings", map[string]any{"minRamGB": 2}); status != http.StatusOK || view["minRamGB"].(float64) != 2 {
		t.Errorf("got %d %v", status, view)
	}
	for _, wrong := range []int{-1, 9} {
		if status, _ := c.do("PATCH", "/api/instances/mia/settings", map[string]any{"minRamGB": wrong}); status < 400 {
			t.Errorf("%d: got %d", wrong, status)
		}
	}
	if _, view := c.do("POST", "/api/instances", map[string]any{"name": "nueva", "ramGB": 6, "minRamGB": 1}); view["minRamGB"] != 1.0 {
		t.Errorf("got %v", view)
	}
	if _, body := c.do("POST", "/api/instances", map[string]any{"name": "mal", "ramGB": 6, "minRamGB": 7}); errorCode(body) != "settings.min_ram_invalid" {
		t.Errorf("got %v", body)
	}
	if status, view := c.do("PATCH", "/api/settings", map[string]any{"minRamGB": 3}); status != http.StatusOK || view["minRamGB"] != 3.0 {
		t.Errorf("got %d %v", status, view)
	}
	if _, body := c.do("PATCH", "/api/settings", map[string]any{"ramGB": 4, "minRamGB": 5}); errorCode(body) != "settings.min_ram_invalid" || panel.store.Get().MinRAMGB != 3 {
		t.Errorf("got %v", body)
	}
	if meta, err := instance.LoadMeta(instance.Dir("mia")); err != nil || meta.MinRAMGB != 2 || meta.RAMGB != 8 {
		t.Errorf("got %+v %v", meta, err)
	}
}
