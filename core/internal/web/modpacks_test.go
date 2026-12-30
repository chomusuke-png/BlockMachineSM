package web

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"minecraft-manager/internal/instance"
	"minecraft-manager/internal/modpack"
	"minecraft-manager/internal/modsites"
)

func packZip(files map[string]string) string {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	for name, content := range files {
		entry, _ := writer.Create(name)
		entry.Write([]byte(content))
	}
	writer.Close()
	return data.String()
}

func mrpack(name string) string {
	sum := sha512.Sum512([]byte("mod"))
	index, _ := json.Marshal(map[string]any{
		"name": name, "versionId": "1.0", "dependencies": map[string]string{"minecraft": "1.21.1", "fabric-loader": "0.16.9"},
		"files": []any{
			map[string]any{"path": "mods/uno.jar", "fileSize": 3, "hashes": map[string]string{"sha512": hex.EncodeToString(sum[:])}, "downloads": []string{"https://cdn.modrinth.com/data/A/versions/B/uno.jar"}, "env": map[string]string{"server": "required"}},
			map[string]any{"path": "mods/dos.jar", "fileSize": 3, "hashes": map[string]string{"sha512": hex.EncodeToString(sum[:])}, "downloads": []string{"https://cdn.modrinth.com/data/A/versions/B/dos.jar"}, "env": map[string]string{"server": "optional"}},
		},
	})
	return packZip(map[string]string{
		"modrinth.index.json":         string(index),
		"overrides/server.properties": "motd=\\u00a7aHola\ndifficulty=hard\nmax-players=8\nallow-flight=true\nenable-rcon=true\nrcon.password=x\nserver-port=1\nonline-mode=false\nlevel-type=terreno\\:raro\n",
		"overrides/config/a.toml":     "a",
	})
}

func TestAModpackIsImported(t *testing.T) {
	panel, _, c := setup(t)
	c.loginAsAdmin(panel)
	pack := mrpack("Valle")
	sum := sha512.Sum512([]byte(pack))
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version := func(id, kind string) map[string]any {
			return map[string]any{"id": id, "version_number": id, "version_type": kind, "game_versions": []string{"1.21.1"}, "files": []any{
				map[string]any{"primary": true, "filename": "valle.mrpack", "size": len(pack), "url": "http://" + r.Host + "/cdn/valle", "hashes": map[string]any{"sha512": hex.EncodeToString(sum[:])}},
			}}
		}
		switch r.URL.Path {
		case "/search":
			if facets := r.URL.Query().Get("facets"); !strings.Contains(facets, "project_type:modpack") || !strings.Contains(facets, "server_side!=unsupported") {
				t.Errorf("got %s", facets)
			}
			reply(w, map[string]any{"total_hits": 2, "hits": []any{map[string]any{"project_id": "cliente", "server_side": "unsupported"}, map[string]any{"project_id": "valle", "title": "Valle", "categories": []string{"adventure", "fabric"}, "versions": []string{"1.20.1", "1.21.1"}}}})
		case "/project/valle/version":
			reply(w, []any{version("beta", "beta"), version("buena", "release")})
		case "/cdn/valle":
			w.Write([]byte(pack))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer site.Close()
	modrinth := modsites.NewModrinth()
	modrinth.API, modrinth.CDN = site.URL, site.URL+"/cdn/"
	panel.modSites[siteModrinth] = modrinth

	_, body := c.do("GET", "/api/modpacks/search?source=modrinth", nil)
	hit := body["hits"].([]any)[0].(map[string]any)
	if hit["loaders"].([]any)[0] != "fabric" || hit["mcVersion"] != "1.21.1" {
		t.Errorf("got %v", hit)
	}
	status, opened := c.do("POST", "/api/modpacks/modrinth/valle/open", nil)
	if status != http.StatusOK || opened["name"] != "Valle" || opened["mods"].(float64) != 1 || opened["optional"].(float64) != 1 || opened["loader"] != "fabric" {
		t.Fatalf("got %d %v", status, opened)
	}
	proposed := opened["properties"].(map[string]any)
	if proposed["motd"] != "§aHola" || proposed["difficulty"] != "hard" || proposed["maxPlayers"].(float64) != 8 || proposed["worldType"] != nil {
		t.Errorf("got %v", proposed)
	}

	c.do("POST", "/api/instances", map[string]any{"name": "mia"})
	dir := instance.Dir("mia")
	online := false
	panel.packFetch = func(_ modpack.File, destination string) error {
		if !online {
			return errors.New("sin internet")
		}
		return os.WriteFile(destination, []byte("mod"), 0644)
	}
	world := defaultProperties("", "mia")
	world.Port = 25570
	install := map[string]any{"modpack": opened["id"], "modpackOptional": true, "properties": world, "acceptEula": true}
	_, job := c.do("POST", "/api/instances/mia/install", install)
	job = waitJob(t, c, job["id"].(string), "failed")
	if job["error"].(map[string]any)["code"] != modpack.CodeDownload {
		t.Errorf("got %v", job)
	}
	_, view := c.do("GET", "/api/instances/mia", nil)
	if view["installed"] != false || view["modpackPending"] != true || view["modpack"].(map[string]any)["name"] != "Valle" {
		t.Errorf("deberia poder seguirse: %v", view)
	}
	if _, defaults := c.do("GET", "/api/instances/mia/properties/defaults", nil); defaults["maxPlayers"].(float64) != 8 {
		t.Errorf("got %v", defaults)
	}

	c.do("POST", "/api/instances", map[string]any{"name": "arrepentida"})
	_, opened = c.do("POST", "/api/modpacks/modrinth/valle/open", nil)
	_, job = c.do("POST", "/api/instances/arrepentida/install", map[string]any{"modpack": opened["id"]})
	waitJob(t, c, job["id"].(string), "failed")
	if status, view := c.do("DELETE", "/api/instances/arrepentida/modpack", nil); status != http.StatusOK || view["modpackPending"] != false || view["modpack"] != nil {
		t.Errorf("got %d %v", status, view)
	}

	// sin decir el pack sigue con el que quedo, aunque el panel se haya reiniciado
	panel.packs.clear()
	online = true
	delete(install, "modpack")
	_, job = c.do("POST", "/api/instances/mia/install", install)
	waitJob(t, c, job["id"].(string), "succeeded")
	if got := modFiles(dir); got != "dos.jar uno.jar" {
		t.Errorf("got %s", got)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "server.properties"))
	written := string(data)
	for _, want := range []string{"allow-flight=true", "server-port=25570", "online-mode=true", `level-type=terreno\:raro`} {
		if !strings.Contains(written, want) {
			t.Errorf("falta %s en %s", want, written)
		}
	}
	if strings.Contains(written, "rcon") {
		t.Errorf("un pack no puede abrir la consola remota: %s", written)
	}
	meta, _ := instance.LoadMeta(dir)
	if meta.Modpack == nil || meta.Modpack.Project != "valle" || meta.Modpack.File != "buena" {
		t.Errorf("got %+v", meta.Modpack)
	}
	if fileExists(filepath.Join(dir, "msm_modpack")) {
		t.Error("lo preparado deberia borrarse al terminar")
	}

	meta.LoaderType = "fabric"
	instance.SaveMeta(dir, *meta)
	_, opened = c.do("POST", "/api/modpacks/modrinth/valle/open?version=", nil)
	if status, body := c.do("POST", "/api/instances/mia/install", map[string]any{"modpack": opened["id"]}); errorCode(body) != codePackInstalled {
		t.Errorf("got %d %v", status, body)
	}
	if _, body := c.do("DELETE", "/api/instances/mia/modpack", nil); errorCode(body) != codePackInstalled {
		t.Errorf("got %v", body)
	}
	c.do("POST", "/api/instances", map[string]any{"name": "otra"})
	if status, body := c.do("POST", "/api/instances/otra/install", map[string]any{"modpack": "nada"}); status != http.StatusNotFound || errorCode(body) != codePackExpired {
		t.Errorf("got %d %v", status, body)
	}
}

func TestACurseForgeZipIsUploaded(t *testing.T) {
	panel, _, c := setup(t)
	c.loginAsAdmin(panel)
	content := packZip(map[string]string{"manifest.json": `{"manifestType":"minecraftModpack","name":"Reinos","version":"3","overrides":"overrides",
		"minecraft":{"version":"1.20.1","modLoaders":[{"id":"forge-47.2.0","primary":true}]},
		"files":[{"projectID":1,"fileID":11},{"projectID":2,"fileID":22},{"projectID":3,"fileID":33},{"projectID":4,"fileID":44}]}`})

	if status, body := c.upload("/api/modpacks/upload", "file", "nada.zip", "no es un zip"); errorCode(body) != modpack.CodeNotAPack {
		t.Errorf("got %d %v", status, body)
	}
	if status, body := c.upload("/api/modpacks/upload", "file", "reinos.zip", content); status != http.StatusConflict || errorCode(body) != codePackKey {
		t.Errorf("got %d %v", status, body)
	}

	hash := func(text string) string {
		sum := sha1.Sum([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cdn/") {
			w.Write([]byte(filepath.Base(r.URL.Path)))
			return
		}
		if r.Header.Get("X-Api-Key") != "clave" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		file := func(id, mod int, name string, address any, tags ...string) map[string]any {
			return map[string]any{"id": id, "modId": mod, "fileName": name, "fileLength": 5, "downloadUrl": address, "gameVersions": tags, "hashes": []any{map[string]any{"algo": 1, "value": hash(name)}}}
		}
		cdn := "http://" + r.Host + "/cdn/"
		switch r.Method + " " + r.URL.Path {
		case "POST /mods/files":
			reply(w, map[string]any{"data": []any{
				file(11, 1, "uno.jar", cdn+"uno.jar", "1.20.1", "Forge"), file(22, 2, "bloqueado.jar", nil, "1.20.1"),
				file(33, 3, "visual.jar", cdn+"visual.jar", "Client"), file(44, 4, "texturas.zip", cdn+"texturas.zip"),
			}})
		case "POST /mods":
			reply(w, map[string]any{"data": []any{
				map[string]any{"id": 1, "classId": 6, "name": "Uno"}, map[string]any{"id": 2, "classId": 6, "name": "Bloqueado", "links": map[string]any{"websiteUrl": "https://www.curseforge.com/minecraft/mc-mods/bloqueado"}},
				map[string]any{"id": 3, "classId": 6, "name": "Visual"}, map[string]any{"id": 4, "classId": 12, "name": "Texturas"},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer site.Close()
	curse := modsites.NewCurseForge(panel.curseForgeKey)
	curse.API, curse.CDN = site.URL, []string{site.URL + "/cdn/"}
	panel.modSites[siteCurseForge] = curse
	modrinth := modsites.NewModrinth()
	modrinth.API = site.URL
	panel.modSites[siteModrinth] = modrinth

	setCurseForgeKey(panel, "vieja")
	if _, body := c.upload("/api/modpacks/upload", "file", "reinos.zip", content); errorCode(body) != codePackKey {
		t.Errorf("got %v", body)
	}
	setCurseForgeKey(panel, "clave")
	status, opened := c.upload("/api/modpacks/upload", "file", "reinos.zip", content)
	if status != http.StatusOK || opened["loader"] != "forge" || opened["mods"].(float64) != 2 || opened["clientOnly"].(float64) != 2 {
		t.Fatalf("got %d %v", status, opened)
	}
	manual := opened["manual"].([]any)[0].(map[string]any)
	if manual["name"] != "bloqueado.jar" || manual["ready"] != false || manual["url"] != "https://www.curseforge.com/minecraft/mc-mods/bloqueado/files/22" {
		t.Errorf("got %v", manual)
	}
	files := "/api/modpacks/" + opened["id"].(string) + "/files"
	if _, body := c.upload(files, "file", "otro.jar", "otro"); errorCode(body) != modpack.CodeNotExpected {
		t.Errorf("got %v", body)
	}

	c.do("POST", "/api/instances", map[string]any{"name": "mia"})
	_, job := c.do("POST", "/api/instances/mia/install", map[string]any{"modpack": opened["id"], "acceptEula": true})
	job = waitJob(t, c, job["id"].(string), "succeeded")
	if warning, _ := job["warning"].(map[string]any); warning["code"] != codePackMissing || !strings.Contains(warning["message"].(string), "Bloqueado") {
		t.Errorf("got %v", job)
	}
	if got := modFiles(instance.Dir("mia")); got != "uno.jar visual.jar.disabled" {
		t.Errorf("got %s", got)
	}

	_, opened = c.upload("/api/modpacks/upload", "file", "reinos.zip", content)
	_, body := c.upload("/api/modpacks/"+opened["id"].(string)+"/files", "file", "bajado.jar", "bloqueado.jar")
	if manual := body["manual"].([]any)[0].(map[string]any); manual["ready"] != true {
		t.Errorf("got %v", body)
	}
	c.do("POST", "/api/instances", map[string]any{"name": "dos"})
	_, job = c.do("POST", "/api/instances/dos/install", map[string]any{"modpack": opened["id"]})
	if job = waitJob(t, c, job["id"].(string), "succeeded"); job["warning"] != nil {
		t.Errorf("got %v", job)
	}
	if got := modFiles(instance.Dir("dos")); got != "bloqueado.jar uno.jar visual.jar.disabled" {
		t.Errorf("got %s", got)
	}
}

func TestPacksLeftByAKilledPanelAreRemoved(t *testing.T) {
	temp := t.TempDir()
	left := filepath.Join(temp, "msm-modpack-1")
	os.Mkdir(left, 0755)
	sweepPacks(temp, time.Now())
	if !fileExists(left) {
		t.Error("uno reciente puede ser de otro panel abierto")
	}
	sweepPacks(temp, time.Now().Add(3*openPackLife))
	if fileExists(left) {
		t.Error("deberia haberse borrado")
	}
}
