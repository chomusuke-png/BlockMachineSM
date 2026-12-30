// lee los modpacks de Modrinth (.mrpack) y de CurseForge (.zip) y arma con ellos
// un servidor. el archivo viene de afuera: no se confia en sus rutas, sus
// tamaños ni sus direcciones
package modpack

import (
	"archive/zip"
	"encoding/json"
	"io"
	"path"
	"slices"
	"strings"

	"minecraft-manager/internal/config"
	"minecraft-manager/internal/files"
	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/mods"
	"minecraft-manager/internal/properties"
)

const (
	CodeNotAPack    = "modpack.not_a_pack"
	CodeUnsafe      = "modpack.unsafe"
	CodeNoLoader    = "modpack.no_loader"
	CodeTooLarge    = "modpack.too_large"
	CodeDownload    = "modpack.download_failed"
	CodeNotExpected = "modpack.not_expected"
	CodeFailed      = "modpack.failed"
	CodeNoSpace     = "modpack.no_space"
)

const (
	maxIndexBytes = 16 << 20
	maxFiles      = 3000
	maxEntries    = 100_000
	maxTotalBytes = 20 << 30
	maxFileBytes  = config.TopMaxFileMB << 20
)

type Format string

const (
	Modrinth   Format = "modrinth"
	CurseForge Format = "curseforge"
)

type File struct {
	Path string   `json:"path"`
	URLs []string `json:"urls,omitempty"`
	Size int64    `json:"size"`
	SHA1 string   `json:"sha1,omitempty"`
	// Modrinth trae los dos
	SHA512   string `json:"sha512,omitempty"`
	Optional bool   `json:"optional,omitempty"`
	// ClientOnly es seguro cuando lo dice el pack. Guessed es que se dedujo: se
	// baja igual, desactivado, por si hacia falta
	ClientOnly bool `json:"clientOnly,omitempty"`
	Guessed    bool `json:"guessed,omitempty"`
	// Manual es que el autor no deja que otros programas lo bajen
	Manual  bool   `json:"manual,omitempty"`
	Title   string `json:"title,omitempty"`
	Page    string `json:"page,omitempty"`
	Project string `json:"project,omitempty"`
	Version string `json:"version,omitempty"`
	// nadie dijo si va en el servidor
	UnknownSide bool `json:"-"`
}

func (f File) Name() string { return path.Base(f.Path) }

// Skipped es lo que ni se baja
func (f File) Skipped(optional bool) bool {
	return f.ClientOnly && !f.Guessed || f.Optional && !optional
}

type Pack struct {
	Format        Format `json:"format"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loaderVersion"`
	MCVersion     string `json:"mcVersion"`
	Files         []File `json:"files"`
	// en este orden, y lo de la ultima pisa a lo de la primera
	Overrides []string `json:"overrides"`
	// lo que se copia del zip, sin contar las descargas
	Bytes int64 `json:"bytes"`
	// el server.properties que trae, con los valores tal como estan
	Properties map[string]string `json:"properties,omitempty"`
}

// Sites es lo que hace falta preguntar afuera para leer un pack
type Sites struct {
	// lo que puede pesar cada archivo
	MaxFileMB int
	// CurseForge dice que es cada archivo de los que el zip solo da el numero
	CurseForge func(ids []int) (map[int]File, error)
	// NotForServers recibe sha1. si falla se sigue sin eso
	NotForServers func(sha1s []string) (map[string]bool, error)
}

func Read(archivePath string, sites Sites) (Pack, error) {
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return Pack{}, i18n.Wrap(err, CodeNotAPack, nil)
	}
	defer archive.Close()
	if len(archive.File) > maxEntries {
		return Pack{}, i18n.NewError(CodeTooLarge, nil)
	}

	var pack Pack
	switch {
	case find(archive, "modrinth.index.json") != nil:
		pack, err = readModrinth(find(archive, "modrinth.index.json"))
	case find(archive, "manifest.json") != nil:
		pack, err = readCurseForge(find(archive, "manifest.json"), sites)
	default:
		err = i18n.NewError(CodeNotAPack, nil)
	}
	if err != nil {
		return Pack{}, err
	}
	if len(pack.Files) > maxFiles {
		return Pack{}, i18n.NewError(CodeTooLarge, nil)
	}
	if err := pack.check(sites.MaxFileMB); err != nil {
		return Pack{}, err
	}
	pack.guess(sites)

	overrides, err := pack.overrides(archive)
	if err != nil {
		return Pack{}, err
	}
	for _, each := range overrides {
		if each.to == "server.properties" {
			// el de la ultima carpeta gana, como con lo demas
			if data, err := content(each.file); err == nil {
				pack.Properties = map[string]string{}
				for _, entry := range properties.Parse(data) {
					pack.Properties[entry.Key] = entry.Value
				}
			}
		}
		if !reserved(each.to) {
			pack.Bytes += int64(each.file.UncompressedSize64)
		}
	}
	if pack.Bytes < 0 || pack.Bytes > maxTotalBytes || pack.Download(true) > maxTotalBytes {
		return Pack{}, i18n.NewError(CodeTooLarge, nil)
	}
	return pack, nil
}

// loaderVersion la deja sola: algunos packs le repiten la de Minecraft, como en
// "1.7.10-10.13.4.1614-1.7.10"
func loaderVersion(version, mcVersion string) string {
	return strings.TrimSuffix(strings.TrimPrefix(version, mcVersion+"-"), "-"+mcVersion)
}

// check deja las rutas limpias y saca lo que no se usa en un servidor
func (p *Pack) check(maxMB int) error {
	heaviest := File{}
	seen := map[string]bool{}
	kept := p.Files[:0]
	for _, file := range p.Files {
		cleaned, err := clean(file.Path)
		if err != nil {
			return err
		}
		if file.Size < 0 {
			return i18n.NewError(CodeTooLarge, nil)
		}
		file.Path = cleaned
		if reserved(cleaned) || seen[strings.ToLower(cleaned)] {
			continue
		}
		seen[strings.ToLower(cleaned)] = true
		if clientFolder(cleaned) {
			file.ClientOnly, file.Guessed, file.UnknownSide = true, false, false
		}
		// lo que no se baja no molesta. se dice el mas pesado, para que alcance con
		// subir el limite una vez
		if !file.Skipped(true) && file.Size > heaviest.Size {
			heaviest = file
		}
		kept = append(kept, file)
	}
	p.Files = kept
	return mods.CheckSize(heaviest.Name(), heaviest.Size, maxMB)
}

func (p *Pack) guess(sites Sites) {
	var unknown []string
	for _, file := range p.Files {
		if file.UnknownSide && file.SHA1 != "" {
			unknown = append(unknown, strings.ToLower(file.SHA1))
		}
	}
	if len(unknown) == 0 || sites.NotForServers == nil {
		return
	}
	found, err := sites.NotForServers(unknown)
	if err != nil {
		return
	}
	for i := range p.Files {
		if file := &p.Files[i]; file.UnknownSide && found[strings.ToLower(file.SHA1)] {
			file.ClientOnly, file.Guessed = true, true
		}
	}
}

// Download es lo que pesa lo que se baja
func (p Pack) Download(optional bool) int64 {
	var total int64
	for _, file := range p.Files {
		if !file.Skipped(optional) && !file.Manual {
			total += file.Size
		}
	}
	return total
}

func find(archive *zip.ReadCloser, name string) *zip.File {
	at := slices.IndexFunc(archive.File, func(file *zip.File) bool { return file.Name == name })
	if at < 0 {
		return nil
	}
	return archive.File[at]
}

func content(file *zip.File) ([]byte, error) {
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxIndexBytes+1))
	if err == nil && len(data) > maxIndexBytes {
		err = i18n.NewError(CodeTooLarge, nil)
	}
	return data, err
}

func decode(file *zip.File, target any) error {
	data, err := content(file)
	if err != nil {
		return i18n.Wrap(err, CodeNotAPack, nil)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return i18n.Wrap(err, CodeNotAPack, nil)
	}
	return nil
}

func clean(name string) (string, error) {
	cleaned, err := files.Clean(strings.ReplaceAll(name, `\`, "/"))
	if err != nil || cleaned == "." {
		return "", i18n.NewError(CodeUnsafe, i18n.Params{"file": name})
	}
	return cleaned, nil
}

// reserved es lo que maneja el panel o el instalador: que un pack lo traiga no
// puede cambiar como arranca el servidor, aceptar el EULA por nadie ni decidir quien
// entra y quien manda. las listas .txt son las de antes de la 1.7.6, y el servidor
// todavia las convierte
func reserved(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "instance.json", "instance.lock", "server.jar", "server.properties", "eula.txt",
		"ops.json", "ops.txt", "whitelist.json", "white-list.txt":
		return true
	}
	return strings.HasPrefix(name, "msm_") || strings.HasPrefix(name, ".msm")
}

func clientFolder(name string) bool {
	top, _, _ := strings.Cut(strings.ToLower(name), "/")
	return top == "resourcepacks" || top == "shaderpacks"
}

type override struct {
	file *zip.File
	to   string
}

func (p Pack) overrides(archive *zip.ReadCloser) ([]override, error) {
	var found []override
	for _, folder := range p.Overrides {
		for _, file := range archive.File {
			// un enlace simbolico no es un archivo normal, y podria llevar afuera
			inside, ok := strings.CutPrefix(strings.ReplaceAll(file.Name, `\`, "/"), folder+"/")
			if !ok || inside == "" || strings.HasSuffix(inside, "/") || !file.Mode().IsRegular() {
				continue
			}
			inside = path.Clean(inside)
			if path.IsAbs(inside) || inside == ".." || strings.HasPrefix(inside, "../") {
				return nil, i18n.NewError(CodeUnsafe, i18n.Params{"file": file.Name})
			}
			to, err := clean(inside)
			if err != nil {
				// un nombre que Windows no admite, casi siempre de un cache que quedo
				// de mas: no vale rechazar por eso todo el pack
				continue
			}
			if folder != serverOverrides && clientFolder(to) {
				continue
			}
			found = append(found, override{file, to})
		}
	}
	return found, nil
}
