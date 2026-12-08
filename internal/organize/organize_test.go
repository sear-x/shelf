package organize

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"shelf/internal/readonlycheck"
)

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local)

func put(t *testing.T, dir, name, body string, age time.Duration) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	mt := now.Add(-age)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
	return p
}

func names(items []Item) []string {
	var out []string
	for _, i := range items {
		out = append(out, i.Name)
	}
	return out
}

func allNames(p *Plan) []string { return names(p.Items) }

func TestNeverRemovesAll(t *testing.T) {
	readonlycheck.Forbid(t, ".", []string{"RemoveAll", "Rename", "WriteFile", "Create", "OpenFile"})
}

func TestCategoryOf(t *testing.T) {
	cases := map[string]string{
		"a.PDF": "Documents", "b.jpeg": "Images", "setup.msi": "Installers", "x.tar.gz": "Archives",
		"v.mkv": "Video", "s.flac": "Audio", "main.go": "Code", "weird.xyz": "Other", "noext": "Other",
	}
	for in, want := range cases {
		if got := CategoryOf(in); got != want {
			t.Errorf("CategoryOf(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestPlanSkipsAndCategorizes(t *testing.T) {
	dir := t.TempDir()
	day := 24 * time.Hour
	put(t, dir, "report.pdf", "r", 3*day)
	put(t, dir, "fresh.png", "f", time.Hour)
	put(t, dir, "movie.mp4.crdownload", "c", 3*day)
	put(t, dir, "big.iso.part", "p", 3*day)
	put(t, dir, "x.tmp", "t", 3*day)
	put(t, dir, "desktop.ini", "d", 3*day)
	put(t, dir, "~$draft.docx", "l", 3*day)
	put(t, dir, filepath.Join("Images", "inside.png"), "i", 3*day) // folders are never entered

	p, err := MakePlan(dir, now, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := allNames(p); !slices.Equal(got, []string{"report.pdf"}) {
		t.Fatalf("items = %v", got)
	}
	reasons := map[string]string{}
	for _, s := range p.Skipped {
		reasons[s.Name] = s.Reason
	}
	want := map[string]string{
		"fresh.png": ReasonRecent, "movie.mp4.crdownload": ReasonPartial, "big.iso.part": ReasonPartial,
		"x.tmp": ReasonPartial, "~$draft.docx": ReasonHidden,
	}
	for n, r := range want {
		if reasons[n] != r {
			t.Errorf("%s: reason %q, want %q", n, reasons[n], r)
		}
	}
	// Windows housekeeping files are ignored quietly: not sorted and not listed.
	if _, listed := reasons["desktop.ini"]; listed {
		t.Error("desktop.ini should not be listed as left alone")
	}

	p, _ = MakePlan(dir, now, true)
	if !slices.Contains(allNames(p), "fresh.png") {
		t.Error("includeRecent should include fresh.png")
	}
	// Making a plan changes nothing.
	if _, err := os.Stat(filepath.Join(dir, "Documents")); err == nil {
		t.Error("plan created a folder")
	}
}

func TestPlanCollisions(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "a.pdf", "1", 48*time.Hour)
	put(t, dir, filepath.Join("Documents", "a.pdf"), "old", 48*time.Hour)
	put(t, dir, filepath.Join("Documents", "a (1).pdf"), "old", 48*time.Hour)
	p, err := MakePlan(dir, now, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 || p.Items[0].Dest != filepath.Join("Documents", "a (2).pdf") {
		t.Fatalf("items %+v", p.Items)
	}
}

func TestPlanRejectsJunctionRoot(t *testing.T) {
	if _, err := MakePlan("relative", now, false); err == nil {
		t.Error("relative root accepted")
	}
	if _, err := MakePlan(filepath.Join(t.TempDir(), "missing"), now, false); err == nil {
		t.Error("missing root accepted")
	}
}

func TestApplyNeverOverwritesAndJournals(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(t.TempDir(), "last-sort.json")
	put(t, dir, "a.pdf", "new-a", 48*time.Hour)
	put(t, dir, "b.png", "new-b", 48*time.Hour)
	put(t, dir, "c.zip", "new-c", 48*time.Hour)
	p, err := MakePlan(dir, now, false)
	if err != nil {
		t.Fatal(err)
	}
	// After the preview: a file appears at a.pdf's destination, and c.zip changes.
	put(t, dir, filepath.Join("Documents", "a.pdf"), "someone else", time.Hour)
	put(t, dir, "c.zip", "changed!", time.Hour)

	res, err := Apply(p, []string{"a.pdf", "b.png", "c.zip", "not-in-plan.txt"}, journal, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 2 || len(res.Skipped) != 2 {
		t.Fatalf("result %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Documents", "a.pdf")); string(b) != "someone else" {
		t.Fatal("existing destination was overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "Documents", "a (1).pdf")); string(b) != "new-a" {
		t.Fatal("a.pdf should land as a (1).pdf")
	}
	if _, err := os.Stat(filepath.Join(dir, "c.zip")); err != nil {
		t.Fatal("changed file must stay")
	}

	var j Journal
	raw, _ := os.ReadFile(journal)
	if err := json.Unmarshal(raw, &j); err != nil {
		t.Fatal(err)
	}
	if len(j.Moves) != 2 || j.Finished.IsZero() || !slices.Equal(j.Created, []string{"Images"}) {
		t.Fatalf("journal %+v", j)
	}
	if entries, _ := os.ReadDir(filepath.Dir(journal)); len(entries) != 1 {
		t.Error("temp files left next to the journal")
	}
}

func TestUndoRoundTripAndRefusals(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(t.TempDir(), "last-sort.json")
	put(t, dir, "a.pdf", "A", 48*time.Hour)
	put(t, dir, "b.png", "B", 48*time.Hour)
	put(t, dir, "c.mp3", "C", 48*time.Hour)
	p, _ := MakePlan(dir, now, false)
	if _, err := Apply(p, allNames(p), journal, now); err != nil {
		t.Fatal(err)
	}
	if st := ReadStatus(journal); !st.CanUndo || st.Files != 3 {
		t.Fatalf("status %+v", st)
	}

	// Something new takes a.pdf's old spot; c.mp3's sorted copy is edited.
	put(t, dir, "a.pdf", "NEW", time.Hour)
	put(t, dir, filepath.Join("Audio", "c.mp3"), "edited", time.Hour)

	if _, err := Undo(journal, t.TempDir()); err == nil || !strings.Contains(err.Error(), "last sort was in") {
		t.Errorf("undo with a different root: %v", err)
	}
	res, err := Undo(journal, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 1 || len(res.Skipped) != 2 {
		t.Fatalf("undo result %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.pdf")); string(b) != "NEW" {
		t.Fatal("undo overwrote the new a.pdf")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.png")); string(b) != "B" {
		t.Fatal("b.png not restored")
	}
	if _, err := os.Stat(filepath.Join(dir, "Images")); err == nil {
		t.Error("empty Images folder should be removed")
	}
	if _, err := os.Stat(filepath.Join(dir, "Documents", "a.pdf")); err != nil {
		t.Error("Documents (not empty) must stay")
	}
	// The two that could not be undone stay in the journal for a retry.
	if st := ReadStatus(journal); st.Files != 2 {
		t.Fatalf("journal should keep 2 moves, status %+v", st)
	}

	// Free the spot and retry: a.pdf comes back; c.mp3 (edited) still refuses.
	if err := os.Remove(filepath.Join(dir, "a.pdf")); err != nil {
		t.Fatal(err)
	}
	res, err = Undo(journal, dir)
	if err != nil || len(res.Moved) != 1 || len(res.Skipped) != 1 {
		t.Fatalf("retry: %+v %v", res, err)
	}
}

func TestUndoRejectsTamperedJournal(t *testing.T) {
	dir := t.TempDir()
	journal := filepath.Join(t.TempDir(), "last-sort.json")
	victim := put(t, t.TempDir(), "secret.txt", "s", 48*time.Hour)
	fi, _ := os.Stat(victim)
	j := Journal{Version: journalVersion, Root: dir, Created: []string{}, Moves: []Move{{
		From: filepath.Join(dir, "stolen.txt"), To: victim, Size: fi.Size(), ModTime: fi.ModTime(),
	}}}
	raw, _ := json.Marshal(j)
	if err := os.WriteFile(journal, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Undo(journal, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Moved) != 0 {
		t.Fatal("moved a file from outside the Downloads type folders")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatal("victim file moved")
	}
}

func TestUndoNothing(t *testing.T) {
	if _, err := Undo(filepath.Join(t.TempDir(), "none.json"), t.TempDir()); err != ErrNothingToUndo {
		t.Fatalf("got %v", err)
	}
}
