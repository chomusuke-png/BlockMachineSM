package downloader

import (
	"bufio"
	"errors"
	"fmt"
	"minecraft-manager/internal/httpx"
	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/java"
	"minecraft-manager/internal/logx"
	"minecraft-manager/internal/prompt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	paperVersionsURL    = "https://fill.papermc.io/v3/projects/paper/versions"
	paperStableChannel  = "STABLE"
	paperServerDownload = "server:default"
	fabricLoadersURL    = "https://meta.fabricmc.net/v2/versions/loader"
	fabricInstallersURL = "https://meta.fabricmc.net/v2/versions/installer"
	forgePromotionsURL  = "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json"
)

func paperBuildsURL(mcVersion string) string {
	return fmt.Sprintf("%s/%s/builds", paperVersionsURL, mcVersion)
}

type Downloader struct {
	serverDir string
	javaPath  string
}

type DownloadResult struct {
	LoaderType    string
	MCVersion     string
	LoaderVersion string
	LaunchArgs    []string
	JavaPath      string
	JavaMajor     int
}

func New(serverDir string, javaPath string) *Downloader {
	return &Downloader{
		serverDir: serverDir,
		javaPath:  javaPath,
	}
}

func (d *Downloader) DownloadFile(url string, filename string) error {
	return d.DownloadFileVerified(url, filename, "", "")
}

func (d *Downloader) DownloadFileVerified(url, filename, algo, expectedHex string) error {
	if err := os.MkdirAll(d.serverDir, 0755); err != nil {
		return i18n.Errorf("error creando el directorio: %w", err)
	}

	return httpx.DownloadVerified(url, filepath.Join(d.serverDir, filename), algo, expectedHex)
}

func (d *Downloader) DownloadPaper(version string, build string) (string, error) {
	logx.Info("Descargando la build %s de Paper para %s...", build, version)

	var details PaperBuild
	if err := getJSON(fmt.Sprintf("%s/%s", paperBuildsURL(version), build), &details); err != nil {
		return "", i18n.Errorf("error obteniendo detalles del build %s: %w", build, err)
	}

	download, ok := details.Downloads[paperServerDownload]
	if !ok || download.URL == "" {
		return "", i18n.Errorf("la build %s de Paper no publica un jar de servidor", build)
	}

	if err := d.DownloadFileVerified(download.URL, "server.jar", "sha256", download.Checksums["sha256"]); err != nil {
		return "", err
	}
	return build, nil
}

func (d *Downloader) DownloadFabric(version string, loaderVersion string) (string, error) {
	logx.Info("Buscando el instalador de Fabric para %s...", version)

	var installers []FabricInstaller
	if err := getJSON(fabricInstallersURL, &installers); err != nil {
		return "", i18n.Errorf("error obteniendo los instaladores de Fabric: %w", err)
	}

	installerVersion := ""
	for _, installer := range installers {
		if installer.Stable {
			installerVersion = installer.Version
			break
		}
	}
	if installerVersion == "" {
		installerVersion = "1.0.0"
	}

	logx.Detail("Loader: %s | Instalador: %s", loaderVersion, installerVersion)

	jarDownloadURL := fmt.Sprintf(
		"https://meta.fabricmc.net/v2/versions/loader/%s/%s/%s/server/jar",
		version, loaderVersion, installerVersion,
	)

	if err := d.DownloadFile(jarDownloadURL, "server.jar"); err != nil {
		return "", err
	}
	return loaderVersion, nil
}

func forgeInstallerURL(fullVersion string) string {
	return fmt.Sprintf("https://maven.minecraftforge.net/net/minecraftforge/forge/%[1]s/forge-%[1]s-installer.jar", fullVersion)
}

func (d *Downloader) DownloadForge(version string, forgeVersion string) (string, []string, error) {
	logx.Info("Buscando el instalador de Forge %s para %s...", forgeVersion, version)

	fullVersion := fmt.Sprintf("%s-%s", version, forgeVersion)
	downloadURL := forgeInstallerURL(fullVersion)
	sidecar, err := httpx.GetText(downloadURL + ".sha1")
	if err != nil {
		// varias de la 1.7.10 a la 1.9.4 repiten la version de Minecraft al final
		repeated := fullVersion + "-" + version
		if found, repeatedErr := httpx.GetText(forgeInstallerURL(repeated) + ".sha1"); repeatedErr == nil {
			fullVersion, downloadURL, sidecar, err = repeated, forgeInstallerURL(repeated), found, nil
		}
	}

	sha1Hex := ""
	if err == nil {
		if fields := strings.Fields(sidecar); len(fields) > 0 {
			sha1Hex = fields[0]
		}
	} else {
		logx.Warn("No se pudo obtener el checksum del instalador de Forge, se descarga sin verificar: %v", err)
	}

	if err := d.DownloadFileVerified(downloadURL, forgeInstallerName, "sha1", sha1Hex); err != nil {
		return "", nil, i18n.Errorf("no se pudo descargar el instalador de Forge %s (¿existe esa versión para Minecraft %s?): %w", forgeVersion, version, err)
	}

	launchArgs, err := d.installForge(fullVersion)
	if err != nil {
		d.removeForgeInstaller()
		return "", nil, err
	}

	return forgeVersion, launchArgs, nil
}

const mojangManifestURL = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"

func mojangVersionDetails(version string) (MojangVersionDetails, error) {
	var manifest MojangManifest
	if err := getJSON(mojangManifestURL, &manifest); err != nil {
		return MojangVersionDetails{}, err
	}

	detailsURL, ok := mojangVersionURL(manifest, version)
	if !ok {
		return MojangVersionDetails{}, i18n.Errorf("la versión %s no figura en el manifest de Mojang", version)
	}

	var details MojangVersionDetails
	if err := getJSON(detailsURL, &details); err != nil {
		return MojangVersionDetails{}, err
	}
	return details, nil
}

func mojangVersionURL(manifest MojangManifest, version string) (string, bool) {
	for _, manifestVersion := range manifest.Versions {
		if manifestVersion.ID == version {
			return manifestVersion.URL, true
		}
	}
	return "", false
}

// A diferencia de la tabla interna no se desactualiza cuando Mojang sube de Java
func MojangJavaMajor(version string) (int, error) {
	details, err := mojangVersionDetails(version)
	if err != nil {
		return 0, err
	}
	if details.JavaVersion.MajorVersion == 0 {
		return 0, i18n.Errorf("Mojang no declara qué Java pide la %s", version)
	}
	return details.JavaVersion.MajorVersion, nil
}

func (d *Downloader) DownloadVanilla(version string) (string, error) {
	details, err := mojangVersionDetails(version)
	if err != nil {
		return "", err
	}

	serverJarURL := details.Downloads.Server.URL
	if serverJarURL == "" {
		return "", i18n.Errorf("no hay descarga de servidor disponible para %s", version)
	}

	if err := d.DownloadFileVerified(serverJarURL, "server.jar", "sha1", details.Downloads.Server.SHA1); err != nil {
		return "", err
	}
	return "", nil
}

const playitPinnedVersion = "v0.17.1"

// van fijos junto con la version: asi no se instala nada sin comprobar aunque
// GitHub no responda, ni si alguien cambia los archivos de ese release
var playitSHA256 = map[string]string{
	"playit-windows-x86_64.exe": "b2bcff05044d1b01f3d557e4fc9e8f4df4bf8fc328df3010380f82d9c7565684",
	"playit-linux-amd64":        "e78d463d93aa1e3ec36a06ded5a1f4fe879905fdceb865df8f4cef6124f8a555",
	"playit-linux-aarch64":      "cd3fa1cedac40a71d80a120e6353e08836308840340b58e659e8f25d00601f66",
}

func playitAssetName() (string, error) {
	switch runtime.GOOS {
	case "windows":
		return "playit-windows-x86_64.exe", nil
	case "linux":
		switch runtime.GOARCH {
		case "amd64":
			return "playit-linux-amd64", nil
		case "arm64":
			return "playit-linux-aarch64", nil
		default:
			return "", i18n.Errorf("playit no publica un binario para linux/%s", runtime.GOARCH)
		}
	default:
		return "", i18n.Errorf("descarga automática de playit no soportada en %s", runtime.GOOS)
	}
}

func (d *Downloader) DownloadPlayit(playitPath string) error {
	assetName, err := playitAssetName()
	if err != nil {
		return err
	}

	logx.Info("Descargando el agente de Playit.gg...")
	url := fmt.Sprintf(
		"https://github.com/playit-cloud/playit-agent/releases/download/%s/%s",
		playitPinnedVersion, assetName,
	)

	if dir := filepath.Dir(playitPath); dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return i18n.Errorf("error creando el directorio: %w", err)
		}
	}

	if err := httpx.DownloadVerified(url, playitPath, "sha256", playitSHA256[assetName]); err != nil {
		return err
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(playitPath, 0755); err != nil {
			return i18n.Errorf("no se pudo marcar '%s' como ejecutable: %w", playitPath, err)
		}
	}

	return nil
}

func (d *Downloader) PromptUser(reader *bufio.Reader) *DownloadResult {
	// el loader va primero para que la version se elija entre las que soporta
	cancelOption := len(Loaders) + 1

	i18n.Printf("\n[?] Tipo de servidor:\n")
	PrintLoaderOptions("  ", "")
	i18n.Printf("  %d) Cancelar\n", cancelOption)

	promptText := "\n" + prompt.MenuQuestion(cancelOption, "")
	loaderType, ok := prompt.Loop(reader, promptText, func(input string) (string, bool, string) {
		if input == strconv.Itoa(cancelOption) {
			return "", true, ""
		}
		if loader, isLoader := LoaderByChoice(input); isLoader {
			return loader, true, ""
		}
		return "", false, "Entrada incorrecta, reintente."
	})
	if !ok {
		logx.Error("\nNo se pudo leer la entrada. Cancelado.")
		return nil
	}
	if loaderType == "" {
		logx.Info("Cancelado.")
		return nil
	}

	version, err := ChooseMCVersion(reader, loaderType, "")
	if err != nil {
		if errors.Is(err, ErrCancelled) {
			logx.Info("Cancelado.")
		} else {
			logx.Error("\n%v", err)
		}
		return nil
	}

	chosenVersion, err := ChooseLoaderVersion(reader, loaderType, version, "")
	if err != nil {
		if errors.Is(err, ErrCancelled) {
			logx.Info("Cancelado.")
		} else {
			logx.Error("\n%v", err)
		}
		return nil
	}

	javaMajor := JavaMajorForVersion(version)
	if err := d.resolveJava(reader, loaderType, version, javaMajor); err != nil {
		logx.Error("\n%v", err)
		return nil
	}

	loaderVersion, launchArgs, err := d.Install(loaderType, version, chosenVersion)
	if err != nil {
		logx.Error("\nError instalando el servidor: %v", err)
		return nil
	}

	if len(launchArgs) > 0 {
		logx.Success("%s %s instalado (arranca con el comando guardado en instance.json).", loaderType, version)
	} else {
		logx.Success("'server.jar' instalado para la versión %s.", version)
	}

	return &DownloadResult{
		LoaderType:    loaderType,
		MCVersion:     version,
		LoaderVersion: loaderVersion,
		LaunchArgs:    launchArgs,
		JavaPath:      d.javaPath,
		JavaMajor:     javaMajor,
	}
}

func (d *Downloader) resolveJava(reader *bufio.Reader, loaderType, mcVersion string, javaMajor int) error {
	requirement := java.RequireFor(loaderType, mcVersion).WithMojangMinimum(javaMajor)
	resolved, err := java.Resolve(reader, requirement, d.javaPath)
	if err != nil {
		return err
	}
	d.javaPath = resolved
	return nil
}

// Si no puede, avisa y devuelve 0 para que el requisito salga de la tabla
// interna, que es lo que se usaba antes: sin conexion no se bloquea nada
func JavaMajorForVersion(version string) int {
	major, err := MojangJavaMajor(version)
	if err != nil {
		logx.Warn("No se pudo consultar a Mojang qué Java pide %s, se usa la tabla interna: %v", version, err)
		return 0
	}
	return major
}

func getJSON(url string, target interface{}) error {
	return httpx.GetJSON(url, target)
}
