//go:build windows

package scan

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

// isLinkedDir reports whether an entry is a junction or a symlink to a folder.
// Shelf never enters or counts these, so it cannot loop or double-count.
// (Reparse-point files such as OneDrive placeholders are still counted as files.)
func isLinkedDir(fi fs.FileInfo) bool {
	if a, ok := winAttrs(fi); ok {
		return a&attrReparsePoint != 0 && a&attrDirectory != 0
	}
	return fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

// isHiddenOrSystem reports Windows hidden/system folders, which are not treated as projects.
func isHiddenOrSystem(fi fs.FileInfo) bool {
	a, ok := winAttrs(fi)
	return ok && a&(attrHidden|attrSystem) != 0
}
