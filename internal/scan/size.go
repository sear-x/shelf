package scan

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"shelf/internal/config"
)

const maxBloatDirs = 25

// BloatRules indexes config.BloatRule by lowercase folder name.
type BloatRules map[string]config.BloatRule

// NewBloatRules builds the lookup used by MeasureSize.
func NewBloatRules(rules []config.BloatRule) BloatRules {
	m := make(BloatRules, len(rules))
	for _, r := range rules {
		r.Name = strings.ToLower(r.Name)
		m[r.Name] = r
	}
	return m
}

// Match returns the rule for a folder called name whose parent folder lists siblings,
// or false if the folder is not bloat there.
func (b BloatRules) Match(name string, siblings []os.DirEntry) (config.BloatRule, bool) {
	r, ok := b[strings.ToLower(name)]
	if !ok {
		return r, false
	}
	if len(r.NeedsSibling) == 0 {
		return r, true
	}
	for _, s := range siblings {
		if s.IsDir() {
			continue
		}
		for _, want := range r.NeedsSibling {
			if strings.EqualFold(s.Name(), want) {
				return r, true
			}
		}
	}
	return r, false
}

// MeasureSize walks dir and totals file sizes. Folders matching a bloat rule are totalled
// separately as rebuildable caches or build output. Junctions and symlinked folders are
// never entered. It also returns the newest file time outside .git and bloat.
func MeasureSize(ctx context.Context, dir string, rules BloatRules) (SizeInfo, time.Time) {
	w := &sizeWalker{ctx: ctx, root: dir, rules: rules}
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
	rules  BloatRules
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
			if !inBloat && !inGit {
				if rule, ok := w.rules.Match(name, dirents); ok {
					n := w.walk(p, true, false)
					rel, _ := filepath.Rel(w.root, p)
					w.info.BloatDirs = append(w.info.BloatDirs, BloatDir{Rel: rel, Bytes: n, Kind: rule.Kind})
					w.info.Bloat += n
					if rule.Kind == config.KindBuild {
						w.info.Build += n
					} else {
						w.info.Cache += n
					}
					total += n
					continue
				}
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
