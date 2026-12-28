// el paquete private deja un archivo solo para quien corre el programa
package private

import (
	"os"

	"minecraft-manager/internal/files"
)

func WriteFile(path string, data []byte) error {
	// por si ya existia y lo podia leer cualquiera
	if _, err := os.Stat(path); err == nil {
		_ = Protect(path)
	}
	return files.WriteWith(path, data, 0600, Protect)
}
