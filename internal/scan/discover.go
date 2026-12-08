package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Entry is a candidate project folder found directly under a root.
type Entry struct {
	Name    string
	Path    string
	Root    string
	ModTime time.Time
}

// Discover lists the direct subfolders of each root. Junctions, symlinks, hidden,
// system and dot-folders are skipped. A missing root is reported, not fatal.
func Discover(roots []string) ([]Entry, []error) {
	var (
		out  []Entry
		errs []error
		seen = map[string]bool{}
	)
	for _, root := range roots {
		root = filepath.Clean(root)
		dirents, err := os.ReadDir(root)
		if err != nil {
			errs = append(errs, fmt.Errorf("read root %s: %w", root, err))
			continue
		}
		for _, d := range dirents {
			name := d.Name()
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
				continue
			}
			fi, err := d.Info()
			if err != nil || !fi.IsDir() || isLinkedDir(fi) || isHiddenOrSystem(fi) {
				continue
			}
			p := filepath.Join(root, name)
			if seen[PathKey(p)] {
				continue
			}
			seen[PathKey(p)] = true
			out = append(out, Entry{Name: name, Path: p, Root: root, ModTime: fi.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, errs
}
