//go:build !windows

package fsinfo

import "io/fs"

// IsLinkedDir reports whether an entry is a symlink (or other irregular entry).
func IsLinkedDir(fi fs.FileInfo) bool {
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// IsReparse reports whether an entry is a symlink (or other irregular entry).
func IsReparse(fi fs.FileInfo) bool {
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// IsHiddenOrSystem is always false outside Windows.
func IsHiddenOrSystem(fi fs.FileInfo) bool { return false }
