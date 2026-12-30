package modpack

import (
	"archive/zip"
	"cmp"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"minecraft-manager/internal/files"
	"minecraft-manager/internal/httpx"
	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/mods"
	"minecraft-manager/internal/procstats"
)

const (
	// pendingFolder guarda el pack en la instancia hasta que termina de
	// instalarse, para poder seguir si se corta
	pendingFolder = "msm_modpack"
	packFile      = "pack.zip"
	planFile      = "plan.json"
	manualFolder  = "manual"

	workers = 4
)

type Plan struct {
	Pack Pack `json:"pack"`
	// de donde salio. vacios si se subio el archivo
	Source  string `json:"source,omitempty"`
	Project string `json:"project,omitempty"`
	Version string `json:"version,omitempty"`
	Page    string `json:"page,omitempty"`
	// si van tambien los opcionales
	Optional bool `json:"optional"`
}

// Staged es una carpeta con un pack y lo que se bajo a mano para el
type Staged struct{ Dir string }

func (s Staged) PackPath() string { return filepath.Join(s.Dir, packFile) }

func Pending(instanceDir string) (Staged, Plan, bool) {
	staged := Staged{filepath.Join(instanceDir, pendingFolder)}
	data, err := os.ReadFile(filepath.Join(staged.Dir, planFile))
	var plan Plan
	if err != nil || json.Unmarshal(data, &plan) != nil {
		return staged, plan, false
	}
	return staged, plan, true
}

func ClearPending(instanceDir string) error {
	return os.RemoveAll(filepath.Join(instanceDir, pendingFolder))
}

// Discard saca lo que el pack a medias alcanzo a dejar, y nada mas: puede haber
// archivos que se subieron aparte
func Discard(instanceDir string) error {
	staged, plan, pending := Pending(instanceDir)
	if !pending {
		return ClearPending(instanceDir)
	}
	names := []string{}
	for _, file := range plan.Pack.Files {
		names = append(names, file.Path, file.Path+mods.DisabledSuffix)
	}
	if archive, err := zip.OpenReader(staged.PackPath()); err == nil {
		overrides, err := plan.Pack.overrides(archive)
		archive.Close()
		if err != nil {
			return err
		}
		for _, each := range overrides {
			// el icono pudo elegirse en el asistente
			if each.to != "server-icon.png" {
				names = append(names, each.to)
			}
		}
	}
	root, err := os.OpenRoot(instanceDir)
	if err != nil {
		return err
	}
	defer root.Close()
	folders := map[string]bool{}
	for _, name := range names {
		if reserved(name) {
			continue
		}
		if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for folder := path.Dir(name); folder != "."; folder = path.Dir(folder) {
			folders[folder] = true
		}
	}
	deepest := slices.SortedFunc(maps.Keys(folders), func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	for _, folder := range deepest {
		// si no esta vacia falla, y se queda
		_ = root.Remove(folder)
	}
	return ClearPending(instanceDir)
}

// Keep copia lo preparado a la instancia. el plan va al final: sin el, lo
// copiado a medias no cuenta
func (s Staged) Keep(instanceDir string, plan Plan) error {
	target := Staged{filepath.Join(instanceDir, pendingFolder)}
	if err := os.RemoveAll(target.Dir); err != nil {
		return err
	}
	if err := os.CopyFS(target.Dir, os.DirFS(s.Dir)); err != nil {
		return err
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return files.Write(filepath.Join(target.Dir, planFile), data)
}

// AddManual recibe uno de los que hay que bajar a mano. se reconoce por su
// checksum: el navegador puede haberle cambiado el nombre
func (s Staged) AddManual(pack Pack, name string, content io.Reader) error {
	folder := filepath.Join(s.Dir, manualFolder)
	if err := os.MkdirAll(folder, 0755); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(folder, ".subiendo-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	hasher := sha1.New()
	_, err = io.Copy(io.MultiWriter(temporary, hasher), io.LimitReader(content, mods.MaxUploadBytes+1))
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	for _, file := range pack.Files {
		if file.Manual && strings.EqualFold(file.SHA1, sum) {
			return files.Rename(temporary.Name(), s.manual(file))
		}
	}
	return i18n.NewError(CodeNotExpected, i18n.Params{"file": name})
}

func (s Staged) manual(file File) string { return filepath.Join(s.Dir, manualFolder, file.Name()) }

func (s Staged) HasManual(file File) bool {
	info, err := os.Stat(s.manual(file))
	return err == nil && info.Mode().IsRegular()
}

type Progress struct {
	Files, TotalFiles int
	Bytes, TotalBytes int64
}

// Fetch baja uno y comprueba que sea ese
type Fetch func(file File, destination string) error

// FetchModrinth prueba las direcciones que da el pack, que ya se revisaron, pero
// el plan pudo quedar guardado: se vuelven a mirar
func FetchModrinth(file File, destination string) error {
	algo, sum := "sha512", file.SHA512
	if sum == "" {
		algo, sum = "sha1", file.SHA1
	}
	err := error(i18n.NewError(CodeUnsafe, i18n.Params{"file": file.Path}))
	tried := 0
	for _, address := range file.URLs {
		if sum == "" || !allowedURL(address) {
			continue
		}
		failure := httpx.DownloadLimited(address, destination, algo, sum, mods.MaxUploadBytes)
		if failure == nil {
			return nil
		}
		// solo se da por borrado si no esta en ninguna
		if tried == 0 || errors.Is(err, httpx.ErrNotFound) {
			err = failure
		}
		tried++
	}
	return err
}

var retryDelay = time.Second

// Retrying vuelve a intentar: entre cientos de descargas es normal que falle alguna
func Retrying(fetch Fetch) Fetch {
	return func(file File, destination string) error {
		err := fetch(file, destination)
		for attempt := 1; attempt < 3 && err != nil && !errors.Is(err, httpx.ErrNotFound); attempt++ {
			time.Sleep(time.Duration(attempt) * retryDelay)
			err = fetch(file, destination)
		}
		return err
	}
}

// Install deja en dir los mods y la configuracion del pack. devuelve los que
// faltan: hay que bajarlos a mano, o ya no estan publicados. repetirlo no vuelve a bajar lo que ya
// esta
func Install(dir string, staged Staged, plan Plan, fetch Fetch, report func(Progress)) (missing []File, err error) {
	pack := plan.Pack
	need := pack.Download(plan.Optional) + pack.Bytes
	if free, size, err := procstats.DiskSpace(dir); err == nil && size > 0 && uint64(need) > free {
		return nil, i18n.NewError(CodeNoSpace, i18n.Params{"needMB": need >> 20, "freeMB": free >> 20})
	}

	var pending []File
	for _, file := range pack.Files {
		cleaned, err := clean(file.Path)
		if err != nil {
			return nil, err
		}
		if file.Path = cleaned; reserved(cleaned) || file.Skipped(plan.Optional) {
			continue
		}
		pending = append(pending, file)
	}
	if missing, err = place(dir, staged, pending, fetch, report); err != nil {
		return nil, err
	}
	slices.SortFunc(missing, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	if err := copyOverrides(dir, staged.PackPath(), pack); err != nil {
		return nil, err
	}

	origins := map[string]mods.ModOrigin{}
	var guessed []string
	for _, file := range pending {
		if path.Dir(file.Path) != string(mods.KindMods) {
			continue
		}
		if file.Project != "" {
			origins[file.Name()] = mods.ModOrigin{Source: string(pack.Format), ID: file.Project, Version: file.Version}
		}
		if file.ClientOnly {
			guessed = append(guessed, file.Name())
		}
	}
	if err := mods.EnableRequired(dir, guessed); err != nil {
		return nil, err
	}
	return missing, mods.RememberModOrigins(dir, origins)
}

func place(dir string, staged Staged, pending []File, fetch Fetch, report func(Progress)) (missing []File, err error) {
	var (
		mu       sync.Mutex
		group    sync.WaitGroup
		progress = Progress{TotalFiles: len(pending)}
		queue    = make(chan File)
	)
	for _, file := range pending {
		progress.TotalBytes += file.Size
	}
	report(progress)
	for range workers {
		group.Go(func() {
			for file := range queue {
				mu.Lock()
				stop := err != nil
				mu.Unlock()
				if stop {
					continue
				}
				absent, failure := placeOne(dir, staged, file, fetch)
				mu.Lock()
				switch {
				case failure != nil && err == nil:
					err = i18n.Wrap(failure, CodeDownload, i18n.Params{"file": file.Name(), "error": failure})
				case absent && !file.ClientOnly:
					missing = append(missing, file)
				}
				progress.Files++
				progress.Bytes += file.Size
				report(progress)
				mu.Unlock()
			}
		})
	}
	for _, file := range pending {
		queue <- file
	}
	close(queue)
	group.Wait()
	return missing, err
}

func placeOne(dir string, staged Staged, file File, fetch Fetch) (absent bool, err error) {
	target := filepath.Join(dir, filepath.FromSlash(file.Path))
	if same(target, file) || same(target+mods.DisabledSuffix, file) {
		return false, nil
	}
	if file.ClientOnly && path.Dir(file.Path) == string(mods.KindMods) {
		target += mods.DisabledSuffix
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return false, err
	}
	if !file.Manual {
		err := fetch(file, target)
		if errors.Is(err, httpx.ErrNotFound) {
			return true, nil
		}
		return false, err
	}
	if !staged.HasManual(file) {
		return true, nil
	}
	source, err := os.Open(staged.manual(file))
	if err != nil {
		return false, err
	}
	defer source.Close()
	return false, write(target, source)
}

func same(name string, file File) bool {
	opened, err := os.Open(name)
	if err != nil {
		return false
	}
	defer opened.Close()
	var hasher hash.Hash
	expected := cmp.Or(file.SHA512, file.SHA1)
	switch {
	case file.SHA512 != "":
		hasher = sha512.New()
	case file.SHA1 != "":
		hasher = sha1.New()
	default:
		return false
	}
	_, err = io.Copy(hasher, opened)
	return err == nil && strings.EqualFold(hex.EncodeToString(hasher.Sum(nil)), expected)
}

func write(target string, content io.Reader) error {
	part := target + ".part"
	output, err := os.Create(part)
	if err != nil {
		return err
	}
	defer os.Remove(part)
	_, err = io.Copy(output, content)
	if closeErr := output.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return files.Rename(part, target)
}

func copyOverrides(dir, archivePath string, pack Pack) error {
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return i18n.Wrap(err, CodeNotAPack, nil)
	}
	defer archive.Close()
	overrides, err := pack.overrides(archive)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	var copied int64
	for _, each := range overrides {
		if reserved(each.to) {
			continue
		}
		// el icono que se eligio en el asistente ya esta puesto
		if _, err := root.Stat(each.to); err == nil && each.to == "server-icon.png" {
			continue
		}
		size, err := unpack(root, each)
		if err != nil {
			return i18n.Wrap(err, CodeFailed, i18n.Params{"file": each.to, "error": err})
		}
		// lo que el zip declara puede ser mentira
		if copied += size; copied > maxTotalBytes {
			return i18n.NewError(CodeTooLarge, nil)
		}
	}
	return nil
}

func unpack(root *os.Root, each override) (int64, error) {
	source, err := each.file.Open()
	if err != nil {
		return 0, err
	}
	defer source.Close()
	if err := root.MkdirAll(path.Dir(each.to), 0755); err != nil {
		return 0, err
	}
	output, err := root.Create(each.to)
	if err != nil {
		return 0, err
	}
	size, err := io.Copy(output, io.LimitReader(source, int64(each.file.UncompressedSize64)+1))
	if closeErr := output.Close(); err == nil {
		err = closeErr
	}
	return size, err
}
