package organize

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"shelf/internal/fsinfo"
)

// RecentWindow is how new a file must be to be left alone by default (it may still be
// in use, or the user may not have looked at it yet).
const RecentWindow = 24 * time.Hour

// Item is one file the plan would move.
type Item struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	ModTime  time.Time `json:"modTime"`
	Category string    `json:"category"`
	Dest     string    `json:"dest"` // relative to the root, e.g. Documents\report (1).pdf
}

// Skip is a file the plan leaves alone, and why.
type Skip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Plan is a dry-run preview. Nothing is moved until Apply.
type Plan struct {
	ID            string    `json:"id"`
	Root          string    `json:"root"`
	Created       time.Time `json:"created"`
	IncludeRecent bool      `json:"includeRecent"`
	Items         []Item    `json:"items"`
	Skipped       []Skip    `json:"skipped"`
}

// Skip reasons.
const (
	ReasonRecent  = "changed in the last 24 hours"
	ReasonPartial = "unfinished download"
	ReasonHidden  = "hidden or system file"
	ReasonLinked  = "link or cloud placeholder"
	ReasonBadName = "unusual file name"
)

// ErrBadRoot means the Downloads folder is missing, not a folder, or a junction.
var ErrBadRoot = errors.New("downloads folder is not usable")

// CheckRoot verifies root is an existing, real folder (not a junction or link).
func CheckRoot(root string) error {
	if root == "" || !filepath.IsAbs(root) {
		return fmt.Errorf("%q: %w", root, ErrBadRoot)
	}
	fi, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("%s: %w (%v)", root, ErrBadRoot, err)
	}
	if !fi.IsDir() || fsinfo.IsReparse(fi) {
		return fmt.Errorf("%s is not a plain folder: %w", root, ErrBadRoot)
	}
	return nil
}

// MakePlan previews sorting the files directly inside root. Folders are never touched.
func MakePlan(root string, now time.Time, includeRecent bool) (*Plan, error) {
	root = filepath.Clean(root)
	if err := CheckRoot(root); err != nil {
		return nil, err
	}
	dirents, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", root, err)
	}
	p := &Plan{ID: newID(), Root: root, Created: now, IncludeRecent: includeRecent, Items: []Item{}, Skipped: []Skip{}}
	taken := map[string]map[string]bool{} // category -> lowercase names in use
	for _, d := range dirents {
		name := d.Name()
		// Lstat, not the listing: NTFS refreshes timestamps in a folder listing lazily,
		// and Apply compares against Lstat before moving.
		fi, err := os.Lstat(filepath.Join(root, name))
		if err != nil || fi.IsDir() {
			continue
		}
		if skipNames[strings.ToLower(name)] {
			continue // Windows housekeeping file: never sorted, never worth listing
		}
		reason := skipReason(name, fi, now, includeRecent)
		if reason != "" {
			p.Skipped = append(p.Skipped, Skip{Name: name, Reason: reason})
			continue
		}
		cat := CategoryOf(name)
		if taken[cat] == nil {
			taken[cat] = existingNames(filepath.Join(root, cat))
		}
		dest := uniqueName(name, taken[cat])
		taken[cat][strings.ToLower(dest)] = true
		p.Items = append(p.Items, Item{
			Name: name, Size: fi.Size(), ModTime: fi.ModTime(), Category: cat, Dest: filepath.Join(cat, dest),
		})
	}
	sort.Slice(p.Items, func(i, j int) bool {
		a, b := p.Items[i], p.Items[j]
		if a.Category != b.Category {
			return catIndex(a.Category) < catIndex(b.Category)
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	sort.Slice(p.Skipped, func(i, j int) bool { return strings.ToLower(p.Skipped[i].Name) < strings.ToLower(p.Skipped[j].Name) })
	return p, nil
}

func skipReason(name string, fi fs.FileInfo, now time.Time, includeRecent bool) string {
	switch {
	case !fsinfo.IsPlainName(name):
		return ReasonBadName
	case fsinfo.IsReparse(fi) || !fi.Mode().IsRegular():
		return ReasonLinked
	case fsinfo.IsHiddenOrSystem(fi) || strings.HasPrefix(name, "~$"):
		return ReasonHidden
	case partialExts[strings.ToLower(filepath.Ext(name))]:
		return ReasonPartial
	case !includeRecent && now.Sub(fi.ModTime()) < RecentWindow:
		return ReasonRecent
	}
	return ""
}

func existingNames(dir string) map[string]bool {
	m := map[string]bool{}
	dirents, err := os.ReadDir(dir)
	if err != nil {
		return m
	}
	for _, d := range dirents {
		m[strings.ToLower(d.Name())] = true
	}
	return m
}

// uniqueName returns name, or "name (n).ext" with the smallest n not in taken.
func uniqueName(name string, taken map[string]bool) string {
	if !taken[strings.ToLower(name)] {
		return name
	}
	for n := 1; ; n++ {
		c := numbered(name, n)
		if !taken[strings.ToLower(c)] {
			return c
		}
	}
}

func numbered(name string, n int) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" { // ".env" style names
		stem, ext = name, ""
	}
	return fmt.Sprintf("%s (%d)%s", stem, n, ext)
}

func catIndex(c string) int {
	for i, x := range Categories {
		if x == c {
			return i
		}
	}
	return len(Categories)
}

func newID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
