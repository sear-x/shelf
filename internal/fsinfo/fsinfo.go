// Package fsinfo answers read-only questions about paths: is it a junction or link,
// is it hidden, does it stay inside a base folder. Nothing here changes the disk.
package fsinfo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrLinked means a path or one of its parent folders is a junction or symbolic link.
var ErrLinked = errors.New("path goes through a junction or link")

// ErrOutside means a path is not inside the folder it must stay in.
var ErrOutside = errors.New("path is outside the allowed folder")

// Key normalizes a path for comparisons (Windows paths are case-insensitive).
func Key(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

// Inside reports whether p is base itself or somewhere below it.
func Inside(base, p string) bool {
	b, q := Key(base), Key(p)
	if b == q {
		return true
	}
	return strings.HasPrefix(q, strings.TrimRight(b, `\/`)+string(filepath.Separator))
}

// StrictlyInside reports whether p is below base (and not base itself).
func StrictlyInside(base, p string) bool {
	return Key(base) != Key(p) && Inside(base, p)
}

// CheckNoLinks verifies that target is inside base and that neither base nor any
// folder between base and target (target included) is a junction or symbolic link.
// Every component must exist.
func CheckNoLinks(base, target string) error {
	base, target = filepath.Clean(base), filepath.Clean(target)
	if !Inside(base, target) {
		return ErrOutside
	}
	rel, err := filepath.Rel(base, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ErrOutside
	}
	cur := base
	parts := []string{}
	if rel != "." {
		parts = strings.Split(rel, string(filepath.Separator))
	}
	for i := -1; i < len(parts); i++ {
		if i >= 0 {
			cur = filepath.Join(cur, parts[i])
		}
		fi, err := os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("check %s: %w", cur, err)
		}
		if IsReparse(fi) {
			return fmt.Errorf("%s: %w", cur, ErrLinked)
		}
	}
	return nil
}

// IsPlainName reports whether name is a single file or folder name that cannot
// escape its folder: no separators, no "..", no drive or stream colon.
func IsPlainName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	if strings.ContainsAny(name, `/\:`+"\x00") {
		return false
	}
	return filepath.Base(name) == name
}
