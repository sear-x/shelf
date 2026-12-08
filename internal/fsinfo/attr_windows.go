//go:build windows

package fsinfo

import (
	"io/fs"
	"syscall"
)

const (
	attrHidden       = 0x2
	attrSystem       = 0x4
	attrDirectory    = 0x10
	attrReparsePoint = 0x400
)

func winAttrs(fi fs.FileInfo) (uint32, bool) {
	if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok {
		return d.FileAttributes, true
	}
	return 0, false
}

// IsLinkedDir reports whether an entry is a junction or a symlink to a folder.
// Shelf never enters or counts these, so it cannot loop or double-count.
// (Reparse-point files such as OneDrive placeholders are still counted as files.)
func IsLinkedDir(fi fs.FileInfo) bool {
	if a, ok := winAttrs(fi); ok {
		return a&attrReparsePoint != 0 && a&attrDirectory != 0
	}
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// IsReparse reports any reparse point: junctions, symlinks, and placeholder files
// such as OneDrive cloud-only files. Shelf never moves or recycles through these.
func IsReparse(fi fs.FileInfo) bool {
	if a, ok := winAttrs(fi); ok {
		return a&attrReparsePoint != 0
	}
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// IsHiddenOrSystem reports Windows hidden/system items.
func IsHiddenOrSystem(fi fs.FileInfo) bool {
	a, ok := winAttrs(fi)
	return ok && a&(attrHidden|attrSystem) != 0
}
