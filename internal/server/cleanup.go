package server

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"

	"shelf/internal/cleanup"
	"shelf/internal/config"
	"shelf/internal/fsinfo"
)

// cleanupReport classifies the current index. Pure: it reads only the scan results,
// the user's pins and the suggestions they chose to keep.
func (s *Server) cleanupReport() cleanup.Report {
	ps, _ := s.opts.Scanner.Projects()
	items := make([]cleanup.Input, 0, len(ps))
	for _, p := range ps {
		items = append(items, cleanup.Input{Project: p, Pinned: s.opts.State.Get(p.Path).Pinned})
	}
	return cleanup.Classify(items, s.opts.State.Kept(), s.opts.Now())
}

func (s *Server) cleanupGuard() cleanup.Guard {
	roots, _ := s.opts.Scanner.Targets()
	ps, _ := s.opts.Scanner.Projects()
	paths := make([]string, 0, len(ps))
	for _, p := range ps {
		paths = append(paths, p.Path)
	}
	return cleanup.Guard{Roots: roots, Projects: paths, Home: s.opts.Home, Skip: s.opts.DiscoverSkip}
}

func (s *Server) getCleanup(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cleanupReport())
}

// keepCleanup marks a suggestion as kept (Shelf stops suggesting it) or un-keeps it.
func (s *Server) keepCleanup(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID   string `json:"id"`
		Keep bool   `json:"keep"`
	}
	if !decodeJSON(w, r, &b) {
		return
	}
	if b.Keep {
		if sg, ok := s.cleanupReport().Find(b.ID); !ok || sg.Confidence == cleanup.Protected {
			http.Error(w, "unknown suggestion (rescan and try again)", http.StatusNotFound)
			return
		}
	} else if _, ok := s.opts.State.Kept()[b.ID]; !ok {
		http.Error(w, "that suggestion is not kept", http.StatusNotFound)
		return
	}
	if err := s.opts.State.SetKept(b.ID, b.Keep, s.opts.Now()); err != nil {
		s.opts.Log.Printf("save cleanup choice: %v", err)
		http.Error(w, "could not save", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.cleanupReport())
}

type cleanupResult struct {
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	Recycled int    `json:"recycled"` // folders sent to the Recycle Bin
	Note     string `json:"note,omitempty"`
}

// recycleCleanup sends one suggestion to the Recycle Bin. The browser sends only the
// suggestion's id, never a path. Before anything moves, the project is measured again,
// classified again, its git state is read again and the path guard runs again; any change
// that makes it unsafe stops the request.
func (s *Server) recycleCleanup(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &b) {
		return
	}
	s.fileOps.Lock()
	defer s.fileOps.Unlock()

	before, ok := s.cleanupReport().Find(b.ID)
	switch {
	case !ok:
		http.Error(w, "unknown suggestion (rescan and try again)", http.StatusNotFound)
		return
	case before.Confidence == cleanup.Protected:
		http.Error(w, "this folder is protected: "+before.Reason, http.StatusConflict)
		return
	case s.isKept(b.ID):
		http.Error(w, "you chose to keep this folder", http.StatusConflict)
		return
	}

	// Fresh facts: size, newest change and git state, then the same rules again.
	if _, err := s.opts.Scanner.RescanOne(s.opts.ScanCtx, before.ProjectID); err != nil {
		http.Error(w, "could not re-check the folder: "+err.Error(), http.StatusConflict)
		return
	}
	sg, ok := s.cleanupReport().Find(b.ID)
	if !ok || sg.Confidence == cleanup.Protected || s.isKept(b.ID) {
		why := "it no longer matches a cleanup rule"
		if ok {
			why = sg.Reason
		}
		http.Error(w, "not moved: the folder changed since the list was made; "+why, http.StatusConflict)
		return
	}
	if g := s.opts.Scanner.ReadGitNow(s.opts.ScanCtx, sg.Path); g.Repo &&
		(g.Error != "" || g.Changed+g.Untracked+g.Conflicts > 0 || g.Ahead > 0) {
		http.Error(w, "not moved: git reports unsaved or unpushed work ("+cleanup.GitSummary(g)+")", http.StatusConflict)
		return
	}

	var res cleanupResult
	var err error
	switch sg.Kind {
	case cleanup.KindFolder:
		res, err = s.recycleFolder(sg)
	case cleanup.KindCaches:
		res, err = s.recycleCaches(sg)
	default:
		err = errors.New("unknown suggestion kind")
	}
	if err != nil {
		s.opts.Log.Printf("cleanup %s: %v", sg.Path, err)
		status := http.StatusConflict
		if errors.Is(err, cleanup.ErrRefused) {
			status = http.StatusForbidden
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) isKept(id string) bool {
	_, ok := s.opts.State.Kept()[id]
	return ok
}

// recycleFolder sends a whole project folder to the Recycle Bin, then stops tracking it.
// The caller holds fileOps.
func (s *Server) recycleFolder(sg cleanup.Suggestion) (cleanupResult, error) {
	if err := s.cleanupGuard().CheckFolder(sg.Path); err != nil {
		return cleanupResult{}, err
	}
	if err := s.opts.Recycler.Recycle(sg.Path); err != nil {
		return cleanupResult{}, err
	}
	s.opts.Log.Printf("cleanup: recycled folder %s (%d bytes)", sg.Path, sg.Bytes)
	s.opts.Scanner.Forget(sg.ProjectID)
	res := cleanupResult{Path: sg.Path, Bytes: sg.Bytes, Recycled: 1}

	roots, extras := s.opts.Scanner.Targets()
	if i := slices.IndexFunc(extras, func(e string) bool { return fsinfo.Key(e) == fsinfo.Key(sg.Path) }); i >= 0 {
		u := config.UserSettings{Roots: roots, ExtraProjects: slices.Delete(slices.Clone(extras), i, i+1), Downloads: s.currentDownloads()}
		if err := s.applySettings(u); err != nil {
			// The folder is already in the Recycle Bin; only the bookkeeping failed.
			s.opts.Log.Printf("cleanup: untrack %s: %v", sg.Path, err)
			res.Note = "Moved, but Shelf could not update its folder list: " + err.Error()
		} else {
			res.Note = "Removed from Shelf's tracked folders."
		}
		return res, nil
	}
	s.opts.Scanner.Start(s.opts.ScanCtx)
	return res, nil
}

// recycleCaches sends a project's cache folders to the Recycle Bin, each checked like the
// Clean bloat dialog checks it. The caller holds fileOps.
func (s *Server) recycleCaches(sg cleanup.Suggestion) (cleanupResult, error) {
	p, ok := s.opts.Scanner.Lookup(sg.ProjectID)
	if !ok {
		return cleanupResult{}, errors.New("project is no longer tracked")
	}
	known := map[string]bool{}
	for _, d := range p.Size.BloatDirs {
		if d.Kind == config.KindCache {
			known[d.Rel] = true
		}
	}
	res := cleanupResult{Path: sg.Path}
	var failed []string
	for _, rel := range sg.Rels {
		if !known[rel] {
			failed = append(failed, rel+": not a cache folder of this project")
			continue
		}
		target, err := s.bloatTarget(p.Path, rel)
		if err == nil {
			err = s.opts.Recycler.Recycle(target)
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", rel, err))
			continue
		}
		res.Recycled++
		for _, d := range p.Size.BloatDirs {
			if d.Rel == rel {
				res.Bytes += d.Bytes
			}
		}
		s.opts.Log.Printf("cleanup: recycled cache %s", filepath.Join(p.Path, rel))
	}
	if res.Recycled > 0 {
		_, _ = s.opts.Scanner.RescanOne(s.opts.ScanCtx, p.ID)
	}
	if res.Recycled == 0 {
		return res, fmt.Errorf("nothing moved: %v", failed)
	}
	if len(failed) > 0 {
		res.Note = fmt.Sprintf("Not moved: %v", failed)
	}
	return res, nil
}
