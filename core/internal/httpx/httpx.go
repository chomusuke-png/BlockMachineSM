package httpx

import (
	"cmp"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"hash"
	"io"
	"minecraft-manager/internal/i18n"
	"net/http"
	"os"
	"strings"
	"time"

	"minecraft-manager/internal/logx"
)

// ErrNotFound distingue un 404 de un error de red: hay APIs que lo usan para
// decir que un listado esta vacio
var ErrNotFound = i18n.Static("la API respondió con estado 404")

func Download(url string, destinationPath string) error {
	return DownloadVerified(url, destinationPath, "", "")
}

func DownloadVerified(url, destinationPath, algo, expectedHex string) error {
	return DownloadLimited(url, destinationPath, algo, expectedHex, 0)
}

// DownloadLimited corta si pasa de max bytes: el tamaño que declara quien publica
// el archivo no es de fiar. cero es sin limite
func DownloadLimited(url, destinationPath, algo, expectedHex string, max int64) error {
	logx.Info("Descargando desde: %s", url)

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	stalled := time.AfterFunc(stallTimeout, func() { cancel(errStalled) })
	defer stalled.Stop()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return cmp.Or(context.Cause(ctx), err)
	}
	defer response.Body.Close()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return ErrNotFound
	default:
		return i18n.Errorf("el servidor respondió con estado %s", response.Status)
	}

	hasher, err := newHasher(algo)
	if err != nil {
		return err
	}

	// toma su nombre recien al final: si quedara a medias por un corte, la proxima
	// vez se daria por descargado sin haberlo comprobado
	partPath := destinationPath + ".part"
	outputFile, err := os.Create(partPath)
	if err != nil {
		return err
	}
	defer os.Remove(partPath)

	progressReader := &ProgressReader{
		Reader: limited(&watchedReader{response.Body, stalled}, max),
		Total:  response.ContentLength,
		Path:   destinationPath,
	}

	var writer io.Writer = outputFile
	if hasher != nil {
		writer = io.MultiWriter(outputFile, hasher)
	}

	_, copyErr := io.Copy(writer, progressReader)
	closeErr := outputFile.Close()
	if copyErr != nil {
		return cmp.Or(context.Cause(ctx), copyErr)
	}
	if closeErr != nil {
		return closeErr
	}

	logx.Success("\nDescarga completada.")

	if hasher != nil && expectedHex != "" {
		got := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(got, expectedHex) {
			return i18n.Errorf(
				"checksum %s no coincide (se esperaba %s, se obtuvo %s): archivo descartado, puede estar corrupto o alterado",
				algo, expectedHex, got,
			)
		}
		logx.Detail("Checksum %s verificado.", algo)
	}
	return os.Rename(partPath, destinationPath)
}

// no hay limite para el total, que depende de cada conexion, sino para estar sin
// recibir nada: si no, una que se cuelga deja la tarea sin terminar nunca
var stallTimeout = time.Minute

var errStalled = i18n.Static("la descarga dejó de avanzar")

type watchedReader struct {
	io.Reader
	stalled *time.Timer
}

func (w *watchedReader) Read(p []byte) (int, error) {
	n, err := w.Reader.Read(p)
	if n > 0 {
		w.stalled.Reset(stallTimeout)
	}
	return n, err
}

func limited(body io.Reader, max int64) io.Reader {
	if max <= 0 {
		return body
	}
	return &limitedReader{body, max}
}

type limitedReader struct {
	io.Reader
	left int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	n, err := l.Reader.Read(p)
	if l.left -= int64(n); l.left < 0 {
		return n, i18n.Static("la descarga pesa más de lo declarado")
	}
	return n, err
}

func newHasher(algo string) (hash.Hash, error) {
	switch algo {
	case "":
		return nil, nil
	case "sha1":
		return sha1.New(), nil
	case "sha256":
		return sha256.New(), nil
	case "sha512":
		return sha512.New(), nil
	default:
		return nil, i18n.Errorf("algoritmo de hash no soportado: %s", algo)
	}
}

func GetJSON(url string, target interface{}) error {
	httpClient := &http.Client{Timeout: 10 * time.Second}
	response, err := httpClient.Get(url)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if response.StatusCode != http.StatusOK {
		return i18n.Errorf("la API respondió con estado %d", response.StatusCode)
	}

	return json.NewDecoder(response.Body).Decode(target)
}

func GetXML(url string, target interface{}) error {
	httpClient := &http.Client{Timeout: 10 * time.Second}
	response, err := httpClient.Get(url)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return i18n.Errorf("la API respondió con estado %d", response.StatusCode)
	}

	return xml.NewDecoder(response.Body).Decode(target)
}

func GetText(url string) (string, error) {
	httpClient := &http.Client{Timeout: 10 * time.Second}
	response, err := httpClient.Get(url)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return "", i18n.Errorf("la petición falló con estado %d", response.StatusCode)
	}

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}
