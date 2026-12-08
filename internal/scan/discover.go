package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Entry is a candidate project folder: a direct subfolder of a root, or an extra project.
type Entry struct {
	Name    string
	Path    string
	Root    string
	Extra   bool
	ModTime time.Time
}

// Discover lists the direct subfolders of each root, plus each extra project folder.
// Junctions, symlinks, hidden, system and dot-folders are skipped. A missing root or
// extra is reported, not fatal.
func Discover(roots, extras []string) ([]Entry, []error) {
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
	for _, p := range extras {
		p = filepath.Clean(p)
		if seen[PathKey(p)] {
			continue // already listed under a root
		}
		fi, err := os.Lstat(p)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("extra project %s: %w", p, err))
			continue
		case !fi.IsDir() || isLinkedDir(fi):
			errs = append(errs, fmt.Errorf("extra project %s is not a plain folder", p))
			continue
		}
		seen[PathKey(p)] = true
		out = append(out, Entry{Name: filepath.Base(p), Path: p, Root: filepath.Dir(p), Extra: true, ModTime: fi.ModTime()})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, errs
}
