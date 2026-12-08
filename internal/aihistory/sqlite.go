package aihistory

// A minimal, read-only SQLite table reader (standard library only). It understands just
// enough of the file format (https://www.sqlite.org/fileformat2.html) to list the rows
// of one table: the header, table b-tree pages, overflow pages and the record format.
// It works on an in-memory copy of the file, never opens it for writing, and returns
// an error on anything unexpected instead of guessing. Changes still in the write-ahead
// log (-wal file) are not seen.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

var errSQLite = errors.New("not a readable SQLite file")

type sqliteDB struct {
	data   []byte
	page   int // page size
	usable int // page size minus reserved bytes
}

func openSQLite(data []byte) (*sqliteDB, error) {
	if len(data) < 100 || string(data[:16]) != "SQLite format 3\x00" {
		return nil, errSQLite
	}
	ps := int(binary.BigEndian.Uint16(data[16:18]))
	if ps == 1 {
		ps = 65536
	}
	if ps < 512 || ps&(ps-1) != 0 {
		return nil, errSQLite
	}
	if enc := binary.BigEndian.Uint32(data[56:60]); enc > 1 {
		return nil, fmt.Errorf("sqlite text encoding %d is not supported", enc)
	}
	u := ps - int(data[20])
	if u < 480 {
		return nil, errSQLite
	}
	return &sqliteDB{data: data, page: ps, usable: u}, nil
}

func (db *sqliteDB) pageBytes(n uint32) ([]byte, error) {
	if n == 0 {
		return nil, errSQLite
	}
	off := int64(n-1) * int64(db.page)
	if off+int64(db.page) > int64(len(db.data)) {
		return nil, errSQLite
	}
	return db.data[off : off+int64(db.page)], nil
}

// walk calls fn with the payload of every row in the table b-tree rooted at page root.
func (db *sqliteDB) walk(root uint32, fn func(payload []byte) error) error {
	seen := map[uint32]bool{}
	var visit func(n uint32, depth int) error
	visit = func(n uint32, depth int) error {
		if depth > 32 || seen[n] {
			return errSQLite // a loop or an absurdly deep tree: the file is damaged
		}
		seen[n] = true
		p, err := db.pageBytes(n)
		if err != nil {
			return err
		}
		h := 0
		if n == 1 {
			h = 100 // page 1 starts with the file header
		}
		kind := p[h]
		hdr := 8
		switch kind {
		case 0x0d: // table leaf
		case 0x05: // table interior
			hdr = 12
		default:
			return errSQLite
		}
		cells := int(binary.BigEndian.Uint16(p[h+3:]))
		ptrs := h + hdr
		if ptrs+2*cells > db.usable {
			return errSQLite
		}
		for i := range cells {
			off := int(binary.BigEndian.Uint16(p[ptrs+2*i:]))
			if off < ptrs+2*cells || off >= db.usable {
				return errSQLite
			}
			if kind == 0x05 {
				if off+4 > db.usable {
					return errSQLite
				}
				if err := visit(binary.BigEndian.Uint32(p[off:]), depth+1); err != nil {
					return err
				}
				continue
			}
			payload, err := db.leafPayload(p, off)
			if err != nil {
				return err
			}
			if err := fn(payload); err != nil {
				return err
			}
		}
		if kind == 0x05 {
			return visit(binary.BigEndian.Uint32(p[h+8:]), depth+1)
		}
		return nil
	}
	return visit(root, 0)
}

// leafPayload returns the full record of the table-leaf cell at off, following the
// overflow chain when the record does not fit on the page.
func (db *sqliteDB) leafPayload(p []byte, off int) ([]byte, error) {
	u := db.usable
	size, n := sqliteVarint(p[off:u])
	if n == 0 || size > uint64(len(db.data)) {
		return nil, errSQLite
	}
	off += n
	if _, n = sqliteVarint(p[off:u]); n == 0 { // rowid
		return nil, errSQLite
	}
	off += n
	total := int(size)
	maxLocal := u - 35
	if total <= maxLocal {
		if off+total > u {
			return nil, errSQLite
		}
		return p[off : off+total], nil
	}
	minLocal := (u-12)*32/255 - 23
	local := minLocal + (total-minLocal)%(u-4)
	if local > maxLocal {
		local = minLocal
	}
	if off+local+4 > u {
		return nil, errSQLite
	}
	out := make([]byte, 0, total)
	out = append(out, p[off:off+local]...)
	next := binary.BigEndian.Uint32(p[off+local:])
	for hops := 0; len(out) < total; hops++ {
		if hops > len(db.data)/db.page {
			return nil, errSQLite
		}
		op, err := db.pageBytes(next)
		if err != nil {
			return nil, err
		}
		next = binary.BigEndian.Uint32(op)
		take := min(total-len(out), u-4)
		out = append(out, op[4:4+take]...)
	}
	return out, nil
}

// sqliteVarint reads SQLite's big-endian variable-length integer (1 to 9 bytes).
// It returns n == 0 when b ends first.
func sqliteVarint(b []byte) (v uint64, n int) {
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			return v<<8 | uint64(b[i]), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}

// decodeRecord returns a record's values as nil, int64, float64, string or []byte.
func decodeRecord(rec []byte) ([]any, error) {
	hs, n := sqliteVarint(rec)
	if n == 0 || hs > uint64(len(rec)) || int(hs) < n {
		return nil, errSQLite
	}
	var types []uint64
	for i := n; i < int(hs); {
		t, k := sqliteVarint(rec[i:hs])
		if k == 0 {
			return nil, errSQLite
		}
		types = append(types, t)
		i += k
	}
	body := int(hs)
	vals := make([]any, len(types))
	for i, t := range types {
		var size int
		switch {
		case t == 0 || t == 8 || t == 9:
		case t <= 4:
			size = int(t)
		case t == 5:
			size = 6
		case t == 6 || t == 7:
			size = 8
		case t >= 12:
			size = int((t - 12) / 2)
		default:
			return nil, errSQLite // 10 and 11 are reserved
		}
		if size < 0 || body+size > len(rec) {
			return nil, errSQLite
		}
		b := rec[body : body+size]
		body += size
		switch {
		case t == 0:
			vals[i] = nil
		case t == 8:
			vals[i] = int64(0)
		case t == 9:
			vals[i] = int64(1)
		case t <= 6:
			v := int64(int8(b[0]))
			for _, c := range b[1:] {
				v = v<<8 | int64(c)
			}
			vals[i] = v
		case t == 7:
			vals[i] = math.Float64frombits(binary.BigEndian.Uint64(b))
		case t%2 == 0:
			vals[i] = b
		default:
			vals[i] = string(b)
		}
	}
	return vals, nil
}

// sqliteRows returns the column names and every row of table in the database image data.
// A row recorded before a column was added (ALTER TABLE) is shorter than cols.
func sqliteRows(data []byte, table string) (cols []string, rows [][]any, err error) {
	db, err := openSQLite(data)
	if err != nil {
		return nil, nil, err
	}
	var root uint32
	var schema string
	err = db.walk(1, func(payload []byte) error { // page 1 is sqlite_master
		v, err := decodeRecord(payload)
		if err != nil {
			return err
		}
		if len(v) >= 5 && v[0] == "table" {
			if name, _ := v[1].(string); strings.EqualFold(name, table) {
				r, _ := v[3].(int64)
				root, schema = uint32(r), fmt.Sprint(v[4])
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if root == 0 {
		return nil, nil, fmt.Errorf("no %q table", table)
	}
	cols = columnNames(schema)
	err = db.walk(root, func(payload []byte) error {
		v, err := decodeRecord(payload)
		if err != nil {
			return err
		}
		rows = append(rows, v)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return cols, rows, nil
}

// columnNames lists the column names in a CREATE TABLE statement, in order.
func columnNames(schema string) []string {
	i, j := strings.IndexByte(schema, '('), strings.LastIndexByte(schema, ')')
	if i < 0 || j <= i {
		return nil
	}
	var parts []string
	depth, quote, start := 0, byte(0), i+1
	for k := i + 1; k < j; k++ {
		c := schema[k]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			parts = append(parts, schema[start:k])
			start = k + 1
		}
	}
	parts = append(parts, schema[start:j])
	var out []string
	for _, p := range parts {
		f := strings.Fields(p)
		if len(f) == 0 {
			continue
		}
		name := strings.Trim(f[0], "\"`[]'")
		switch strings.ToUpper(name) {
		case "PRIMARY", "UNIQUE", "CHECK", "FOREIGN", "CONSTRAINT":
			continue
		}
		out = append(out, name)
	}
	return out
}
