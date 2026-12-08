package organize

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"shelf/internal/fsinfo"
	"shelf/internal/fsutil"
)

const journalVersion = 1

// Move is one file moved by a sort, with the facts needed to move it back safely.
type Move struct {
	From    string    `json:"from"`
	To      string    `json:"to"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// Journal is %APPDATA%\Shelf\last-sort.json: the record of the last sort.
type Journal struct {
	Version  int       `json:"version"`
	Root     string    `json:"root"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Created  []string  `json:"created"` // type folders this sort created (names)
	Moves    []Move    `json:"moves"`
}

// Result reports what a sort or undo did.
type Result struct {
	Moved   []Move `json:"moved"`
	Skipped []Skip `json:"skipped"`
}

// ErrUnknownPlan means the preview is gone or was replaced; make a new one.
var ErrUnknownPlan = errors.New("this preview is out of date; refresh it and try again")

// Apply moves the chosen files of a plan. names are file names from the plan; anything
// else is ignored. Every file is re-checked first and moved without ever overwriting.
// The journal is saved after each move, so a crash cannot lose the record.
func Apply(p *Plan, names []string, journalPath string, now time.Time) (Result, error) {
	res := Result{Moved: []Move{}, Skipped: []Skip{}}
	if err := CheckRoot(p.Root); err != nil {
		return res, err
	}
	byName := map[string]Item{}
	for _, it := range p.Items {
		byName[it.Name] = it
	}
	j := &Journal{Version: journalVersion, Root: p.Root, Started: now, Created: []string{}, Moves: []Move{}}
	saved := false
	save := func() error {
		saved = true
		return saveJournal(journalPath, j)
	}

	for _, name := range names {
		it, ok := byName[name]
		if !ok {
			res.Skipped = append(res.Skipped, Skip{Name: name, Reason: "not in the preview"})
			continue
		}
		src := filepath.Join(p.Root, it.Name)
		if reason := checkSource(src, it.Size, it.ModTime); reason != "" {
			res.Skipped = append(res.Skipped, Skip{Name: name, Reason: reason})
			continue
		}
		catDir := filepath.Join(p.Root, it.Category)
		created, err := ensureDir(catDir)
		if err != nil {
			res.Skipped = append(res.Skipped, Skip{Name: name, Reason: err.Error()})
			continue
		}
		if created {
			j.Created = append(j.Created, it.Category)
			if err := save(); err != nil {
				return res, fmt.Errorf("save journal: %w", err)
			}
		}
		dst, err := moveUnique(src, catDir, filepath.Base(it.Dest))
		if err != nil {
			res.Skipped = append(res.Skipped, Skip{Name: name, Reason: err.Error()})
			continue
		}
		m := Move{From: src, To: dst, Size: it.Size, ModTime: it.ModTime}
		j.Moves = append(j.Moves, m)
		res.Moved = append(res.Moved, m)
		if err := save(); err != nil {
			return res, fmt.Errorf("file moved but the undo record could not be saved: %w", err)
		}
	}
	if saved {
		j.Finished = time.Now()
		if err := save(); err != nil {
			return res, fmt.Errorf("save journal: %w", err)
		}
	}
	return res, nil
}

// checkSource returns why src can no longer be moved, or "" if it is unchanged.
func checkSource(src string, size int64, mod time.Time) string {
	fi, err := os.Lstat(src)
	switch {
	case err != nil:
		return "no longer there"
	case !fi.Mode().IsRegular() || fsinfo.IsReparse(fi):
		return ReasonLinked
	case fi.Size() != size || !fi.ModTime().Equal(mod):
		return "changed since the preview"
	}
	return ""
}

// ensureDir makes sure dir is a real folder, creating it if needed.
func ensureDir(dir string) (created bool, err error) {
	fi, err := os.Lstat(dir)
	if err == nil {
		if !fi.IsDir() || fsinfo.IsReparse(fi) {
			return false, fmt.Errorf("%s exists but is not a plain folder", filepath.Base(dir))
		}
		return false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return false, err
	}
	return true, nil
}

// moveUnique moves src into dir as name, or "name (n).ext" if that is taken by now.
func moveUnique(src, dir, name string) (string, error) {
	for n := 0; n < 1000; n++ {
		cand := name
		if n > 0 {
			cand = numbered(name, n)
		}
		dst := filepath.Join(dir, cand)
		err := moveNoReplace(src, dst)
		if err == nil {
			return dst, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("no free file name in the destination")
}

// Status summarizes the journal for the UI.
type Status struct {
	CanUndo bool      `json:"canUndo"`
	Root    string    `json:"root,omitempty"`
	When    time.Time `json:"when,omitzero"`
	Files   int       `json:"files"`
}

// ReadStatus reports whether there is a sort to undo.
func ReadStatus(journalPath string) Status {
	j, err := loadJournal(journalPath)
	if err != nil || len(j.Moves) == 0 {
		return Status{}
	}
	return Status{CanUndo: true, Root: j.Root, When: j.Started, Files: len(j.Moves)}
}

// ErrNothingToUndo means there is no journal, or it is empty.
var ErrNothingToUndo = errors.New("there is no sort to undo")

// Undo moves the files of the last sort back, newest first. A file goes back only if it
// is unchanged and its old spot is still free; anything else is skipped and kept in the
// journal so a later undo can retry. Type folders the sort created are removed only if
// they are empty. root must match the folder the sort ran in.
func Undo(journalPath, root string) (Result, error) {
	res := Result{Moved: []Move{}, Skipped: []Skip{}}
	j, err := loadJournal(journalPath)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(j.Moves) == 0 && len(j.Created) == 0) {
		return res, ErrNothingToUndo
	}
	if err != nil {
		return res, err
	}
	if fsinfo.Key(j.Root) != fsinfo.Key(root) {
		return res, fmt.Errorf("the last sort was in %s; set Downloads back to that folder to undo it", j.Root)
	}
	if err := CheckRoot(j.Root); err != nil {
		return res, err
	}
	var keep []Move
	for i := len(j.Moves) - 1; i >= 0; i-- {
		m := j.Moves[i]
		name := filepath.Base(m.From)
		if !validMove(j.Root, m) {
			res.Skipped = append(res.Skipped, Skip{Name: name, Reason: "record does not look like a Shelf sort"})
			continue
		}
		if reason := checkSource(m.To, m.Size, m.ModTime); reason != "" {
			res.Skipped = append(res.Skipped, Skip{Name: name, Reason: "sorted copy " + reason})
			keep = append(keep, m)
			continue
		}
		if err := moveNoReplace(m.To, m.From); err != nil {
			reason := err.Error()
			if errors.Is(err, fs.ErrExist) {
				reason = "something new is in its old spot"
			}
			res.Skipped = append(res.Skipped, Skip{Name: name, Reason: reason})
			keep = append(keep, m)
			continue
		}
		res.Moved = append(res.Moved, m)
	}
	var keepDirs []string
	for _, c := range j.Created {
		if !isCategory(c) {
			continue
		}
		dir := filepath.Join(j.Root, c)
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			if os.Remove(dir) == nil { // os.Remove never deletes a folder that has files
				continue
			}
		}
		if _, err := os.Lstat(dir); err == nil {
			keepDirs = append(keepDirs, c)
		}
	}
	// What could not be undone stays in the journal (oldest first) for a later retry.
	for l, r := 0, len(keep)-1; l < r; l, r = l+1, r-1 {
		keep[l], keep[r] = keep[r], keep[l]
	}
	j.Moves, j.Created = nonNilMoves(keep), nonNilStrings(keepDirs)
	if len(j.Moves) == 0 {
		j.Created = []string{}
	}
	if err := saveJournal(journalPath, j); err != nil {
		return res, fmt.Errorf("files moved back, but the undo record could not be updated: %w", err)
	}
	return res, nil
}

// validMove checks a journal entry has the shape Shelf writes: From is a file directly in
// root and To is a file directly in one of root's type folders.
func validMove(root string, m Move) bool {
	if fsinfo.Key(filepath.Dir(m.From)) != fsinfo.Key(root) || !fsinfo.IsPlainName(filepath.Base(m.From)) {
		return false
	}
	cat := filepath.Dir(m.To)
	return fsinfo.Key(filepath.Dir(cat)) == fsinfo.Key(root) && isCategory(filepath.Base(cat)) &&
		fsinfo.IsPlainName(filepath.Base(m.To)) && fsinfo.CheckNoLinks(root, cat) == nil
}

func loadJournal(path string) (*Journal, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var j Journal
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, fmt.Errorf("undo record %s is damaged: %w", path, err)
	}
	if j.Version != journalVersion || j.Root == "" {
		return nil, fmt.Errorf("undo record %s has an unknown format", path)
	}
	return &j, nil
}

func saveJournal(path string, j *Journal) error {
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, raw)
}

func nonNilMoves(m []Move) []Move {
	if m == nil {
		return []Move{}
	}
	return m
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// String is for logs.
func (r Result) String() string {
	return fmt.Sprintf("%d moved, %d skipped", len(r.Moved), len(r.Skipped))
}
