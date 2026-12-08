package aihistory

import (
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"

	"shelf/internal/config"
)

// A tiny SQLite writer for tests only: there is no sqlite3 in the standard library, so
// fixtures are built byte by byte from the file format.

const tPage = 512 // page size; usable size too (no reserved bytes)

func tVarint(v uint64) []byte {
	if v <= 0x7f {
		return []byte{byte(v)}
	}
	var out []byte
	for v > 0 {
		out = append([]byte{byte(v & 0x7f)}, out...)
		v >>= 7
	}
	for i := range out[:len(out)-1] {
		out[i] |= 0x80
	}
	return out
}

// tRecord encodes values (string, small int64 or nil) in the record format.
func tRecord(vals ...any) []byte {
	var types, body []byte
	for _, v := range vals {
		switch v := v.(type) {
		case nil:
			types = append(types, 0)
		case int64:
			types = append(types, 1)
			body = append(body, byte(v))
		case string:
			types = append(types, tVarint(uint64(13+2*len(v)))...)
			body = append(body, v...)
		}
	}
	hdr := append(tVarint(uint64(len(types)+1)), types...)
	return append(hdr, body...)
}

type tDB struct{ pages [][]byte }

func (d *tDB) newPage() (uint32, []byte) {
	p := make([]byte, tPage)
	d.pages = append(d.pages, p)
	return uint32(len(d.pages)), p
}

// leafCell builds a table-leaf cell, spilling the payload to overflow pages if needed.
func (d *tDB) leafCell(rowid uint64, payload []byte) []byte {
	cell := append(tVarint(uint64(len(payload))), tVarint(rowid)...)
	maxLocal := tPage - 35
	if len(payload) <= maxLocal {
		return append(cell, payload...)
	}
	minLocal := (tPage-12)*32/255 - 23
	local := minLocal + (len(payload)-minLocal)%(tPage-4)
	if local > maxLocal {
		local = minLocal
	}
	cell = append(cell, payload[:local]...)
	rest := payload[local:]
	first, _ := d.newPage()
	cell = binary.BigEndian.AppendUint32(cell, first)
	cur := first
	for len(rest) > 0 {
		n := min(len(rest), tPage-4)
		p := d.pages[cur-1]
		copy(p[4:], rest[:n])
		rest = rest[n:]
		if len(rest) > 0 {
			next, _ := d.newPage()
			binary.BigEndian.PutUint32(p, next)
			cur = next
		}
	}
	return cell
}

// fillPage writes a b-tree page of the given kind with cells packed at the end.
func fillPage(p []byte, hdrAt int, kind byte, cells [][]byte, right uint32) {
	p[hdrAt] = kind
	binary.BigEndian.PutUint16(p[hdrAt+3:], uint16(len(cells)))
	hdr := 8
	if kind == 0x05 {
		hdr = 12
		binary.BigEndian.PutUint32(p[hdrAt+8:], right)
	}
	end := tPage
	for i, c := range cells {
		end -= len(c)
		copy(p[end:], c)
		binary.BigEndian.PutUint16(p[hdrAt+hdr+2*i:], uint16(end))
	}
	binary.BigEndian.PutUint16(p[hdrAt+5:], uint16(end))
}

func (d *tDB) bytes() []byte {
	h := d.pages[0]
	copy(h, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(h[16:], tPage)
	h[18], h[19], h[21], h[22], h[23] = 1, 1, 64, 32, 32
	binary.BigEndian.PutUint32(h[28:], uint32(len(d.pages)))
	binary.BigEndian.PutUint32(h[56:], 1) // UTF-8
	var out []byte
	for _, p := range d.pages {
		out = append(out, p...)
	}
	return out
}

// codexThreadsDB builds a state database whose threads table spans two leaf pages under
// an interior root, with one row large enough to need overflow pages.
func codexThreadsDB(rows [][3]string) []byte {
	d := &tDB{}
	_, master := d.newPage()
	rootN, root := d.newPage()
	leftN, left := d.newPage()
	rightN, right := d.newPage()
	schema := "CREATE TABLE threads (\n id TEXT PRIMARY KEY,\n rollout_path TEXT NOT NULL,\n" +
		" cwd TEXT NOT NULL,\n title TEXT NOT NULL DEFAULT 'a, b',\n first_user_message TEXT\n)"
	fillPage(master, 100, 0x0d, [][]byte{
		d.leafCell(1, tRecord("table", "threads", "threads", int64(rootN), schema)),
	}, 0)
	var l, r [][]byte
	for i, row := range rows {
		msg := "hi"
		if i == len(rows)-1 {
			msg = strings.Repeat("long message ", 120) // ~1.5 KB: three overflow pages
		}
		cell := d.leafCell(uint64(i+1), tRecord(row[0], row[1], row[2], "t", msg))
		if i < len(rows)/2 {
			l = append(l, cell)
		} else {
			r = append(r, cell)
		}
	}
	fillPage(left, 0, 0x0d, l, 0)
	fillPage(right, 0, 0x0d, r, 0)
	key := append(binary.BigEndian.AppendUint32(nil, leftN), tVarint(uint64(len(rows)/2))...)
	fillPage(root, 0, 0x05, [][]byte{key}, rightN)
	return d.bytes()
}

func TestSQLiteRowsReadsThreads(t *testing.T) {
	db := codexThreadsDB([][3]string{
		{"t1", `C:\s\a.jsonl`, `\\?\C:\Proj\A`},
		{"t2", `C:\s\b.jsonl`, `C:\Proj\A`},
		{"t3", `C:\s\c.jsonl`, `\\?\C:\Proj\B`},
	})
	cols, rows, err := sqliteRows(db, "threads")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cols, ",") != "id,rollout_path,cwd,title,first_user_message" {
		t.Fatalf("cols = %q", cols)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d", len(rows))
	}
	if got := rows[2][2]; got != `\\?\C:\Proj\B` {
		t.Errorf("cwd after overflow row = %q", got)
	}
	if msg, _ := rows[2][4].(string); len(msg) != len("long message ")*120 {
		t.Errorf("overflowed text has %d bytes", len(msg))
	}
}

// A damaged or truncated file must return an error, never panic or loop.
func TestSQLiteRowsRejectsDamage(t *testing.T) {
	db := codexThreadsDB([][3]string{{"t1", `C:\a.jsonl`, `C:\Proj\A`}, {"t2", `C:\b.jsonl`, `C:\Proj\B`}})
	for n := 0; n < len(db); n += 7 {
		if _, _, err := sqliteRows(db[:n], "threads"); err == nil {
			t.Fatalf("truncated to %d bytes: no error", n)
		}
	}
	loop := append([]byte(nil), db...)
	binary.BigEndian.PutUint32(loop[tPage+8:], 2) // root's right pointer -> itself
	if _, _, err := sqliteRows(loop, "threads"); err == nil {
		t.Fatal("page loop: no error")
	}
	if _, _, err := sqliteRows(db, "missing"); err == nil {
		t.Fatal("missing table: no error")
	}
}

func TestCodexThreadsCountedOnce(t *testing.T) {
	codex := t.TempDir()
	logA := filepath.Join(codex, "sessions", "2026", "a.jsonl")
	db := codexThreadsDB([][3]string{
		{"t1", `\\?\` + logA, `\\?\C:\Proj\A`},
		{"t2", filepath.Join(codex, "sessions", "gone.jsonl"), `C:\Proj\A`},
		{"t3", `C:\nowhere.jsonl`, `\\?\C:\Proj\B`},
	})
	put(t, filepath.Join(codex, "state_5.sqlite"), string(db))
	put(t, filepath.Join(codex, "state_2.sqlite"), "not a database") // older: ignored
	meta := func(cwd string) string {
		return `{"type":"session_meta","payload":{"cwd":` + js(cwd) + `}}` + "\n"
	}
	put(t, logA, meta(`C:\Proj\A`))                                                // same session as t1
	put(t, filepath.Join(codex, "sessions", "2026", "c.jsonl.zst"), "compressed")  // unreadable
	put(t, filepath.Join(codex, "sessions", "2026", "d.jsonl"), meta(`C:\Proj\C`)) // not in the db

	ix := Load(config.HistoryPaths{CodexDir: codex})
	if len(ix.Warnings) != 0 {
		t.Fatalf("warnings: %q", ix.Warnings)
	}
	for proj, want := range map[string]int{`C:\Proj\A`: 2, `C:\Proj\B`: 1, `C:\Proj\C`: 1} {
		u := ix.Usage(proj)
		if len(u) != 1 || u[0].Tool != Codex || !u[0].Direct || u[0].Sessions != want {
			t.Errorf("%s: usage %+v, want %d direct codex sessions", proj, u, want)
		}
	}
}

func TestCodexBadThreadsDBIsAWarning(t *testing.T) {
	codex := t.TempDir()
	put(t, filepath.Join(codex, "state_5.sqlite"), "SQLite format 3\x00 but damaged")
	ix := Load(config.HistoryPaths{CodexDir: codex})
	if len(ix.Warnings) != 1 || !strings.Contains(ix.Warnings[0], "state_5.sqlite") {
		t.Fatalf("warnings = %q", ix.Warnings)
	}
}

func TestPlainPath(t *testing.T) {
	for in, want := range map[string]string{
		`\\?\C:\Projects\X`:       `C:\Projects\X`,
		`\\?\UNC\host\share\x`:    `\\host\share\x`,
		`C:\Projects\X`:           `C:\Projects\X`,
		`\\host\share\Projects\Y`: `\\host\share\Projects\Y`,
	} {
		if got := plainPath(in); got != want {
			t.Errorf("plainPath(%q) = %q, want %q", in, got, want)
		}
	}
}
