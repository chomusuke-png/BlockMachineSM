package files

import (
	"io/fs"
	"os"
)

func keepOwner(*os.File, fs.FileInfo) {}
