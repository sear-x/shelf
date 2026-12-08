package scan

import (
	"io/fs"

	"shelf/internal/fsinfo"
)

// isLinkedDir reports junctions and folder symlinks, which the scanner never enters.
func isLinkedDir(fi fs.FileInfo) bool { return fsinfo.IsLinkedDir(fi) }

// isHiddenOrSystem reports Windows hidden/system folders, which are not treated as projects.
func isHiddenOrSystem(fi fs.FileInfo) bool { return fsinfo.IsHiddenOrSystem(fi) }
