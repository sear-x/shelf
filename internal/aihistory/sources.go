package aihistory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"shelf/internal/fsinfo"
)

// ---------- Claude Code ----------

// loadClaude reads the working folder ("cwd") recorded in the newest session log of
// each ~/.claude/projects/<encoded path> folder. The folder names themselves cannot be
// decoded back into paths, because every non-alphanumeric character became "-".
func (ix *Index) loadClaude(dir string) {
	if dir == "" {
		return
	}
	dirents, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			ix.warn("claude history: %v", err)
		}
		return
	}
	for _, d := range dirents {
		if !d.IsDir() {
			continue
		}
		if cwd, sessions, size := claudeCwd(filepath.Join(dir, d.Name())); cwd != "" {
			ix.addWeighted(Claude, cwd, true, sessions, size)
		}
	}
}

// claudeCwd returns the working folder of one encoded project folder, plus how many
// session logs it holds and their total size (one .jsonl file is one session).
func claudeCwd(dir string) (cwd string, sessions int, size int64) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", 0, 0
	}
	type cand struct {
		name string
		mod  int64
	}
	var logs []cand
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".jsonl") {
			continue
		}
		if fi, err := f.Info(); err == nil {
			logs = append(logs, cand{f.Name(), fi.ModTime().UnixNano()})
			size += fi.Size()
		}
	}
	sort.Slice(logs, func(i, j int) bool { return logs[i].mod > logs[j].mod })
	for i, l := range logs {
		if i == 3 {
			break
		}
		head, err := readHead(filepath.Join(dir, l.name), maxHeadBytes)
		if err != nil {
			continue
		}
		for _, line := range bytes.Split(head, []byte("\n")) {
			var rec struct {
				Cwd string `json:"cwd"`
			}
			if json.Unmarshal(line, &rec) == nil && rec.Cwd != "" {
				return rec.Cwd, len(logs), size
			}
		}
	}
	return "", 0, 0
}

// ---------- Codex ----------

// loadCodex reads Codex's project list (.codex-global-state.json), its thread list
// (state_<n>.sqlite) and the working folder of each uncompressed session log.
// Compressed (.zst) logs are skipped: the Go standard library cannot read zstd, but the
// thread list records the working folder of those sessions too.
func (ix *Index) loadCodex(dir string) {
	if dir == "" {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	ix.loadCodexState(filepath.Join(dir, ".codex-global-state.json"))
	counted := ix.loadCodexThreads(dir)
	n := 0
	for _, sub := range []string{"sessions", "archived_sessions"} {
		root := filepath.Join(dir, sub)
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable folder: skip it
			}
			if d.Type()&fs.ModeSymlink != 0 {
				return fs.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
				return nil
			}
			if counted[fsinfo.Key(p)] {
				return nil // this session was already counted from the thread list
			}
			if n++; n > maxSessions {
				return fs.SkipAll
			}
			if cwd := codexSessionCwd(p); cwd != "" {
				ix.addWeighted(Codex, cwd, true, 1, 0)
			}
			return nil
		})
	}
}

func (ix *Index) loadCodexState(path string) {
	raw, err := readCapped(path, maxStateFile)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			ix.warn("codex state: %v", err)
		}
		return
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		ix.warn("codex state: %v", err)
		return
	}
	var projects map[string]struct {
		RootPaths []string `json:"rootPaths"`
	}
	if v, ok := doc["local-projects"]; ok && json.Unmarshal(v, &projects) == nil {
		for _, p := range projects {
			for _, r := range p.RootPaths {
				ix.add(Codex, r, true)
			}
		}
	}
	for k, v := range doc {
		if strings.Contains(k, "saved-workspace-roots") || strings.Contains(k, "active-workspace-roots") {
			for _, p := range stringOrList(v) {
				ix.add(Codex, p, true)
			}
		}
	}

	// Activity: count distinct threads (conversations) per workspace folder. A thread is
	// linked to a project (whose root paths are known) and/or to its writable folders.
	// The same thread seen in both places counts once.
	threads := map[string]map[string]bool{} // path key -> thread ids
	paths := map[string]string{}            // path key -> path
	addThread := func(p, thread string) {
		if p == "" || !filepath.IsAbs(p) {
			return
		}
		k := fsinfo.Key(p)
		if threads[k] == nil {
			threads[k], paths[k] = map[string]bool{}, filepath.Clean(p)
		}
		threads[k][thread] = true
	}
	var assigned map[string]struct {
		ProjectID string `json:"projectId"`
	}
	if v, ok := doc["thread-project-assignments"]; ok && json.Unmarshal(v, &assigned) == nil {
		for thread, a := range assigned {
			for _, r := range projects[a.ProjectID].RootPaths {
				addThread(r, thread)
			}
		}
	}
	for k, v := range doc {
		if !strings.Contains(k, "thread-writable-roots") {
			continue
		}
		var byThread map[string]json.RawMessage
		if json.Unmarshal(v, &byThread) != nil {
			continue
		}
		for thread, raw := range byThread {
			for _, p := range stringOrList(raw) {
				addThread(p, thread)
			}
		}
	}
	for k, set := range threads {
		ix.addWeighted(Codex, paths[k], true, len(set), 0)
	}
}

func codexSessionCwd(path string) string {
	head, err := readHead(path, maxHeadBytes)
	if err != nil {
		return ""
	}
	line, _, _ := bytes.Cut(head, []byte("\n"))
	var rec struct {
		Type    string `json:"type"`
		Payload struct {
			Cwd string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &rec) != nil || rec.Type != "session_meta" {
		return ""
	}
	return plainPath(rec.Payload.Cwd)
}

// codexStateDB matches Codex's thread database; the number is its schema version.
var codexStateDB = regexp.MustCompile(`^state_(\d+)\.sqlite$`)

// loadCodexThreads counts Codex threads per working folder from the newest
// state_<n>.sqlite. It returns the session logs (rollout paths) it counted, keyed by
// fsinfo.Key, so the same session is not counted again from its .jsonl file.
func (ix *Index) loadCodexThreads(dir string) map[string]bool {
	path := newestCodexStateDB(dir)
	if path == "" {
		return nil
	}
	raw, err := readCapped(path, maxStateFile)
	if err != nil {
		ix.warn("codex threads: %v", err)
		return nil
	}
	cols, rows, err := sqliteRows(raw, "threads")
	if err != nil {
		ix.warn("codex threads: %v", fmt.Errorf("%s: %w", filepath.Base(path), err))
		return nil
	}
	cwdAt, rolloutAt := slices.Index(cols, "cwd"), slices.Index(cols, "rollout_path")
	if cwdAt < 0 {
		ix.warn("codex threads: %v", fmt.Errorf("%s has no cwd column", filepath.Base(path)))
		return nil
	}
	counted := map[string]bool{}
	counts := map[string]int{}
	paths := map[string]string{}
	var order []string
	for _, row := range rows {
		cwd, _ := colString(row, cwdAt)
		cwd = plainPath(cwd)
		if cwd == "" || !filepath.IsAbs(cwd) {
			continue
		}
		if rp, ok := colString(row, rolloutAt); ok && rp != "" {
			counted[fsinfo.Key(plainPath(rp))] = true
		}
		k := fsinfo.Key(cwd)
		if _, ok := paths[k]; !ok {
			paths[k] = cwd
			order = append(order, k)
		}
		counts[k]++
	}
	for _, k := range order {
		ix.addWeighted(Codex, paths[k], true, counts[k], 0)
	}
	return counted
}

// newestCodexStateDB returns the state_<n>.sqlite with the highest n, or "".
func newestCodexStateDB(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestN := "", -1
	for _, e := range entries {
		m := codexStateDB.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		if n, err := strconv.Atoi(m[1]); err == nil && n > bestN {
			best, bestN = filepath.Join(dir, e.Name()), n
		}
	}
	return best
}

func colString(row []any, i int) (string, bool) {
	if i < 0 || i >= len(row) {
		return "", false
	}
	s, ok := row[i].(string)
	return s, ok
}

// plainPath removes the \\?\ long-path prefix Codex records (\\?\C:\x becomes C:\x and
// \\?\UNC\host\share becomes \\host\share), so paths compare equal to Shelf's own.
func plainPath(p string) string {
	if rest, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		return `\\` + rest
	}
	return strings.TrimPrefix(p, `\\?\`)
}

// stringOrList accepts "C:\x" or ["C:\x", ...].
func stringOrList(v json.RawMessage) []string {
	var one string
	if json.Unmarshal(v, &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(v, &many) == nil {
		return many
	}
	return nil
}

// ---------- Antigravity ----------

// antigravitySources are binary files (protobuf, SQLite) where Antigravity records
// workspace folders as file:/// URIs. Shelf pulls the URIs out of the raw bytes.
var antigravitySources = []string{"agyhub_summaries_proto.pb", "conversation_summaries.db"}

// fileURI matches a Windows file URI. The character class stops at quotes, spaces,
// control bytes and anything outside printable ASCII, which ends a string in both
// protobuf and SQLite records.
var fileURI = regexp.MustCompile(`file:///([A-Za-z])(?:%3[Aa]|:)/([A-Za-z0-9%._~\-/!$&()+,;=@]*)`)

func (ix *Index) loadAntigravity(dir string) {
	if dir == "" {
		return
	}
	if _, err := os.Stat(dir); err != nil {
		return
	}
	// Both files summarize the same conversations, so a path's weight is the larger of
	// its two counts, not the sum.
	counts := map[string]int{}
	paths := map[string]string{}
	var order []string
	for _, name := range antigravitySources {
		raw, err := readCapped(filepath.Join(dir, name), maxStateFile)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				ix.warn("antigravity history: %v", err)
			}
			continue
		}
		for _, u := range countFileURIs(raw, strings.HasSuffix(name, ".pb")) {
			k := fsinfo.Key(u.path)
			if _, ok := paths[k]; !ok {
				paths[k] = u.path
				order = append(order, k)
			}
			counts[k] = max(counts[k], u.n)
		}
	}
	// The per-conversation databases (conversations/*.db, ~1 GB in all) are not read:
	// each names its workspace near the start, but every workspace seen there is also in
	// the summaries above, and the rest are deep file paths that add nothing.
	//
	// Antigravity records paths, not workspaces: root is false, and Usage only treats a
	// record as "worked here" when it names the project folder itself.
	for _, k := range order {
		ix.addWeighted(Antigravity, paths[k], false, counts[k], 0)
	}
}

// ExtractFileURIs returns the distinct Windows paths of every file:/// URI in raw.
// For protobuf data, a string's length prefix is used to cut it exactly.
func ExtractFileURIs(raw []byte, proto bool) []string {
	hits := countFileURIs(raw, proto)
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.path
	}
	return out
}

type uriHit struct {
	path string
	n    int // times the path appears
}

// countFileURIs returns each distinct path in first-seen order, with how often it appears.
// Antigravity repeats a workspace URI once per conversation summary, so the count is a
// measure of how many conversations used that folder.
func countFileURIs(raw []byte, proto bool) []uriHit {
	at := map[string]int{} // key -> index in out
	var out []uriHit
	for _, m := range fileURI.FindAllSubmatchIndex(raw, -1) {
		start, end := m[0], m[1]
		if n, ok := protoLen(raw, start); proto && ok && start+n <= len(raw) && start+n <= end {
			end = start + n
			m[5] = max(m[4], min(m[5], end))
		}
		drive := string(raw[m[2]:m[3]])
		rest := string(raw[m[4]:m[5]])
		p, ok := uriPath(drive, rest)
		if !ok {
			continue
		}
		k := fsinfo.Key(p)
		if i, seen := at[k]; seen {
			out[i].n++
			continue
		}
		at[k] = len(out)
		out = append(out, uriHit{path: p, n: 1})
	}
	return out
}

// protoLen reads a protobuf varint length just before a string at i (1 or 2 bytes).
func protoLen(raw []byte, i int) (int, bool) {
	const minLen = len("file:///c:/x")
	if i >= 2 && raw[i-2] >= 0x80 && raw[i-1] < 0x80 {
		if n := int(raw[i-2]&0x7f) | int(raw[i-1])<<7; n >= 128 {
			return n, true
		}
	}
	if i >= 1 && raw[i-1] < 0x80 && int(raw[i-1]) >= minLen {
		return int(raw[i-1]), true
	}
	return 0, false
}

// uriPath turns the parts of file:///c:/a%20b/c into C:\a b\c. A percent escape cut
// off at the end (as in truncated records) is dropped.
func uriPath(drive, rest string) (string, bool) {
	rest = strings.TrimRight(rest, "/")
	for {
		dec, err := url.PathUnescape(rest)
		if err == nil {
			rest = dec
			break
		}
		i := strings.LastIndexByte(rest, '%')
		if i < 0 {
			return "", false
		}
		rest = rest[:i]
	}
	if strings.ContainsAny(rest, "\x00:*?\"<>|") {
		return "", false
	}
	p := strings.ToUpper(drive) + `:\` + strings.ReplaceAll(rest, "/", `\`)
	return filepath.Clean(p), true
}

// ---------- reading helpers ----------

func readCapped(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d MB; skipped", path, limit>>20)
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 4096)
	buf, err := io.ReadAll(io.LimitReader(r, int64(n)))
	if err != nil {
		return nil, err
	}
	return buf, nil
}

func isRealDir(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir() && !fsinfo.IsReparse(fi)
}
