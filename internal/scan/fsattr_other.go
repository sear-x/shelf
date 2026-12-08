//go:build !windows

package scan

import "io/fs"

func isLinkedDir(fi fs.FileInfo) bool {
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

func isHiddenOrSystem(fi fs.FileInfo) bool { return false }
