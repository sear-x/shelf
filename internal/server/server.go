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
	"net"
	"net/http"
	"path"
	"strings"
	"sync/atomic"
	"time"

	"shelf/internal/launch"
	"shelf/internal/scan"
	"shelf/internal/store"
)

// TokenHeader carries the per-launch session token on every API request.
const TokenHeader = "X-Shelf-Token"

const maxBody = 16 << 10

// Options are the server's dependencies.
type Options struct {
	Token   string
	Scanner *scan.Scanner
	State   *store.State
	Opener  launch.Opener
	Static  fs.FS
	ScanCtx context.Context // cancelled at shutdown; stops rescans
	Log     *log.Logger
}

// Server handles HTTP requests for the UI.
type Server struct {
	opts     Options
	lastBeat atomic.Int64 // unix nanos of the last UI heartbeat
}

// New creates a Server.
func New(opts Options) *Server {
	if opts.Log == nil {
		opts.Log = log.New(discard{}, "", 0)
	}
	if opts.ScanCtx == nil {
		opts.ScanCtx = context.Background()
	}
	return &Server{opts: opts}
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
	mux.HandleFunc("POST /api/projects/{id}/open", s.open)
	mux.HandleFunc("POST /api/heartbeat", s.heartbeat)
	return s.guard(mux)
}

// guard rejects requests that do not come from Shelf's own page:
//   - Host must be loopback, which defeats DNS-rebinding attacks from other websites.
//   - /api/ requests must carry the session token in a custom header. Browsers will not
//     send custom headers cross-origin without a CORS preflight, which Shelf never approves.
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

// staticTypes pins content types for the UI files. Go's mime package reads the Windows
// registry, where .js is sometimes mapped to text/plain, which would break module scripts.
var staticTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
}

func staticHandler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

// projectView is a project plus the user's tags and pin.
type projectView struct {
	scan.Project
	Tags   []string `json:"tags"`
	Pinned bool     `json:"pinned"`
}

type listResponse struct {
	Status   scan.Status   `json:"status"`
	Projects []projectView `json:"projects"`
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, st := s.opts.Scanner.Projects()
	views := make([]projectView, 0, len(ps))
	for _, p := range ps {
		m := s.opts.State.Get(p.Path)
		tags := m.Tags
		if tags == nil {
			tags = []string{}
		}
		views = append(views, projectView{Project: p, Tags: tags, Pinned: m.Pinned})
	}
	writeJSON(w, http.StatusOK, listResponse{Status: st, Projects: views})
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
	var m store.Meta
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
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
