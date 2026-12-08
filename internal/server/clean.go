package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"shelf/internal/fsinfo"
	"shelf/internal/scan"
)

type cleanItem struct {
	Rel   string `json:"rel"`
	Bytes int64  `json:"bytes,omitempty"`
	Error string `json:"error,omitempty"`
}

type cleanResponse struct {
	Recycled []cleanItem  `json:"recycled"`
	Failed   []cleanItem  `json:"failed"`
	Project  *projectView `json:"project,omitempty"`
}

// clean sends chosen bloat folders of one project to the Recycle Bin. Each rel must be a
// bloat folder from the current scan of that project; it is checked again on disk.
func (s *Server) clean(w http.ResponseWriter, r *http.Request) {
	p, ok := s.opts.Scanner.Lookup(r.PathValue("id"))
	if !ok {
		http.Error(w, "unknown project", http.StatusNotFound)
		return
	}
	var b struct {
		Rels []string `json:"rels"`
	}
	if !decodeJSON(w, r, &b) {
		return
	}
	if len(b.Rels) == 0 {
		http.Error(w, "no folders selected", http.StatusBadRequest)
		return
	}
	known := map[string]scan.BloatDir{}
	for _, d := range p.Size.BloatDirs {
		known[d.Rel] = d
	}

	s.fileOps.Lock()
	defer s.fileOps.Unlock()
	res := cleanResponse{Recycled: []cleanItem{}, Failed: []cleanItem{}}
	for _, rel := range b.Rels {
		d, ok := known[rel]
		if !ok {
			res.Failed = append(res.Failed, cleanItem{Rel: rel, Error: "not a bloat folder of this project; rescan and try again"})
			continue
		}
		target, err := s.bloatTarget(p.Path, rel)
		if err == nil {
			err = s.opts.Recycler.Recycle(target)
		}
		if err != nil {
			s.opts.Log.Printf("clean %s\\%s: %v", p.Path, rel, err)
			res.Failed = append(res.Failed, cleanItem{Rel: rel, Error: err.Error()})
			continue
		}
		s.opts.Log.Printf("recycled %s (%d bytes)", target, d.Bytes)
		res.Recycled = append(res.Recycled, cleanItem{Rel: rel, Bytes: d.Bytes})
	}

	if len(res.Recycled) > 0 {
		if np, err := s.opts.Scanner.RescanOne(s.opts.ScanCtx, p.ID); err == nil {
			v := s.view(np)
			res.Project = &v
		}
	}
	status := http.StatusOK
	if len(res.Recycled) == 0 {
		status = http.StatusConflict
	}
	writeJSON(w, status, res)
}

// bloatTarget resolves and re-checks a bloat folder: it must stay inside the project,
// nothing on the way may be a junction or link, it must be a folder, and its name must
// still be a bloat rule.
func (s *Server) bloatTarget(project, rel string) (string, error) {
	if !filepath.IsLocal(rel) {
		return "", errors.New("folder is outside the project")
	}
	target := filepath.Join(project, rel)
	if !fsinfo.StrictlyInside(project, target) {
		return "", errors.New("folder is outside the project")
	}
	if !s.opts.Scanner.IsBloatName(filepath.Base(target)) {
		return "", errors.New("not a bloat folder name")
	}
	if err := fsinfo.CheckNoLinks(project, target); err != nil {
		return "", fmt.Errorf("refused: %w", err)
	}
	fi, err := os.Lstat(target)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", errors.New("not a folder")
	}
	return target, nil
}
