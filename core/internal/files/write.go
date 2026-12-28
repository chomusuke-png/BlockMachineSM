package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Write reemplaza un archivo de una sola vez: si se corta la luz queda el de
// antes o el nuevo, nunca uno a medias
func Write(path string, data []byte) error {
	return WriteWith(path, data, 0644, nil)
}

// WriteWith llama a protect con el archivo todavia vacio, antes de que tenga algo
// que leer. mode solo vale si no existia
func WriteWith(path string, data []byte, mode fs.FileMode, protect func(path string) error) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		// si no, el enlace quedaria cambiado por un archivo
		path = real
	}
	existing, err := os.Stat(path)
	switch {
	case err == nil:
		mode = existing.Mode().Perm()
		// uno que alguien dejo como solo lectura no se cambia
		file, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		file.Close()
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}

	temporary, err := writeBeside(path, data, mode, existing, protect)
	if err == nil {
		if err = Rename(temporary, path); err == nil {
			return nil
		}
		_ = os.Remove(temporary)
	}
	if existing == nil {
		return err
	}
	// hay archivos que se pueden escribir pero no reemplazar, como uno suelto
	// montado en un contenedor
	return os.WriteFile(path, data, mode)
}

func writeBeside(path string, data []byte, mode fs.FileMode, existing fs.FileInfo, protect func(path string) error) (name string, err error) {
	file, err := os.CreateTemp(filepath.Dir(path), ".msm-*.tmp")
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	if existing != nil {
		keepOwner(file, existing)
	}
	if err := file.Chmod(mode); err != nil {
		return "", err
	}
	if protect != nil {
		// hay discos sin permisos, como un pendrive: ahi se guarda igual
		_ = protect(file.Name())
	}
	if _, err := file.Write(data); err != nil {
		return "", err
	}
	// sin esto el nombre nuevo puede llegar al disco antes que el contenido
	return file.Name(), file.Sync()
}
