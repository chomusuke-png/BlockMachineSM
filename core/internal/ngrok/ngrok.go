package ngrok

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"minecraft-manager/internal/i18n"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"minecraft-manager/internal/httpx"
	"minecraft-manager/internal/logx"
)

const version = "3.39.17"

// cada archivo tiene su propia direccion, que sale con su checksum en
// https://dl.equinox.io/ngrok/ngrok-v3/stable/archive. la de la ultima version
// no sirve: su contenido cambia y no habria contra que compararlo
var assets = map[string]struct{ id, sha256 string }{
	"windows-amd64": {"bUMDy4i8irm", "b0d75fede4c1fa52bfe0b258b7d86ed0a950d3579f5f4bc9d920fee7a6cb0ff7"},
	"windows-arm64": {"aarGc7MxYgz", "9b4025569a5fb1adedbff06ff894e497672eaecbb8fd27d011db4714313c521a"},
	"linux-amd64":   {"dmsoTrA1xUp", "a634e9521e671a84e8569d306ff173a00046d9739137859102199892793466c5"},
	"linux-arm64":   {"77NzevSjSdE", "9434d73040cd23dfb95affd89d46cd1c3ffa074835e6e022df267cb4431cff1d"},
}

func Download(ngrokPath string) error {
	platform := runtime.GOOS + "-" + runtime.GOARCH
	asset, ok := assets[platform]
	if !ok {
		return i18n.Errorf("ngrok no publica un binario para %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	url := fmt.Sprintf("https://bin.equinox.io/a/%s/ngrok-v3-%s-%s.zip", asset.id, version, platform)

	logx.Info("Descargando ngrok...")

	if dir := filepath.Dir(ngrokPath); dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return i18n.Errorf("error creando el directorio: %w", err)
		}
	}

	tmpFile, err := os.CreateTemp("", "ngrok-download-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	if err := httpx.DownloadVerified(url, tmpPath, "sha256", asset.sha256); err != nil {
		return err
	}

	if err := extractFirstFileFromZip(tmpPath, ngrokPath); err != nil {
		return i18n.Errorf("no se pudo extraer ngrok: %w", err)
	}

	return nil
}

func extractFirstFileFromZip(archivePath, destPath string) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()

	if len(reader.File) == 0 {
		return i18n.Errorf("zip vacío")
	}

	src, err := reader.File[0].Open()
	if err != nil {
		return err
	}
	defer src.Close()

	// recien al final toma su nombre: un corte no deja uno a medias
	partPath := destPath + ".part"
	_ = os.Remove(partPath)
	dst, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0755)
	if err != nil {
		return err
	}
	defer os.Remove(partPath)
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(partPath, destPath)
}

type Tunnel struct {
	cmd       *exec.Cmd
	logFile   *os.File
	PublicURL string
}

func Start(instanceDir, ngrokPath, authToken string, localPort int) (*Tunnel, error) {
	if authToken == "" {
		return nil, i18n.Errorf(
			"falta ngrok_authtoken en config.json (consigue uno en https://dashboard.ngrok.com/get-started/your-authtoken)",
		)
	}

	absPath, err := filepath.Abs(ngrokPath)
	if err != nil {
		return nil, err
	}

	webPort, err := freePort()
	if err != nil {
		return nil, i18n.Errorf("no se pudo reservar un puerto para la API local de ngrok: %w", err)
	}

	configPath := filepath.Join(instanceDir, "ngrok.yml")
	configContent := fmt.Sprintf("version: \"3\"\nagent:\n  web_addr: 127.0.0.1:%d\n", webPort)
	if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
		return nil, err
	}

	cmd := exec.Command(
		absPath, "tcp", strconv.Itoa(localPort),
		"--authtoken", authToken,
		"--config", configPath,
	)
	cmd.Dir = instanceDir

	logFile, logErr := os.OpenFile(filepath.Join(instanceDir, "ngrok.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if logErr != nil {
		logx.Warn("No se pudo abrir ngrok.log: %v", logErr)
	} else {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	if err := cmd.Start(); err != nil {
		if logFile != nil {
			logFile.Close()
		}
		return nil, i18n.Errorf("error al lanzar ngrok: %w", err)
	}

	publicURL, err := waitForPublicURL(webPort, 20*time.Second)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		if logFile != nil {
			logFile.Close()
		}
		return nil, err
	}

	return &Tunnel{cmd: cmd, logFile: logFile, PublicURL: publicURL}, nil
}

func (t *Tunnel) Stop() {
	if t == nil || t.cmd == nil || t.cmd.Process == nil {
		return
	}
	logx.Info("Cerrando ngrok...")
	t.cmd.Process.Kill()
	t.cmd.Wait()
	if t.logFile != nil {
		t.logFile.Close()
	}
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

type ngrokEndpointsResponse struct {
	Endpoints []struct {
		URL string `json:"url"`
	} `json:"endpoints"`
}

func waitForPublicURL(webPort int, timeout time.Duration) (string, error) {
	client := &http.Client{Timeout: 2 * time.Second}
	apiURL := fmt.Sprintf("http://127.0.0.1:%d/api/endpoints", webPort)
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		resp, err := client.Get(apiURL)
		if err == nil {
			var parsed ngrokEndpointsResponse
			decodeErr := json.NewDecoder(resp.Body).Decode(&parsed)
			resp.Body.Close()
			if decodeErr == nil && len(parsed.Endpoints) > 0 && parsed.Endpoints[0].URL != "" {
				return parsed.Endpoints[0].URL, nil
			}
		}
		time.Sleep(400 * time.Millisecond)
	}

	return "", i18n.Errorf("ngrok no levantó el túnel a tiempo (revisa ngrok.log en la instancia)")
}
