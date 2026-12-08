package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"shelf/internal/scan"
)

const (
	stateVersion = 1
	maxTags      = 12
	maxTagRunes  = 32
)

// Meta is the user's own data about a project.
type Meta struct {
	Tags   []string `json:"tags"`
	Pinned bool     `json:"pinned"`
}

type stateFile struct {
	Version  int             `json:"version"`
	Projects map[string]Meta `json:"projects"` // keyed by scan.PathKey
}

// State holds tags and pins, saved to a JSON file on every change.
type State struct {
	path string
	mu   sync.Mutex
	data stateFile
}

// OpenState loads the state file. A missing file starts empty. A corrupt file is
// kept aside as *.corrupt-<time> (never deleted) and an empty state is used.
func OpenState(path string) (*State, error) {
	s := &State{path: path, data: stateFile{Version: stateVersion, Projects: map[string]Meta{}}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var f stateFile
	if err := json.Unmarshal(raw, &f); err != nil {
		aside := path + ".corrupt-" + time.Now().Format("20060102-150405")
		if rerr := os.Rename(path, aside); rerr != nil {
			return nil, fmt.Errorf("state file is corrupt (%v) and could not be set aside: %w", err, rerr)
		}
		return s, fmt.Errorf("state file was corrupt and was moved to %s: %w", aside, err)
	}
	if f.Projects != nil {
		s.data.Projects = f.Projects
	}
	return s, nil
}

// Get returns the meta for a project path (zero value if none).
func (s *State) Get(path string) Meta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Projects[scan.PathKey(path)]
}

// Set normalizes and saves the meta for a project path, returning what was stored.
func (s *State) Set(path string, m Meta) (Meta, error) {
	m.Tags = NormalizeTags(m.Tags)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scan.PathKey(path)
	prev, had := s.data.Projects[key]
	if len(m.Tags) == 0 && !m.Pinned {
		delete(s.data.Projects, key)
	} else {
		s.data.Projects[key] = m
	}
	if err := s.saveLocked(); err != nil {
		if had {
			s.data.Projects[key] = prev
		} else {
			delete(s.data.Projects, key)
		}
		return Meta{}, err
	}
	return m, nil
}

func (s *State) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.path, raw)
}

// NormalizeTags trims, collapses spaces, limits length and count, and removes
// case-insensitive duplicates while keeping the user's order and casing.
func NormalizeTags(tags []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.Join(strings.Fields(t), " ")
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > maxTagRunes {
			t = string([]rune(t)[:maxTagRunes])
		}
		k := strings.ToLower(t)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, t)
		if len(out) == maxTags {
			break
		}
	}
	return out
}
