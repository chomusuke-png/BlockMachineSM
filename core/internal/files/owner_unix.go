//go:build !windows

package files

import (
	"io/fs"
	"os"
	"syscall"
)

// con "sudo msm" el archivo quedaria de root, y el panel no lo podria leer
func keepOwner(file *os.File, existing fs.FileInfo) {
	if owner, ok := existing.Sys().(*syscall.Stat_t); ok {
		_ = file.Chown(int(owner.Uid), int(owner.Gid))
	}
}
