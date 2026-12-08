// Package server serves the Shelf UI and its JSON API on loopback only.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"shelf/internal/config"
	"shelf/internal/launch"
	"shelf/internal/organize"
	"shelf/internal/recycle"
	"shelf/internal/scan"
	"shelf/internal/store"
)

// TokenHeader carries the per-launch session token on every API request.
const TokenHeader = "X-Shelf-Token"

const maxBody = 256 << 10 // a sort can list a few thousand file names

// Options are the server's dependencies.
type Options struct {
	Token   string
	Scanner *scan.Scanner
	State   *store.State
	Opener  launch.Opener
	Static  fs.FS
	ScanCtx context.Context // cancelled at shutdown; stops rescans
	Log     *log.Logger

	ConfigPath   string                          // config.json written by the Folders dialog
	Home         string                          // user's home folder (never a valid root)
	Downloads    string                          // folder the organizer sorts
	JournalPath  string                          // last-sort.json
	DiscoverSkip []string                        // folders never suggested as projects (temp, AppData, ...)
	Markers      []config.ToolMarker             // AI tools the UI may pick as primary; nil means the defaults
	Recycler     recycle.Binner                  // nil means the real Recycle Bin
	Now          func() time.Time                // nil means time.Now
	SaveSettings func(config.UserSettings) error // nil means config.SaveUser(ConfigPath, ...)
}

// Server handles HTTP requests for the UI.
type Server struct {
	opts     Options
	lastBeat atomic.Int64 // unix nanos of the last UI heartbeat

	mu        sync.Mutex // guards downloads and plan
	downloads string
	plan      *organize.Plan

	fileOps sync.Mutex // one sort, undo, clean or settings change at a time
}

// New creates a Server.
func New(opts Options) *Server {
	if opts.Log == nil {
		opts.Log = log.New(discard{}, "", 0)
	}
	if opts.ScanCtx == nil {
		opts.ScanCtx = context.Background()
	}
	if opts.Recycler == nil {
		opts.Recycler = recycle.System{}
	}
	if opts.Markers == nil {
		opts.Markers = config.DefaultMarkers()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.SaveSettings == nil {
		opts.SaveSettings = func(u config.UserSettings) error { return config.SaveUser(opts.ConfigPath, u) }
	}
	return &Server{opts: opts, downloads: opts.Downloads}
}

// NewToken returns a random 128-bit session token.
func NewToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// LastHeartbeat is when the UI last checked in (zero if never).
func (s *Server) LastHeartbeat() time.Time {
	n := s.lastBeat.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// Handler returns the full HTTP handler, including security checks.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", staticHandler(s.opts.Static))
	mux.HandleFunc("GET /api/projects", s.listProjects)
	mux.HandleFunc("POST /api/rescan", s.rescan)
	mux.HandleFunc("PUT /api/projects/{id}/meta", s.setMeta)
	mux.HandleFunc("PUT /api/projects/{id}/primary", s.setPrimary)
	mux.HandleFunc("POST /api/projects/{id}/open", s.open)
	mux.HandleFunc("POST /api/projects/{id}/clean", s.clean)
	mux.HandleFunc("POST /api/heartbeat", s.heartbeat)

	mux.HandleFunc("GET /api/folders", s.getFolders)
	mux.HandleFunc("PUT /api/folders", s.putFolders)
	mux.HandleFunc("POST /api/folders/discovered/{id}/add", s.addDiscovered)

	mux.HandleFunc("GET /api/cleanup", s.getCleanup)
	mux.HandleFunc("PUT /api/cleanup/keep", s.keepCleanup)
	mux.HandleFunc("POST /api/cleanup/recycle", s.recycleCleanup)

	mux.HandleFunc("GET /api/downloads", s.downloadsStatus)
	mux.HandleFunc("POST /api/downloads/preview", s.downloadsPreview)
	mux.HandleFunc("POST /api/downloads/sort", s.downloadsSort)
	mux.HandleFunc("POST /api/downloads/undo", s.downloadsUndo)
	return s.guard(mux)
}

// guard rejects requests that do not come from Shelf's own page:
//   - Host must be loopback, which defeats DNS-rebinding attacks from other websites.
//   - /api/ requests must carry the session token in a custom header. Browsers will not
//     send custom headers cross-origin without a CORS preflight, which Shelf never approves.
//   - Requests that change anything must not come from another origin (Origin and
//     Sec-Fetch-Site, when the browser sends them, must say same-origin).
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")

		if !isLoopbackHost(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if !sameOrigin(r) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			got := r.Header.Get(TokenHeader)
			if subtle.ConstantTimeCompare([]byte(got), []byte(s.opts.Token)) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin checks the browser's own origin headers on requests that change state.
func sameOrigin(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	if o := r.Header.Get("Origin"); o != "" && !strings.EqualFold(o, "http://"+r.Host) {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	return true
}

// decodeJSON reads a small JSON body with no unknown fields. It writes the error itself.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "body must be application/json", http.StatusUnsupportedMediaType)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return false
	}
	return true
}

// staticTypes pins content types for the UI files. Go's mime package reads the Windows
// registry, where .js is sometimes mapped to text/plain, which would break module scripts.
var staticTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".webmanifest": "application/manifest+json",
}

// faviconFile is what /favicon.ico serves.
const faviconFile = "icon-256.png"

func staticHandler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Edge asks for /favicon.ico for the app window's taskbar icon; answer with the
		// large PNG so the icon stays crisp on high-DPI screens.
		if r.URL.Path == "/favicon.ico" {
			w.Header().Set("Content-Type", "image/png")
			http.ServeFileFS(w, r, fsys, faviconFile)
			return
		}
		if t, ok := staticTypes[path.Ext(r.URL.Path)]; ok {
			w.Header().Set("Content-Type", t)
		}
		files.ServeHTTP(w, r)
	})
}

func isLoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// projectView is a project plus the user's tags, pin and primary-AI choice.
type projectView struct {
	scan.Project
	Tags          []string `json:"tags"`
	Pinned        bool     `json:"pinned"`
	PrimaryManual bool     `json:"primaryManual,omitempty"` // primaryTool was chosen by the user
	Detected      string   `json:"detectedTool,omitempty"`  // the automatic primary, when overridden
}

// view joins a project with the user's meta. A manual primary AI replaces the detected
// one; the detected primary then moves to the other tools.
func (s *Server) view(p scan.Project) projectView {
	m := s.opts.State.Get(p.Path)
	v := projectView{Project: p, Tags: m.Tags, Pinned: m.Pinned}
	if v.Tags == nil {
		v.Tags = []string{}
	}
	if m.PrimaryAI != "" && m.PrimaryAI != p.Primary && s.knownTool(m.PrimaryAI) {
		v.Primary, v.PrimaryManual, v.Detected = m.PrimaryAI, true, p.Primary
		others := []string{}
		for _, t := range p.Tools {
			if t != m.PrimaryAI {
				others = append(others, t)
			}
		}
		v.Others = others
		if !slices.Contains(p.Tools, m.PrimaryAI) {
			v.Tools = append(slices.Clone(p.Tools), m.PrimaryAI)
		}
	} else if m.PrimaryAI != "" && m.PrimaryAI == p.Primary {
		v.PrimaryManual, v.Detected = true, p.Primary
	}
	if v.Others == nil {
		v.Others = []string{}
	}
	if v.AIUsage == nil {
		v.AIUsage = []scan.AIUse{}
	}
	return v
}

func (s *Server) knownTool(id string) bool {
	return slices.ContainsFunc(s.opts.Markers, func(m config.ToolMarker) bool { return m.Tool == id })
}

type listResponse struct {
	Status   scan.Status   `json:"status"`
	Projects []projectView `json:"projects"`
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, st := s.opts.Scanner.Projects()
	views := make([]projectView, 0, len(ps))
	for _, p := range ps {
		views = append(views, s.view(p))
	}
	writeJSON(w, http.StatusOK, listResponse{Status: st, Projects: views})
}

// setPrimary stores the user's choice of primary AI tool for a project ("" = automatic).
func (s *Server) setPrimary(w http.ResponseWriter, r *http.Request) {
	p, ok := s.opts.Scanner.Lookup(r.PathValue("id"))
	if !ok {
		http.Error(w, "unknown project", http.StatusNotFound)
		return
	}
	var b struct {
		Tool string `json:"tool"`
	}
	if !decodeJSON(w, r, &b) {
		return
	}
	if b.Tool != "" && !s.knownTool(b.Tool) {
		http.Error(w, "unknown AI tool", http.StatusBadRequest)
		return
	}
	m := s.opts.State.Get(p.Path)
	m.PrimaryAI = b.Tool
	if _, err := s.opts.State.Set(p.Path, m); err != nil {
		s.opts.Log.Printf("save primary AI for %s: %v", p.Path, err)
		http.Error(w, "could not save", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.view(p))
}

func (s *Server) rescan(w http.ResponseWriter, r *http.Request) {
	started := s.opts.Scanner.Start(s.opts.ScanCtx)
	writeJSON(w, http.StatusAccepted, map[string]bool{"started": started})
}

func (s *Server) setMeta(w http.ResponseWriter, r *http.Request) {
	p, ok := s.opts.Scanner.Lookup(r.PathValue("id"))
	if !ok {
		http.Error(w, "unknown project", http.StatusNotFound)
		return
	}
	var body struct {
		Tags   []string `json:"tags"`
		Pinned bool     `json:"pinned"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	// Tags and pin only: the primary-AI choice has its own endpoint and is kept as is.
	m := store.Meta{Tags: body.Tags, Pinned: body.Pinned, PrimaryAI: s.opts.State.Get(p.Path).PrimaryAI}
	saved, err := s.opts.State.Set(p.Path, m)
	if err != nil {
		s.opts.Log.Printf("save meta for %s: %v", p.Path, err)
		http.Error(w, "could not save", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) open(w http.ResponseWriter, r *http.Request) {
	p, ok := s.opts.Scanner.Lookup(r.PathValue("id"))
	if !ok {
		http.Error(w, "unknown project", http.StatusNotFound)
		return
	}
	var err error
	switch r.URL.Query().Get("with") {
	case "explorer":
		err = s.opts.Opener.Explorer(p.Path)
	case "terminal":
		err = s.opts.Opener.Terminal(p.Path)
	default:
		http.Error(w, "with must be explorer or terminal", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.opts.Log.Printf("open %s: %v", p.Path, err)
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request) {
	s.lastBeat.Store(time.Now().UnixNano())
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
