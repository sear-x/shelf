package scan

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxBloatDirs = 25

// MeasureSize walks dir and totals file sizes. Folders whose name is in bloat
// (lowercase) are totalled separately as rebuildable caches. Junctions and symlinked
// folders are never entered. It also returns the newest file time outside .git and bloat.
func MeasureSize(ctx context.Context, dir string, bloat map[string]bool) (SizeInfo, time.Time) {
	w := &sizeWalker{ctx: ctx, root: dir, bloat: bloat}
	w.info.Total = w.walk(dir, false, false)
	sort.Slice(w.info.BloatDirs, func(i, j int) bool { return w.info.BloatDirs[i].Bytes > w.info.BloatDirs[j].Bytes })
	if len(w.info.BloatDirs) > maxBloatDirs {
		w.info.BloatDirs = w.info.BloatDirs[:maxBloatDirs]
	}
	w.info.Done = ctx.Err() == nil
	return w.info, w.newest
}

type sizeWalker struct {
	ctx    context.Context
	root   string
	bloat  map[string]bool
	info   SizeInfo
	newest time.Time
}

func (w *sizeWalker) walk(dir string, inBloat, inGit bool) int64 {
	if w.ctx.Err() != nil {
		return 0
	}
	dirents, err := os.ReadDir(dir)
	if err != nil {
		w.info.Errors++
		return 0
	}
	var total int64
	for _, d := range dirents {
		fi, err := d.Info()
		if err != nil {
			w.info.Errors++
			continue
		}
		if isLinkedDir(fi) {
			continue
		}
		p := filepath.Join(dir, d.Name())
		if fi.IsDir() {
			name := strings.ToLower(d.Name())
			if !inBloat && !inGit && w.bloat[name] {
				n := w.walk(p, true, false)
				rel, _ := filepath.Rel(w.root, p)
				w.info.BloatDirs = append(w.info.BloatDirs, BloatDir{Rel: rel, Bytes: n})
				w.info.Bloat += n
				total += n
				continue
			}
			total += w.walk(p, inBloat, inGit || name == ".git")
			continue
		}
		total += fi.Size()
		w.info.Files++
		if !inBloat && !inGit && fi.ModTime().After(w.newest) {
			w.newest = fi.ModTime()
		}
	}
	return total
}
