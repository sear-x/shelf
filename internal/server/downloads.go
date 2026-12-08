package server

import (
	"errors"
	"net/http"

	"shelf/internal/organize"
)

type downloadsView struct {
	Root  string          `json:"root"`
	Error string          `json:"error,omitempty"` // folder missing or unusable
	Undo  organize.Status `json:"undo"`
}

func (s *Server) downloadsStatus(w http.ResponseWriter, r *http.Request) {
	root := s.currentDownloads()
	v := downloadsView{Root: root, Undo: organize.ReadStatus(s.opts.JournalPath)}
	if err := organize.CheckRoot(root); err != nil {
		v.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, v)
}

// downloadsPreview builds a dry-run plan. Nothing on disk changes.
func (s *Server) downloadsPreview(w http.ResponseWriter, r *http.Request) {
	var b struct {
		IncludeRecent bool `json:"includeRecent"`
	}
	if !decodeJSON(w, r, &b) {
		return
	}
	plan, err := organize.MakePlan(s.currentDownloads(), s.opts.Now(), b.IncludeRecent)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.mu.Lock()
	s.plan = plan
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, plan)
}

// downloadsSort moves the chosen files of the current preview. The browser sends the
// preview id and file names only; every name must be in that preview.
func (s *Server) downloadsSort(w http.ResponseWriter, r *http.Request) {
	var b struct {
		PlanID string   `json:"planId"`
		Names  []string `json:"names"`
	}
	if !decodeJSON(w, r, &b) {
		return
	}
	s.fileOps.Lock()
	defer s.fileOps.Unlock()
	s.mu.Lock()
	plan := s.plan
	if plan != nil && plan.ID == b.PlanID {
		s.plan = nil // a preview is used once
	}
	s.mu.Unlock()
	if plan == nil || plan.ID != b.PlanID {
		http.Error(w, organize.ErrUnknownPlan.Error(), http.StatusConflict)
		return
	}
	if len(b.Names) == 0 {
		http.Error(w, "no files selected", http.StatusBadRequest)
		return
	}
	res, err := organize.Apply(plan, b.Names, s.opts.JournalPath, s.opts.Now())
	s.opts.Log.Printf("downloads sort in %s: %s", plan.Root, res)
	if err != nil {
		s.opts.Log.Printf("downloads sort: %v", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) downloadsUndo(w http.ResponseWriter, r *http.Request) {
	s.fileOps.Lock()
	defer s.fileOps.Unlock()
	res, err := organize.Undo(s.opts.JournalPath, s.currentDownloads())
	s.opts.Log.Printf("downloads undo: %s", res)
	switch {
	case errors.Is(err, organize.ErrNothingToUndo):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case err != nil:
		s.opts.Log.Printf("downloads undo: %v", err)
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.mu.Lock()
	s.plan = nil
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, res)
}
