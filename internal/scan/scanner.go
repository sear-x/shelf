package scan

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"shelf/internal/config"
)

// Options configures a Scanner.
type Options struct {
	Roots             []string
	Markers           []config.ToolMarker
	BloatDirs         []string
	ClaudeProjectsDir string
	Workers           int       // parallel projects; 0 means a sensible default
	Git               GitRunner // nil means RunGit
	OnComplete        func([]Project)
}

// Status describes scan progress for the UI.
type Status struct {
	Scanning bool      `json:"scanning"`
	Phase    string    `json:"phase,omitempty"` // "discover", "details", "sizes"
	Done     int       `json:"done"`
	Total    int       `json:"total"`
	LastScan time.Time `json:"lastScan,omitzero"`
	Errors   []string  `json:"errors,omitempty"`
}

// ErrBusy is returned by Run when a scan is already in progress.
var ErrBusy = errors.New("scan already running")

// Scanner keeps the current project index and refreshes it on demand.
type Scanner struct {
	opts    Options
	bloat   map[string]bool
	running atomic.Bool
	wg      sync.WaitGroup

	mu       sync.RWMutex
	projects map[string]Project // by ID
	status   Status
}

// New creates a Scanner. Call Seed to show cached results before the first scan.
func New(opts Options) *Scanner {
	if opts.Workers <= 0 {
		opts.Workers = min(8, max(2, runtime.NumCPU()))
	}
	if opts.Git == nil {
		opts.Git = RunGit
	}
	bloat := make(map[string]bool, len(opts.BloatDirs))
	for _, b := range opts.BloatDirs {
		bloat[strings.ToLower(b)] = true
	}
	return &Scanner{opts: opts, bloat: bloat, projects: map[string]Project{}}
}

// Seed loads cached projects. Their sizes are marked stale until the next scan refreshes them.
func (s *Scanner) Seed(cached []Project) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range cached {
		p.Size.Stale = true
		s.projects[p.ID] = p
	}
}

// Projects returns a snapshot of all projects sorted by name, plus scan status.
func (s *Scanner) Projects() ([]Project, Status) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Project, 0, len(s.projects))
	for _, p := range s.projects {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, s.status
}

// Lookup returns the project with the given id.
func (s *Scanner) Lookup(id string) (Project, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.projects[id]
	return p, ok
}

// Start runs a scan in the background. It returns false if one is already running.
func (s *Scanner) Start(ctx context.Context) bool {
	if !s.running.CompareAndSwap(false, true) {
		return false
	}
	s.wg.Go(func() {
		defer s.running.Store(false)
		_ = s.run(ctx)
	})
	return true
}

// Wait blocks until any background scan started with Start has finished.
func (s *Scanner) Wait() { s.wg.Wait() }

// Run performs a full scan and blocks until it finishes or ctx is cancelled.
func (s *Scanner) Run(ctx context.Context) error {
	if !s.running.CompareAndSwap(false, true) {
		return ErrBusy
	}
	defer s.running.Store(false)
	return s.run(ctx)
}

// run does the scan. Phase 1 (details) fills AI tools and git state quickly;
// phase 2 measures sizes. The caller holds the running flag.
func (s *Scanner) run(ctx context.Context) error {
	s.setStatus(func(st *Status) { *st = Status{Scanning: true, Phase: "discover", LastScan: st.LastScan} })
	entries, errs := Discover(s.opts.Roots)
	var errMsgs []string
	for _, e := range errs {
		errMsgs = append(errMsgs, e.Error())
	}
	gitMissing := false
	if _, err := exec.LookPath("git"); err != nil {
		gitMissing = true
		errMsgs = append(errMsgs, "git not found on PATH; git status is unavailable")
	}

	s.replaceIndex(entries)
	s.setStatus(func(st *Status) {
		st.Phase, st.Done, st.Total, st.Errors = "details", 0, len(entries), errMsgs
	})

	forEach(ctx, s.opts.Workers, entries, func(e Entry) {
		tools := DetectTools(e.Path, s.opts.Markers, s.opts.ClaudeProjectsDir)
		var g GitInfo
		if !gitMissing {
			g = ReadGit(ctx, e.Path, s.opts.Git)
		}
		s.update(e, func(p *Project) { p.Tools, p.Git = tools, g })
	})
	if ctx.Err() != nil {
		s.finish(false)
		return ctx.Err()
	}

	s.setStatus(func(st *Status) { st.Phase, st.Done = "sizes", 0 })
	forEach(ctx, s.opts.Workers, entries, func(e Entry) {
		size, newest := MeasureSize(ctx, e.Path, s.bloat)
		if ctx.Err() != nil {
			return
		}
		s.update(e, func(p *Project) {
			p.Size = size
			if newest.After(p.Modified) {
				p.Modified = newest
			}
		})
	})
	if ctx.Err() != nil {
		s.finish(false)
		return ctx.Err()
	}
	s.finish(true)
	return nil
}

// replaceIndex keeps known projects (and their cached data) and drops vanished ones.
func (s *Scanner) replaceIndex(entries []Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]Project, len(entries))
	for _, e := range entries {
		id := ProjectID(e.Path)
		p, ok := s.projects[id]
		if !ok {
			p = Project{ID: id, Tools: []string{}}
		}
		p.Name, p.Path, p.Root, p.Modified = e.Name, e.Path, e.Root, e.ModTime
		next[id] = p
	}
	s.projects = next
}

func (s *Scanner) update(e Entry, fn func(*Project)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.projects[ProjectID(e.Path)]; ok {
		fn(&p)
		s.projects[p.ID] = p
	}
	s.status.Done++
}

func (s *Scanner) setStatus(fn func(*Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.status)
}

func (s *Scanner) finish(complete bool) {
	s.setStatus(func(st *Status) {
		st.Scanning, st.Phase = false, ""
		if complete {
			st.LastScan = time.Now()
		}
	})
	if complete && s.opts.OnComplete != nil {
		ps, _ := s.Projects()
		s.opts.OnComplete(ps)
	}
}

// forEach runs fn for every entry using n workers, stopping early if ctx is cancelled.
func forEach(ctx context.Context, n int, entries []Entry, fn func(Entry)) {
	jobs := make(chan Entry)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			for e := range jobs {
				fn(e)
			}
		})
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			break
		}
		jobs <- e
	}
	close(jobs)
	wg.Wait()
}
