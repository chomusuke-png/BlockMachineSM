package modsites

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"minecraft-manager/internal/i18n"
)

const (
	curseModpacks  = 4471
	cursePackClass = "modpacks"
	// lo que se pide de una vez cuando un modpack trae cientos de mods
	batchSize = 100
)

type PackHit struct {
	Project
	Loaders   []string
	MCVersion string
}

// PackSite es un sitio visto como lugar de donde sacar modpacks: a diferencia de
// los mods, no se filtran por la version de un servidor que todavia no existe
type PackSite interface {
	SearchPacks(text string, page int) (packs []PackHit, more bool, err error)
	PackVersions(project string, page int) (versions []Version, more bool, err error)
	PackVersion(project, id string) (Version, error)
	Fetch(file File, destination string) error
	ValidID(id string) bool
}

func (m *Modrinth) SearchPacks(text string, page int) ([]PackHit, bool, error) {
	query := url.Values{
		"facets": {asJSON([][]string{{"project_type:modpack"}, {"server_side!=unsupported"}})},
		"index":  {"downloads"}, "limit": {strconv.Itoa(PageSize)}, "offset": {strconv.Itoa(page * PageSize)},
	}
	if text != "" {
		query.Set("query", text)
		query.Set("index", "relevance")
	}
	var found struct {
		Hits []struct {
			ID          string   `json:"project_id"`
			Slug        string   `json:"slug"`
			Title       string   `json:"title"`
			Description string   `json:"description"`
			Author      string   `json:"author"`
			Icon        string   `json:"icon_url"`
			Downloads   int64    `json:"downloads"`
			Categories  []string `json:"categories"`
			Versions    []string `json:"versions"`
			Server      string   `json:"server_side"`
		} `json:"hits"`
		Total int `json:"total_hits"`
	}
	if err := m.get("/search", query, &found); err != nil {
		return nil, false, err
	}
	packs := make([]PackHit, 0, len(found.Hits))
	for _, hit := range found.Hits {
		if hit.Server == "unsupported" {
			continue
		}
		pack := PackHit{Project: Project{
			ID: hit.ID, Slug: hit.Slug, Title: hit.Title, Description: hit.Description, Author: hit.Author,
			Icon: m.icon(hit.Icon), Page: "https://modrinth.com/modpack/" + url.PathEscape(hit.Slug), Downloads: hit.Downloads,
		}}
		for _, loader := range curseLoaderNames {
			if slices.Contains(hit.Categories, loader) {
				pack.Loaders = append(pack.Loaders, loader)
			}
		}
		if len(hit.Versions) > 0 {
			pack.MCVersion = hit.Versions[len(hit.Versions)-1]
		}
		packs = append(packs, pack)
	}
	return packs, (page+1)*PageSize < found.Total, nil
}

func (m *Modrinth) PackVersions(project string, page int) ([]Version, bool, error) {
	var found []modrinthVersion
	if err := m.get("/project/"+url.PathEscape(project)+"/version", url.Values{"include_changelog": {"false"}}, &found); err != nil {
		return nil, false, err
	}
	first := min(page*PageSize, len(found))
	last := min(first+PageSize, len(found))
	versions := make([]Version, 0, last-first)
	for _, version := range found[first:last] {
		versions = append(versions, version.pack())
	}
	return versions, last < len(found), nil
}

func (m *Modrinth) PackVersion(project, id string) (Version, error) {
	var found modrinthVersion
	err := m.get("/project/"+url.PathEscape(project)+"/version/"+url.PathEscape(id), nil, &found)
	return found.pack(), err
}

func (v modrinthVersion) pack() Version {
	version := v.version(Target{})
	version.MCVersions = v.GameVersions
	return version
}

// NotForServers dice cuales de estos archivos no van en un servidor segun su
// pagina. los que Modrinth no conoce no salen
func (m *Modrinth) NotForServers(sha1s []string) (map[string]bool, error) {
	projects := map[string]string{}
	for chunk := range slices.Chunk(sha1s, batchSize) {
		found := map[string]struct {
			Project string `json:"project_id"`
		}{}
		if err := postJSON(m.http, m.API+"/version_files", map[string]any{"hashes": chunk, "algorithm": "sha1"}, http.Header{}, &found); err != nil {
			return nil, err
		}
		for hash, version := range found {
			projects[strings.ToLower(hash)] = version.Project
		}
	}
	ids := []string{}
	for _, id := range projects {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	unsupported := map[string]bool{}
	for chunk := range slices.Chunk(ids, batchSize) {
		var found []struct {
			ID     string `json:"id"`
			Server string `json:"server_side"`
		}
		if err := m.get("/projects", url.Values{"ids": {asJSON(chunk)}}, &found); err != nil {
			return nil, err
		}
		for _, project := range found {
			unsupported[project.ID] = project.Server == "unsupported"
		}
	}
	result := map[string]bool{}
	for hash, project := range projects {
		if unsupported[project] {
			result[hash] = true
		}
	}
	return result, nil
}

func (c *CurseForge) SearchPacks(text string, page int) ([]PackHit, bool, error) {
	query := url.Values{
		"gameId": {strconv.Itoa(curseMinecraft)}, "classId": {strconv.Itoa(curseModpacks)},
		"sortField": {strconv.Itoa(curseSortDownloads)}, "sortOrder": {"desc"},
		"pageSize": {strconv.Itoa(PageSize)}, "index": {strconv.Itoa(page * PageSize)},
	}
	if text != "" {
		query.Set("searchFilter", text)
	}
	var found struct {
		Data []struct {
			curseMod
			Latest []struct {
				MCVersion string `json:"gameVersion"`
				Loader    int    `json:"modLoader"`
			} `json:"latestFilesIndexes"`
		} `json:"data"`
		Pagination cursePagination `json:"pagination"`
	}
	if err := c.get("/mods/search", query, &found); err != nil {
		return nil, false, err
	}
	packs := make([]PackHit, len(found.Data))
	for i, mod := range found.Data {
		packs[i] = PackHit{Project: c.project(mod.curseMod)}
		if mod.Links.Website == "" {
			packs[i].Page = "https://www.curseforge.com/minecraft/" + cursePackClass + "/" + url.PathEscape(mod.Slug)
		}
		if len(mod.Latest) > 0 {
			packs[i].MCVersion = mod.Latest[0].MCVersion
			for name, id := range curseLoaderIDs {
				if id == mod.Latest[0].Loader {
					packs[i].Loaders = []string{name}
				}
			}
		}
	}
	return packs, found.Pagination.more(), nil
}

func (f curseFile) pack(page string) Version {
	version := f.version(page, Target{})
	for _, tag := range f.GameVersions {
		if tag != "" && tag[0] >= '0' && tag[0] <= '9' {
			version.MCVersions = append(version.MCVersions, tag)
		}
	}
	return version
}

func (c *CurseForge) PackVersions(project string, page int) ([]Version, bool, error) {
	mod, err := c.mod(project)
	if err != nil {
		return nil, false, err
	}
	var found struct {
		Data       []curseFile     `json:"data"`
		Pagination cursePagination `json:"pagination"`
	}
	query := url.Values{"pageSize": {strconv.Itoa(curseFilesPage)}, "index": {strconv.Itoa(page * curseFilesPage)}}
	if err := c.get("/mods/"+url.PathEscape(project)+"/files", query, &found); err != nil {
		return nil, false, err
	}
	versions := []Version{}
	for _, file := range found.Data {
		if !file.ServerPack {
			versions = append(versions, file.pack(mod.page()))
		}
	}
	slices.SortStableFunc(versions, func(a, b Version) int { return b.Date.Compare(a.Date) })
	return versions, found.Pagination.more(), nil
}

func (c *CurseForge) PackVersion(project, id string) (Version, error) {
	return c.Version(project, id, Target{})
}

// CurseFile es un archivo de los que un modpack nombra solo por su numero
type CurseFile struct {
	Project, ID int
	Title       string
	Page        string
	Name        string
	URL         string
	SHA1        string
	Size        int64
	Class       int
	// lo que el autor marco al subirlo. sin ninguno de los dos no se sabe
	Client, Server bool
}

const (
	CurseClassMods      = curseMods
	CurseClassDatapacks = 6945
)

func (c *CurseForge) post(path string, body, target any) error {
	err := postJSON(c.http, c.API+path, body, http.Header{"X-Api-Key": {c.Key()}}, target)
	if err == errForbidden {
		return ErrCurseForgeKey
	}
	return err
}

// Files no devuelve los que ya no estan publicados
func (c *CurseForge) Files(ids []int) (map[int]CurseFile, error) {
	files := map[int]CurseFile{}
	projects := []int{}
	for chunk := range slices.Chunk(ids, batchSize) {
		var found struct {
			Data []curseFile `json:"data"`
		}
		if err := c.post("/mods/files", map[string]any{"fileIds": chunk}, &found); err != nil {
			return nil, err
		}
		for _, file := range found.Data {
			entry := CurseFile{
				Project: file.Mod, ID: file.ID, Name: file.Name, URL: file.URL, Size: file.Size, SHA1: file.version("", Target{}).File.hash,
				Client: slices.Contains(file.GameVersions, "Client"), Server: slices.Contains(file.GameVersions, "Server"),
			}
			files[file.ID] = entry
			if !slices.Contains(projects, file.Mod) {
				projects = append(projects, file.Mod)
			}
		}
	}
	mods := map[int]curseMod{}
	for chunk := range slices.Chunk(projects, batchSize) {
		var found struct {
			Data []curseMod `json:"data"`
		}
		if err := c.post("/mods", map[string]any{"modIds": chunk}, &found); err != nil {
			return nil, err
		}
		for _, mod := range found.Data {
			mods[mod.ID] = mod
		}
	}
	for id, file := range files {
		mod, known := mods[file.Project]
		file.Title, file.Class = cmp.Or(mod.Name, file.Name), cmp.Or(mod.Class, curseMods)
		if known {
			file.Page = mod.page() + "/files/" + strconv.Itoa(file.ID)
		}
		files[id] = file
	}
	return files, nil
}

// FetchURL baja uno de los que da Files
func (c *CurseForge) FetchURL(address, sha1, destination string) error {
	if sha1 == "" {
		return i18n.Errorf("el sitio devolvió una descarga que no se puede verificar: %s", address)
	}
	return fetch(File{URL: address, algo: "sha1", hash: sha1}, c.CDN, destination)
}
