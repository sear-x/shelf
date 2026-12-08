package server

import (
	"errors"
	"net/http"
	"slices"

	"shelf/internal/aihistory"
	"shelf/internal/config"
	"shelf/internal/fsinfo"
)

type foldersView struct {
	Roots         []string              `json:"roots"`
	ExtraProjects []string              `json:"extraProjects"`
	Downloads     string                `json:"downloads"`
	Discovered    []aihistory.Candidate `json:"discovered"`
	HistoryReady  bool                  `json:"historyReady"` // false until the first scan read AI history
}

func (s *Server) foldersView() foldersView {
	roots, extras := s.opts.Scanner.Targets()
	hist := s.opts.Scanner.History()
	return foldersView{
		Roots: nonNil(roots), ExtraProjects: nonNil(extras), Downloads: s.currentDownloads(),
		Discovered:   s.discovered(),
		HistoryReady: hist != nil,
	}
}

func (s *Server) discovered() []aihistory.Candidate {
	roots, extras := s.opts.Scanner.Targets()
	return s.opts.Scanner.History().Discovered(aihistory.Exclusions{
		Roots: roots, Extras: extras, Home: s.opts.Home, Skip: s.opts.DiscoverSkip,
	}, nil)
}

func (s *Server) currentDownloads() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.downloads
}

func (s *Server) getFolders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.foldersView())
}

type foldersBody struct {
	Roots         []string `json:"roots"`
	ExtraProjects []string `json:"extraProjects"`
	Downloads     string   `json:"downloads"`
}

// putFolders replaces roots, extra projects and the Downloads folder. Each folder must be
// a real, existing folder; roots and extras are only ever read by Shelf.
func (s *Server) putFolders(w http.ResponseWriter, r *http.Request) {
	var b foldersBody
	if !decodeJSON(w, r, &b) {
		return
	}
	s.fileOps.Lock()
	defer s.fileOps.Unlock()
	u, err := s.validateSettings(b.Roots, b.ExtraProjects, b.Downloads)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.applySettings(u); err != nil {
		s.opts.Log.Printf("save settings: %v", err)
		http.Error(w, "could not save settings: "+err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.foldersView())
}

// addDiscovered adds a folder found in AI history as an extra project. The browser sends
// only the candidate's id, never a path.
func (s *Server) addDiscovered(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.fileOps.Lock()
	defer s.fileOps.Unlock()
	i := slices.IndexFunc(s.discovered(), func(c aihistory.Candidate) bool { return c.ID == id })
	if i < 0 {
		http.Error(w, "unknown folder (it may already be tracked or no longer exist)", http.StatusNotFound)
		return
	}
	c := s.discovered()[i]
	roots, extras := s.opts.Scanner.Targets()
	u, err := s.validateSettings(roots, append(extras, c.Path), s.currentDownloads())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.applySettings(u); err != nil {
		s.opts.Log.Printf("save settings: %v", err)
		http.Error(w, "could not save settings: "+err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.foldersView())
}

func (s *Server) validateSettings(roots, extras []string, downloads string) (config.UserSettings, error) {
	u := config.UserSettings{Roots: []string{}, ExtraProjects: []string{}}
	seen := map[string]bool{}
	for _, list := range []struct {
		in  []string
		out *[]string
	}{{roots, &u.Roots}, {extras, &u.ExtraProjects}} {
		for _, p := range list.in {
			clean, err := config.ValidateFolder(p, s.opts.Home)
			if err != nil {
				return u, err
			}
			if seen[fsinfo.Key(clean)] {
				continue
			}
			seen[fsinfo.Key(clean)] = true
			*list.out = append(*list.out, clean)
		}
	}
	if len(u.Roots)+len(u.ExtraProjects) == 0 {
		return u, errors.New("keep at least one scan folder or project")
	}
	if len(u.Roots) > 50 || len(u.ExtraProjects) > 500 {
		return u, errors.New("too many folders")
	}
	if downloads != "" {
		clean, err := config.ValidateFolder(downloads, s.opts.Home)
		if err != nil {
			return u, err
		}
		u.Downloads = clean
	}
	return u, nil
}

// applySettings saves settings, then switches the scanner and organizer to them.
// The caller holds fileOps.
func (s *Server) applySettings(u config.UserSettings) error {
	if err := s.opts.SaveSettings(u); err != nil {
		return err
	}
	s.opts.Scanner.SetTargets(u.Roots, u.ExtraProjects)
	s.mu.Lock()
	if u.Downloads != "" && fsinfo.Key(u.Downloads) != fsinfo.Key(s.downloads) {
		s.downloads = u.Downloads
		s.plan = nil
	}
	s.mu.Unlock()
	s.opts.Scanner.Start(s.opts.ScanCtx)
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
