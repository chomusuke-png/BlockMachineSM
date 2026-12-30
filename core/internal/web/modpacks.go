package web

import (
	"cmp"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"minecraft-manager/internal/files"
	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/instance"
	"minecraft-manager/internal/lock"
	"minecraft-manager/internal/modpack"
	"minecraft-manager/internal/modsites"
	"minecraft-manager/internal/properties"
	"minecraft-manager/internal/service"
)

const (
	codePackSearchFailed = "modpack.search_failed"
	codePackOpenFailed   = "modpack.open_failed"
	codePackKey          = "modpack.curseforge_key"
	codePackExpired      = "modpack.expired"
	codePackInstalled    = "modpack.already_installed"
	codePackMissing      = "modpack.missing_files"
	codePackExternal     = "modpack.external"
)

const (
	stepPackFiles = "modpack"
	// los abiertos que se guardan mientras se llena el asistente
	maxOpenPacks = 5
	openPackLife = 12 * time.Hour
	packFolder   = "msm-modpack-*"
)

// packShelf guarda los packs abiertos en el asistente, antes de que exista la
// instancia
type packShelf struct {
	mu    sync.Mutex
	packs map[string]*openPack
}

type openPack struct {
	id     string
	staged modpack.Staged
	plan   modpack.Plan
	opened time.Time
}

func (p *packShelf) add(pack *openPack) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.packs == nil {
		p.packs = map[string]*openPack{}
	}
	pack.id, pack.opened = randomToken(12), time.Now()
	p.packs[pack.id] = pack
	kept := make([]*openPack, 0, len(p.packs))
	for _, each := range p.packs {
		kept = append(kept, each)
	}
	slices.SortFunc(kept, func(a, b *openPack) int { return b.opened.Compare(a.opened) })
	for i, each := range kept {
		if i >= maxOpenPacks || time.Since(each.opened) > openPackLife {
			p.drop(each)
		}
	}
}

func (p *packShelf) drop(pack *openPack) {
	delete(p.packs, pack.id)
	_ = os.RemoveAll(pack.staged.Dir)
}

func (p *packShelf) get(id string) (*openPack, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pack, ok := p.packs[id]
	if !ok {
		return nil, i18n.NewError(codePackExpired, nil)
	}
	return pack, nil
}

func (p *packShelf) remove(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pack, ok := p.packs[id]; ok {
		p.drop(pack)
	}
}

func (p *packShelf) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pack := range p.packs {
		p.drop(pack)
	}
}

type packHit struct {
	Source      string   `json:"source"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Author      string   `json:"author,omitempty"`
	Icon        string   `json:"icon,omitempty"`
	URL         string   `json:"url"`
	Downloads   int64    `json:"downloads"`
	Loaders     []string `json:"loaders"`
	MCVersion   string   `json:"mcVersion,omitempty"`
	External    bool     `json:"external"`
}

func (s *Server) packSite(source string) (modsites.PackSite, error) {
	site, ok := s.modSites[source].(modsites.PackSite)
	if !ok {
		return nil, i18n.NewError(codeBadRequest, i18n.Params{"error": "source"})
	}
	return site, nil
}

func (s *Server) handleSearchPacks(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	source := query.Get("source")
	site, err := s.packSite(source)
	if err != nil {
		writeError(w, r, err)
		return
	}
	answer := func(hits []packHit, more bool, problem string) {
		body := map[string]any{"hits": hits, "more": more}
		if problem != "" {
			body["curseforge"] = problem
		}
		writeJSON(w, http.StatusOK, body)
	}
	if source == siteCurseForge && s.curseForgeKey() == "" {
		answer([]packHit{}, false, curseNoKey)
		return
	}
	page, _ := strconv.Atoi(query.Get("page"))
	packs, more, err := site.SearchPacks(strings.TrimSpace(query.Get("q")), max(0, page))
	if errors.Is(err, modsites.ErrCurseForgeKey) {
		answer([]packHit{}, false, curseBadKey)
		return
	}
	if err != nil {
		writeError(w, r, i18n.Wrap(err, codePackSearchFailed, i18n.Params{"error": err}))
		return
	}
	hits := make([]packHit, len(packs))
	for i, pack := range packs {
		hits[i] = packHit{
			Source: source, ID: pack.ID, Title: pack.Title, Description: pack.Description, Author: pack.Author, Icon: pack.Icon,
			URL: pack.Page, Downloads: pack.Downloads, Loaders: append([]string{}, pack.Loaders...), MCVersion: pack.MCVersion, External: pack.External,
		}
	}
	answer(hits, more, "")
}

func (s *Server) packProject(r *http.Request) (source string, site modsites.PackSite, project string, err error) {
	source, project = r.PathValue("source"), r.PathValue("project")
	if site, err = s.packSite(source); err != nil {
		return "", nil, "", err
	}
	if !site.ValidID(project) {
		return "", nil, "", i18n.NewError(codeBadRequest, i18n.Params{"error": "project"})
	}
	return source, site, project, nil
}

type packVersion struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Date       time.Time `json:"date"`
	Channel    string    `json:"channel,omitempty"`
	MCVersions []string  `json:"mcVersions"`
}

func (s *Server) handlePackVersions(w http.ResponseWriter, r *http.Request) {
	_, site, project, err := s.packProject(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	found, more, err := site.PackVersions(project, max(0, page))
	if err != nil {
		writeError(w, r, packError(err, codePackSearchFailed))
		return
	}
	versions := make([]packVersion, len(found))
	for i, version := range found {
		versions[i] = packVersion{ID: version.ID, Name: version.Name, Date: version.Date, Channel: version.Channel, MCVersions: append([]string{}, version.MCVersions...)}
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": versions, "more": more})
}

// packError no tapa los que ya explican que paso
func packError(err error, code string) error {
	if errors.Is(err, modsites.ErrCurseForgeKey) {
		return i18n.Wrap(err, codePackKey, nil)
	}
	var translatable *i18n.Error
	if errors.As(err, &translatable) {
		return err
	}
	return i18n.Wrap(err, code, i18n.Params{"error": err})
}

// handleOpenPack baja el pack y lo lee, sin crear nada: asi se ve que trae antes
// de instalarlo
func (s *Server) handleOpenPack(w http.ResponseWriter, r *http.Request) {
	source, site, project, err := s.packProject(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	id := r.URL.Query().Get("version")
	if id != "" && !site.ValidID(id) {
		writeError(w, r, i18n.NewError(codeBadRequest, i18n.Params{"error": "version"}))
		return
	}
	s.openPack(w, r, func(staged modpack.Staged) (modpack.Plan, error) {
		version, err := chosenPackVersion(site, project, id)
		if err != nil {
			return modpack.Plan{}, err
		}
		if version.File.URL == "" {
			return modpack.Plan{}, i18n.NewError(codePackExternal, i18n.Params{"url": version.File.Page})
		}
		if version.File.Size > files.MaxUploadBytes {
			return modpack.Plan{}, i18n.NewError(modpack.CodeTooLarge, nil)
		}
		return modpack.Plan{Source: source, Project: project, Version: version.ID, Page: packPage(source, project)}, site.Fetch(version.File, staged.PackPath())
	})
}

func packPage(source, project string) string {
	if source == siteCurseForge {
		return "https://www.curseforge.com/projects/" + project
	}
	return "https://modrinth.com/modpack/" + project
}

func chosenPackVersion(site modsites.PackSite, project, id string) (modsites.Version, error) {
	if id != "" {
		return site.PackVersion(project, id)
	}
	versions, _, err := site.PackVersions(project, 0)
	if err != nil {
		return modsites.Version{}, err
	}
	if len(versions) == 0 {
		return modsites.Version{}, i18n.NewError(modpack.CodeNotAPack, nil)
	}
	at := slices.IndexFunc(versions, func(version modsites.Version) bool { return version.Channel == "" })
	return versions[max(0, at)], nil
}

func (s *Server) handleUploadPack(w http.ResponseWriter, r *http.Request) {
	s.openPack(w, r, func(staged modpack.Staged) (modpack.Plan, error) {
		found := false
		err := eachUpload(w, r, func(_ string, content io.Reader) error {
			if found {
				return nil
			}
			found = true
			output, err := os.Create(staged.PackPath())
			if err != nil {
				return err
			}
			_, err = io.Copy(output, content)
			return errors.Join(err, output.Close())
		})
		return modpack.Plan{}, err
	})
}

func eachUpload(w http.ResponseWriter, r *http.Request, take func(name string, content io.Reader) error) error {
	r.Body = http.MaxBytesReader(w, r.Body, files.MaxUploadBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		return i18n.Wrap(err, codeBadRequest, i18n.Params{"error": err.Error()})
	}
	taken := 0
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil && part.FormName() != "file" {
			continue
		}
		if err == nil {
			err = take(part.FileName(), part)
			taken++
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return i18n.NewError(codeUploadTooLarge, i18n.Params{"maxGB": files.MaxUploadBytes >> 30})
		}
		if err != nil {
			return err
		}
	}
	if taken == 0 {
		return i18n.NewError(codeBadRequest, i18n.Params{"error": "file"})
	}
	return nil
}

func (s *Server) openPack(w http.ResponseWriter, r *http.Request, get func(staged modpack.Staged) (modpack.Plan, error)) {
	sweepPacks(os.TempDir(), time.Now())
	dir, err := os.MkdirTemp("", packFolder)
	if err != nil {
		writeError(w, r, err)
		return
	}
	opened := &openPack{staged: modpack.Staged{Dir: dir}}
	if opened.plan, err = get(opened.staged); err == nil {
		if opened.plan.Pack, err = modpack.Read(opened.staged.PackPath(), s.packSites()); err == nil {
			pack := opened.plan.Pack
			// que el loader no exista se dice aca, y no despues de bajar los mods
			_, err = s.ops.resolveInstall(service.InstallRequest{LoaderType: pack.Loader, MCVersion: pack.MCVersion, LoaderVersion: pack.LoaderVersion})
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, r, packError(err, codePackOpenFailed))
		return
	}
	s.packs.add(opened)
	writeJSON(w, http.StatusOK, opened.view())
}

// sweepPacks borra los que quedaron de un panel que se cerro a la fuerza
func sweepPacks(temp string, now time.Time) {
	left, _ := filepath.Glob(filepath.Join(temp, packFolder))
	for _, dir := range left {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && now.Sub(info.ModTime()) > 2*openPackLife {
			_ = os.RemoveAll(dir)
		}
	}
}

func (s *Server) packSites() modpack.Sites {
	return modpack.Sites{
		MaxFileMB: s.store.Get().MaxFile(),
		CurseForge: func(ids []int) (map[int]modpack.File, error) {
			site, ok := s.modSites[siteCurseForge].(*modsites.CurseForge)
			if !ok || s.curseForgeKey() == "" {
				return nil, i18n.NewError(codePackKey, nil)
			}
			found, err := site.Files(ids)
			if err != nil {
				return nil, err
			}
			result := make(map[int]modpack.File, len(found))
			for id, file := range found {
				result[id] = curseForgeFile(file)
			}
			return result, nil
		},
		NotForServers: func(sha1s []string) (map[string]bool, error) {
			site, ok := s.modSites[siteModrinth].(*modsites.Modrinth)
			if !ok {
				return nil, nil
			}
			return site.NotForServers(sha1s)
		},
	}
}

func curseForgeFile(file modsites.CurseFile) modpack.File {
	folder := "resourcepacks/"
	switch file.Class {
	case modsites.CurseClassMods:
		folder = "mods/"
	case modsites.CurseClassDatapacks:
		folder = "datapacks/"
	}
	result := modpack.File{
		Path: folder + file.Name, Size: file.Size, SHA1: file.SHA1, Manual: file.URL == "", Title: file.Title, Page: file.Page,
		Project: strconv.Itoa(file.Project), Version: strconv.Itoa(file.ID),
		UnknownSide: !file.Client && !file.Server,
	}
	if file.URL != "" {
		result.URLs = []string{file.URL}
	}
	if file.Client && !file.Server {
		result.ClientOnly, result.Guessed = true, true
	}
	return result
}

type manualFile struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	Ready bool   `json:"ready"`
}

type packView struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loaderVersion"`
	MCVersion     string `json:"mcVersion"`
	// los que van en el servidor siempre, los que solo si se eligen y los que no
	Mods       int                  `json:"mods"`
	Optional   int                  `json:"optional"`
	ClientOnly int                  `json:"clientOnly"`
	Bytes      int64                `json:"bytes"`
	AllBytes   int64                `json:"allBytes"`
	Manual     []manualFile         `json:"manual"`
	Properties *packPropertiesPatch `json:"properties,omitempty"`
}

func (p *openPack) view() packView {
	pack := p.plan.Pack
	view := packView{
		ID: p.id, Name: pack.Name, Version: pack.Version, Loader: pack.Loader, LoaderVersion: pack.LoaderVersion, MCVersion: pack.MCVersion,
		Bytes: pack.Download(false), AllBytes: pack.Download(true), Manual: []manualFile{}, Properties: packPatch(pack),
	}
	for _, file := range pack.Files {
		switch {
		case file.ClientOnly:
			view.ClientOnly++
			continue
		case file.Optional:
			view.Optional++
		default:
			view.Mods++
		}
		if file.Manual {
			view.Manual = append(view.Manual, manualFile{Name: file.Name(), Title: file.Title, URL: file.Page, Ready: p.staged.HasManual(file)})
		}
	}
	return view
}

func (s *Server) handleUploadPackFiles(w http.ResponseWriter, r *http.Request) {
	pack, err := s.packs.get(r.PathValue("pack"))
	if err == nil {
		err = eachUpload(w, r, func(name string, content io.Reader) error {
			return pack.staged.AddManual(pack.plan.Pack, name, content)
		})
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, pack.view())
}

type packInstall struct {
	plan modpack.Plan
	// vacio si ya estaba en la instancia, de un intento anterior
	id     string
	staged modpack.Staged
}

// packFor devuelve nil si la instalacion no es de un modpack
func (s *Server) packFor(summary instance.Summary, id string, optional bool) (*packInstall, error) {
	installed := summary.Meta != nil && summary.Meta.LoaderType != ""
	if id == "" {
		staged, plan, pending := modpack.Pending(summary.Dir)
		if !pending || installed {
			return nil, nil
		}
		return &packInstall{plan: plan, staged: staged}, nil
	}
	if installed {
		// mezclaria los mods de los dos, y el mundo ya es de otro
		return nil, i18n.NewError(codePackInstalled, nil)
	}
	opened, err := s.packs.get(id)
	if err != nil {
		return nil, err
	}
	pack := &packInstall{plan: opened.plan, id: id, staged: opened.staged}
	pack.plan.Optional = optional
	return pack, nil
}

func (s *Server) installPack(dir string, pack *packInstall, report func(JobProgress)) ([]modpack.File, error) {
	report(JobProgress{Step: stepPackFiles})
	if pack.id != "" {
		if err := pack.staged.Keep(dir, pack.plan); err != nil {
			return nil, packError(err, codePackOpenFailed)
		}
		s.packs.remove(pack.id)
	}
	staged, _, _ := modpack.Pending(dir)
	fetch := modpack.FetchModrinth
	if pack.plan.Pack.Format == modpack.CurseForge {
		fetch = func(file modpack.File, destination string) error {
			site, ok := s.modSites[siteCurseForge].(*modsites.CurseForge)
			if !ok || len(file.URLs) == 0 {
				return i18n.NewError(modpack.CodeUnsafe, i18n.Params{"file": file.Path})
			}
			return site.FetchURL(file.URLs[0], file.SHA1, destination)
		}
	}
	fetch = modpack.Retrying(fetch)
	if s.packFetch != nil {
		fetch = s.packFetch
	}
	return modpack.Install(dir, staged, pack.plan, fetch, func(progress modpack.Progress) {
		report(JobProgress{Step: stepPackFiles, Read: progress.Bytes, Total: progress.TotalBytes, Done: progress.Files, Count: progress.TotalFiles})
	})
}

// handleDiscardPack deja una instancia a medias como nueva, para crearla desde cero
func (s *Server) handleDiscardPack(w http.ResponseWriter, r *http.Request) {
	summary, err := s.idle(r.PathValue("name"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	if summary.Meta != nil && summary.Meta.LoaderType != "" {
		writeError(w, r, i18n.NewError(codePackInstalled, nil))
		return
	}
	held, err := lock.Acquire(summary.Dir, summary.Name, lock.OwnerPanel)
	if err != nil {
		writeError(w, r, err)
		return
	}
	_, plan, _ := modpack.Pending(summary.Dir)
	audited(r).about("", strings.TrimSpace(plan.Pack.Name+" "+plan.Pack.Version))
	err = modpack.Discard(summary.Dir)
	held.Release()
	s.sizes.forget(summary.Name)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.view(summary, who(r), languageOf(r)))
}

func packOrigin(plan modpack.Plan) *instance.Modpack {
	return &instance.Modpack{Name: plan.Pack.Name, Version: plan.Pack.Version, Page: plan.Page, Source: plan.Source, Project: plan.Project, File: plan.Version}
}

func finishPack(dir string, plan modpack.Plan, missing []modpack.File) error {
	meta, err := instance.LoadMeta(dir)
	if err != nil {
		return err
	}
	meta.Modpack = packOrigin(plan)
	if err := instance.SaveMeta(dir, *meta); err != nil {
		return err
	}
	if err := modpack.ClearPending(dir); err != nil {
		return err
	}
	if len(missing) == 0 {
		return nil
	}
	names := make([]string, len(missing))
	for i, file := range missing {
		names[i] = cmp.Or(file.Title, file.Name())
	}
	return warned{i18n.NewError(codePackMissing, i18n.Params{"files": strings.Join(names, ", ")})}
}

// packPropertiesPatch es lo que el pack propone para el paso del mundo. si pide
// aceptar cuentas sin comprobar no se propone: eso lo decide quien instala
type packPropertiesPatch struct {
	MOTD       string `json:"motd,omitempty"`
	Difficulty string `json:"difficulty,omitempty"`
	Hardcore   *bool  `json:"hardcore,omitempty"`
	WorldType  string `json:"worldType,omitempty"`
	MaxPlayers int    `json:"maxPlayers,omitempty"`
	Seed       string `json:"seed,omitempty"`
}

func packPatch(pack modpack.Pack) *packPropertiesPatch {
	if len(pack.Properties) == 0 {
		return nil
	}
	value := func(key string) string { return strings.TrimSpace(properties.Unescape(pack.Properties[key])) }
	patch := &packPropertiesPatch{MOTD: value("motd"), Seed: value("level-seed")}
	if difficulty := strings.ToLower(value("difficulty")); slices.Contains([]string{"peaceful", "easy", "normal", "hard"}, difficulty) {
		patch.Difficulty = difficulty
	}
	if hardcore, err := strconv.ParseBool(value("hardcore")); err == nil {
		patch.Hardcore = &hardcore
	}
	if key, ok := properties.WorldTypeKey(value("level-type")); ok {
		patch.WorldType = key
	}
	if players, err := strconv.Atoi(value("max-players")); err == nil && players > 0 {
		patch.MaxPlayers = players
	}
	return patch
}

func packProperties(pack modpack.Pack, body *propertiesBody) {
	patch := packPatch(pack)
	if patch == nil {
		return
	}
	body.MOTD, body.Difficulty = cmp.Or(patch.MOTD, body.MOTD), cmp.Or(patch.Difficulty, body.Difficulty)
	body.WorldType, body.MaxPlayers, body.Seed = cmp.Or(patch.WorldType, body.WorldType), cmp.Or(patch.MaxPlayers, body.MaxPlayers), cmp.Or(patch.Seed, body.Seed)
	if patch.Hardcore != nil {
		body.Hardcore = *patch.Hardcore
	}
}

// packKeys es lo que se toma ademas de lo que se elige en el asistente. nada de
// puertos, cuentas ni consola remota
var packKeys = []string{
	"allow-flight", "allow-nether", "enable-command-block", "force-gamemode", "gamemode", "generate-structures", "generator-settings",
	"max-tick-time", "max-world-size", "pvp", "simulation-distance", "spawn-animals", "spawn-monsters", "spawn-npcs", "spawn-protection",
	"view-distance",
}

func applyPackProperties(dir string, pack modpack.Pack, worldType string) error {
	changes := map[string]string{}
	for _, key := range packKeys {
		if value, ok := pack.Properties[key]; ok {
			changes[key] = value
		}
	}
	// el terreno de un mod no esta en el asistente: se respeta si no se eligio otro
	if levelType := pack.Properties["level-type"]; levelType != "" && worldType == properties.WorldTypeKeys()[0] {
		if _, known := properties.WorldTypeKey(strings.TrimSpace(properties.Unescape(levelType))); !known {
			changes["level-type"] = levelType
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return properties.Set(dir, changes)
}
