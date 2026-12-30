package modpack

import (
	"archive/zip"
	"bytes"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"minecraft-manager/internal/httpx"
	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/mods"
)

func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), packFile)
	output, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(output)
	names := []string{}
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		entry, _ := writer.Create(name)
		entry.Write([]byte(files[name]))
	}
	writer.Close()
	output.Close()
	return path
}

func jar(id, needs string) string {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	entry, _ := writer.Create("fabric.mod.json")
	depends := map[string]string{}
	if needs != "" {
		depends[needs] = "*"
	}
	json.NewEncoder(entry).Encode(map[string]any{"id": id, "depends": depends})
	writer.Close()
	return data.String()
}

func sum1(content string) string {
	sum := sha1.Sum([]byte(content))
	return hex.EncodeToString(sum[:])
}

func sum512(content string) string {
	sum := sha512.Sum512([]byte(content))
	return hex.EncodeToString(sum[:])
}

func index(files ...map[string]any) string {
	data, _ := json.Marshal(map[string]any{
		"formatVersion": 1, "game": "minecraft", "name": "Valle", "versionId": "2.4", "files": files,
		"dependencies": map[string]string{"minecraft": "1.21.1", "fabric-loader": "0.16.9"},
	})
	return string(data)
}

func entry(path, content, server string) map[string]any {
	file := map[string]any{
		"path": path, "fileSize": len(content), "hashes": map[string]string{"sha1": sum1(content), "sha512": sum512(content)},
		"downloads": []string{"https://cdn.modrinth.com/data/AAA/versions/BBB/" + filepath.Base(path)},
	}
	if server != "" {
		file["env"] = map[string]string{"client": "required", "server": server}
	}
	return file
}

func code(err error) string {
	var translatable *i18n.Error
	if errors.As(err, &translatable) {
		return translatable.Code
	}
	return ""
}

func TestAModrinthPackIsInstalled(t *testing.T) {
	contents := map[string]string{"uno.jar": jar("uno", "biblioteca"), "biblioteca.jar": jar("biblioteca", ""), "visual.jar": jar("visual", ""), "opcional.jar": jar("opcional", "")}
	path := zipOf(t, map[string]string{
		"modrinth.index.json": index(
			entry("mods/uno.jar", contents["uno.jar"], "required"),
			entry("mods/cliente.jar", "x", "unsupported"),
			entry("mods/opcional.jar", contents["opcional.jar"], "optional"),
			entry("mods/biblioteca.jar", contents["biblioteca.jar"], ""),
			entry("mods/visual.jar", contents["visual.jar"], ""),
			entry("shaderpacks/luz.zip", "x", "required"),
		),
		"overrides/config/a.toml":         "comun",
		"overrides/config/sub/b.toml":     "b",
		"overrides/server.properties":     "motd=Hola\n",
		"overrides/eula.txt":              "eula=true",
		"overrides/ops.json":              "[]",
		"server-overrides/White-List.txt": "x",
		"overrides/cache/local_./a.bin":   "x",
		"overrides/instance.json":         "{}",
		"overrides/SERVER.JAR":            "malo",
		"overrides/resourcepacks/r.zip":   "x",
		"client-overrides/options.txt":    "x",
		"server-overrides/config/a.toml":  "servidor",
		"server-overrides/server.txt":     "s",
		"otra/cosa.txt":                   "x",
		"overrides/server-icon.png":       "del pack",
		"server-overrides/datapacks/.pon": "",
	})
	pack, err := Read(path, Sites{MaxFileMB: 1024, NotForServers: func(sums []string) (map[string]bool, error) {
		if len(sums) != 2 {
			t.Errorf("solo se pregunta por los que no lo dicen, got %d", len(sums))
		}
		return map[string]bool{sum1(contents["biblioteca.jar"]): true, sum1(contents["visual.jar"]): true}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if pack.Name != "Valle" || pack.Loader != "fabric" || pack.LoaderVersion != "0.16.9" || pack.MCVersion != "1.21.1" || pack.Properties["motd"] != "Hola" {
		t.Errorf("got %+v", pack)
	}

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "server-icon.png"), []byte("elegido"), 0644)
	var asked atomic.Int32
	fail := true
	fetch := func(file File, destination string) error {
		asked.Add(1)
		if fail && file.Name() == "visual.jar" {
			return errors.New("sin internet")
		}
		return os.WriteFile(destination, []byte(contents[file.Name()]), 0644)
	}
	staged := Staged{filepath.Dir(path)}
	plan := Plan{Pack: pack}
	if err := staged.Keep(dir, plan); err != nil {
		t.Fatal(err)
	}
	kept, plan, pending := Pending(dir)
	if !pending {
		t.Fatal("deberia quedar guardado para seguir")
	}
	if _, err := Install(dir, kept, plan, fetch, func(Progress) {}); code(err) != CodeDownload {
		t.Fatalf("got %v", err)
	}
	fail = false
	asked.Store(0)
	last := Progress{}
	missing, err := Install(dir, kept, plan, fetch, func(progress Progress) { last = progress })
	if err != nil || len(missing) != 0 {
		t.Fatalf("got %v %v", missing, err)
	}
	if asked.Load() == 0 || last.Files != 3 || last.TotalFiles != 3 {
		t.Errorf("al reintentar deberia bajar lo que falta: %d %+v", asked.Load(), last)
	}
	asked.Store(0)
	if _, err := Install(dir, kept, plan, fetch, func(Progress) {}); err != nil || asked.Load() != 0 {
		t.Errorf("con todo puesto no deberia bajar nada: %d %v", asked.Load(), err)
	}

	want := map[string]string{"config/a.toml": "servidor", "config/sub/b.toml": "b", "server.txt": "s", "server-icon.png": "elegido"}
	for name, content := range want {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != content {
			t.Errorf("%s: got %q %v", name, data, err)
		}
	}
	for _, name := range []string{"server.properties", "eula.txt", "ops.json", "White-List.txt", "cache", "instance.json", "server.jar", "options.txt", "resourcepacks", "shaderpacks", "cosa.txt", "mods/cliente.jar", "mods/opcional.jar"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s no deberia estar", name)
		}
	}
	// la que otro mod necesita se activa, aunque su pagina diga que es de cliente
	for _, name := range []string{"mods/uno.jar", "mods/biblioteca.jar", "mods/visual.jar.disabled"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
	if origin := mods.ModOrigins(dir)["uno.jar"]; origin != (mods.ModOrigin{Source: "modrinth", ID: "AAA", Version: "BBB"}) {
		t.Errorf("got %+v", origin)
	}
	if err := ClearPending(dir); err != nil {
		t.Fatal(err)
	}
	if _, _, pending := Pending(dir); pending {
		t.Error("deberia haberse borrado")
	}
}

func TestAFileThatIsGoneDoesNotStopTheRest(t *testing.T) {
	path := zipOf(t, map[string]string{"modrinth.index.json": index(entry("mods/uno.jar", "uno", "required"), entry("mods/borrado.jar", "x", "required"))})
	pack, err := Read(path, Sites{MaxFileMB: 1024})
	if err != nil {
		t.Fatal(err)
	}
	retryDelay = 0
	tries := map[string]int{}
	var mu sync.Mutex
	fetch := Retrying(func(file File, destination string) error {
		mu.Lock()
		defer mu.Unlock()
		tries[file.Name()]++
		if file.Name() == "borrado.jar" {
			return httpx.ErrNotFound
		}
		if tries[file.Name()] < 3 {
			return errors.New("se corto")
		}
		return os.WriteFile(destination, []byte("uno"), 0644)
	})
	missing, err := Install(t.TempDir(), Staged{filepath.Dir(path)}, Plan{Pack: pack}, fetch, func(Progress) {})
	if err != nil || len(missing) != 1 || missing[0].Name() != "borrado.jar" {
		t.Errorf("got %v %v", missing, err)
	}
	if tries["uno.jar"] != 3 || tries["borrado.jar"] != 1 {
		t.Errorf("got %v", tries)
	}
}

func TestDiscardingRemovesOnlyWhatThePackLeft(t *testing.T) {
	path := zipOf(t, map[string]string{
		"modrinth.index.json":    index(entry("mods/uno.jar", "uno", "required"), entry("mods/dos.jar", "dos", "required")),
		"overrides/config/sub/a": "a", "overrides/server-icon.png": "x", "overrides/instance.json": "{}",
	})
	pack, err := Read(path, Sites{MaxFileMB: 1024})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := (Staged{filepath.Dir(path)}).Keep(dir, Plan{Pack: pack}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mods/uno.jar.disabled", "mods/mio.jar", "config/sub/a", "server-icon.png", "instance.json"} {
		target := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(target), 0755)
		os.WriteFile(target, []byte("x"), 0644)
	}
	if err := Discard(dir); err != nil {
		t.Fatal(err)
	}
	var left []string
	filepath.WalkDir(dir, func(name string, entry os.DirEntry, _ error) error {
		if !entry.IsDir() || entry.Name() == "config" {
			left = append(left, entry.Name())
		}
		return nil
	})
	if got := strings.Join(left, " "); got != "instance.json mio.jar server-icon.png" {
		t.Errorf("got %s", got)
	}
}

func TestTheHeaviestFileHasToFit(t *testing.T) {
	sized := func(path, server string, size int) map[string]any {
		file := entry(path, "x", server)
		file["fileSize"] = size << 20
		return file
	}
	path := zipOf(t, map[string]string{"modrinth.index.json": index(
		sized("mods/musica.jar", "required", 300), sized("mods/pixelmon.jar", "required", 390),
		sized("mods/cliente.jar", "unsupported", 900), sized("resourcepacks/hd.zip", "required", 900),
	)})
	_, err := Read(path, Sites{MaxFileMB: 256})
	var translatable *i18n.Error
	if !errors.As(err, &translatable) || translatable.Code != "addon.too_heavy" || translatable.Params["file"] != "pixelmon.jar" || translatable.Params["sizeMB"] != int64(390) {
		t.Errorf("got %+v", translatable)
	}
	if _, err := Read(path, Sites{MaxFileMB: 390}); err != nil {
		t.Errorf("got %v", err)
	}
}

func TestDangerousPacksAreRejected(t *testing.T) {
	good := entry("mods/a.jar", "a", "required")
	with := func(change func(file map[string]any)) string {
		file := entry("mods/a.jar", "a", "required")
		change(file)
		return index(file)
	}
	for name, test := range map[string]struct {
		files map[string]string
		want  string
	}{
		"sin indice":          {map[string]string{"mods/a.jar": "a"}, CodeNotAPack},
		"indice roto":         {map[string]string{"modrinth.index.json": "{"}, CodeNotAPack},
		"otro manifest":       {map[string]string{"manifest.json": `{"name":"extension"}`}, CodeNotAPack},
		"mod afuera":          {map[string]string{"modrinth.index.json": with(func(f map[string]any) { f["path"] = "../../a.jar" })}, CodeUnsafe},
		"mod en otro disco":   {map[string]string{"modrinth.index.json": with(func(f map[string]any) { f["path"] = `C:\a.jar` })}, CodeUnsafe},
		"otro sitio":          {map[string]string{"modrinth.index.json": with(func(f map[string]any) { f["downloads"] = []string{"https://cdn.modrinth.com.malo.com/a.jar"} })}, CodeUnsafe},
		"usuario en la url":   {map[string]string{"modrinth.index.json": with(func(f map[string]any) { f["downloads"] = []string{"https://cdn.modrinth.com@malo.com/a.jar"} })}, CodeUnsafe},
		"sin cifrar":          {map[string]string{"modrinth.index.json": with(func(f map[string]any) { f["downloads"] = []string{"http://cdn.modrinth.com/a.jar"} })}, CodeUnsafe},
		"sin checksum":        {map[string]string{"modrinth.index.json": with(func(f map[string]any) { delete(f, "hashes") })}, CodeUnsafe},
		"enorme":              {map[string]string{"modrinth.index.json": with(func(f map[string]any) { f["fileSize"] = int64(1)<<30 + 1 })}, "addon.too_heavy"},
		"configuracion fuera": {map[string]string{"modrinth.index.json": index(good), "overrides/../../a": "a"}, CodeUnsafe},
		"sin loader":          {map[string]string{"modrinth.index.json": `{"name":"a","dependencies":{"minecraft":"1.21.1"}}`}, CodeNoLoader},
	} {
		if _, err := Read(zipOf(t, test.files), Sites{MaxFileMB: 1024}); code(err) != test.want {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestAPlanChangedLaterCannotDownloadFromElsewhere(t *testing.T) {
	file := File{Path: "mods/a.jar", URLs: []string{"https://malo.com/a.jar"}, SHA512: sum512("a")}
	if err := FetchModrinth(file, filepath.Join(t.TempDir(), "a.jar")); code(err) != CodeUnsafe {
		t.Errorf("got %v", err)
	}
	plan := Plan{Pack: Pack{Files: []File{{Path: "../a.jar"}}}}
	if _, err := Install(t.TempDir(), Staged{}, plan, nil, func(Progress) {}); code(err) != CodeUnsafe {
		t.Errorf("got %v", err)
	}
}

func TestACurseForgePackIsInstalled(t *testing.T) {
	path := zipOf(t, map[string]string{
		"manifest.json": `{"manifestType":"minecraftModpack","name":"Reinos","version":"3.1","overrides":"extra",
			"minecraft":{"version":"1.20.1","modLoaders":[{"id":"forge-1.20.1-47.2.0","primary":true}]},
			"files":[{"projectID":1,"fileID":11,"required":true},{"projectID":2,"fileID":22,"required":true},{"projectID":3,"fileID":33,"required":false},{"projectID":4,"fileID":44,"required":true},{"projectID":5,"fileID":55,"required":true}]}`,
		"extra/config/a.toml": "a",
	})
	if _, err := Read(path, Sites{MaxFileMB: 1024, CurseForge: func([]int) (map[int]File, error) { return nil, i18n.NewError("sin.clave", nil) }}); code(err) != "sin.clave" {
		t.Fatalf("got %v", err)
	}
	pack, err := Read(path, Sites{MaxFileMB: 1024, CurseForge: func(ids []int) (map[int]File, error) {
		if !slices.Equal(ids, []int{11, 22, 33, 44, 55}) {
			t.Errorf("got %v", ids)
		}
		return map[int]File{
			11: {Path: "mods/uno.jar", URLs: []string{"x"}, SHA1: sum1("uno"), Project: "1", Version: "11", UnknownSide: true},
			22: {Path: "mods/bloqueado.jar", SHA1: sum1("bloqueado"), Manual: true, Title: "Bloqueado", Project: "2", Version: "22"},
			55: {Path: "mods/visual.jar", SHA1: sum1("visual"), Manual: true, ClientOnly: true, Guessed: true},
			33: {Path: "mods/opcional.jar", URLs: []string{"x"}, SHA1: sum1("opcional")},
		}, nil
	}, NotForServers: func([]string) (map[string]bool, error) { return nil, errors.New("sin internet") }})
	if err != nil {
		t.Fatal(err)
	}
	if pack.Loader != "forge" || pack.LoaderVersion != "47.2.0" || pack.MCVersion != "1.20.1" || len(pack.Files) != 5 || !pack.Files[2].Optional || !pack.Files[3].Manual {
		t.Fatalf("got %+v", pack)
	}

	staged := Staged{filepath.Dir(path)}
	dir := t.TempDir()
	fetch := func(file File, destination string) error {
		return os.WriteFile(destination, []byte(strings.TrimSuffix(file.Name(), ".jar")), 0644)
	}
	missing, err := Install(dir, staged, Plan{Pack: pack, Optional: true}, fetch, func(Progress) {})
	if err != nil || len(missing) != 2 {
		t.Fatalf("got %v %v", missing, err)
	}
	if err := staged.AddManual(pack, "otro.jar", strings.NewReader("otro")); code(err) != CodeNotExpected {
		t.Errorf("got %v", err)
	}
	if err := staged.AddManual(pack, "bloqueado (1).jar", strings.NewReader("bloqueado")); err != nil || !staged.HasManual(pack.Files[1]) {
		t.Errorf("got %v", err)
	}
	if missing, err = Install(dir, staged, Plan{Pack: pack, Optional: true}, fetch, func(Progress) {}); err != nil || len(missing) != 1 || missing[0].Name() != "4-44.jar" {
		t.Errorf("got %v %v", missing, err)
	}
	for _, name := range []string{"mods/uno.jar", "mods/bloqueado.jar", "mods/opcional.jar", "config/a.toml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
}
