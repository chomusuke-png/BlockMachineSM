package modpack

import (
	"archive/zip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"minecraft-manager/internal/i18n"
)

const serverOverrides = "server-overrides"

// los unicos sitios de donde el formato de Modrinth deja bajar
var modrinthHosts = []string{"cdn.modrinth.com", "github.com", "raw.githubusercontent.com", "gitlab.com"}

func readModrinth(index *zip.File) (Pack, error) {
	var body struct {
		Game    string `json:"game"`
		Name    string `json:"name"`
		Version string `json:"versionId"`
		Files   []struct {
			Path   string `json:"path"`
			Hashes struct {
				SHA1   string `json:"sha1"`
				SHA512 string `json:"sha512"`
			} `json:"hashes"`
			Env *struct {
				Server string `json:"server"`
			} `json:"env"`
			Downloads []string `json:"downloads"`
			Size      int64    `json:"fileSize"`
		} `json:"files"`
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := decode(index, &body); err != nil {
		return Pack{}, err
	}
	pack := Pack{
		Format: Modrinth, Name: strings.TrimSpace(body.Name), Version: body.Version,
		MCVersion: body.Dependencies["minecraft"], Overrides: []string{"overrides", serverOverrides},
	}
	for dependency, loader := range map[string]string{"fabric-loader": "fabric", "quilt-loader": "quilt", "forge": "forge", "neoforge": "neoforge"} {
		if version := body.Dependencies[dependency]; version != "" {
			pack.Loader, pack.LoaderVersion = loader, version
		}
	}
	if pack.Loader == "" || pack.MCVersion == "" {
		return Pack{}, i18n.NewError(CodeNoLoader, nil)
	}
	pack.LoaderVersion = loaderVersion(pack.LoaderVersion, pack.MCVersion)
	for _, each := range body.Files {
		file := File{Path: each.Path, Size: each.Size, SHA1: each.Hashes.SHA1, SHA512: each.Hashes.SHA512, UnknownSide: each.Env == nil}
		if each.Env != nil {
			file.ClientOnly = each.Env.Server == "unsupported"
			file.Optional = each.Env.Server == "optional"
		}
		for _, address := range each.Downloads {
			if allowedURL(address) {
				file.URLs = append(file.URLs, address)
			}
		}
		if !file.ClientOnly && (len(file.URLs) == 0 || file.SHA512 == "" && file.SHA1 == "") {
			return Pack{}, i18n.NewError(CodeUnsafe, i18n.Params{"file": each.Path})
		}
		if len(file.URLs) > 0 {
			file.Project, file.Version = modrinthOrigin(file.URLs[0])
		}
		pack.Files = append(pack.Files, file)
	}
	return pack, nil
}

func allowedURL(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && parsed.Scheme == "https" && parsed.User == nil && slices.Contains(modrinthHosts, strings.ToLower(parsed.Host))
}

// de https://cdn.modrinth.com/data/PROYECTO/versions/VERSION/archivo.jar
func modrinthOrigin(address string) (project, version string) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host != "cdn.modrinth.com" {
		return "", ""
	}
	parts := strings.Split(parsed.Path, "/")
	if len(parts) == 6 && parts[1] == "data" && parts[3] == "versions" {
		return parts[2], parts[4]
	}
	return "", ""
}

func readCurseForge(manifest *zip.File, sites Sites) (Pack, error) {
	var body struct {
		Minecraft struct {
			Version string `json:"version"`
			Loaders []struct {
				ID      string `json:"id"`
				Primary bool   `json:"primary"`
			} `json:"modLoaders"`
		} `json:"minecraft"`
		Type    string `json:"manifestType"`
		Name    string `json:"name"`
		Version string `json:"version"`
		Files   []struct {
			Project  int   `json:"projectID"`
			File     int   `json:"fileID"`
			Required *bool `json:"required"`
		} `json:"files"`
		Overrides string `json:"overrides"`
	}
	if err := decode(manifest, &body); err != nil {
		return Pack{}, err
	}
	// otros programas tambien usan ese nombre para lo suyo
	if body.Type != "minecraftModpack" {
		return Pack{}, i18n.NewError(CodeNotAPack, nil)
	}
	pack := Pack{Format: CurseForge, Name: strings.TrimSpace(body.Name), Version: body.Version, MCVersion: body.Minecraft.Version}
	if body.Overrides != "" {
		pack.Overrides = []string{strings.Trim(strings.ReplaceAll(body.Overrides, `\`, "/"), "/")}
	}
	for i, loader := range body.Minecraft.Loaders {
		if i > 0 && !loader.Primary {
			continue
		}
		pack.Loader, pack.LoaderVersion, _ = strings.Cut(loader.ID, "-")
		pack.LoaderVersion = loaderVersion(pack.LoaderVersion, pack.MCVersion)
	}
	if !slices.Contains([]string{"forge", "neoforge", "fabric", "quilt"}, pack.Loader) || pack.LoaderVersion == "" || pack.MCVersion == "" {
		return Pack{}, i18n.NewError(CodeNoLoader, nil)
	}
	if len(body.Files) > maxFiles {
		return Pack{}, i18n.NewError(CodeTooLarge, nil)
	}
	if len(body.Files) == 0 {
		return pack, nil
	}
	ids := make([]int, len(body.Files))
	for i, each := range body.Files {
		ids[i] = each.File
	}
	found, err := sites.CurseForge(ids)
	if err != nil {
		return Pack{}, err
	}
	for _, each := range body.Files {
		file, known := found[each.File]
		if !known {
			// ya no esta publicado: se sigue sin el, y al final se avisa cual falta
			number := strconv.Itoa(each.Project)
			file = File{Path: "mods/" + number + "-" + strconv.Itoa(each.File) + ".jar", Manual: true, Title: number, Page: "https://www.curseforge.com/projects/" + number}
		}
		file.Optional = each.Required != nil && !*each.Required
		pack.Files = append(pack.Files, file)
	}
	return pack, nil
}
