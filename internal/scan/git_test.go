package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseStatus(t *testing.T) {
	out := "# branch.oid 1234567890abcdef\r\n" +
		"# branch.head main\r\n" +
		"# branch.upstream origin/main\r\n" +
		"# branch.ab +2 -3\r\n" +
		"1 .M N... 100644 100644 100644 aaa bbb file.go\r\n" +
		"2 R. N... 100644 100644 100644 aaa bbb R100 new.go\told.go\r\n" +
		"u UU N... 100644 100644 100644 100644 a b c conflict.go\r\n" +
		"? untracked.txt\r\n" +
		"? other/\r\n"
	var g GitInfo
	parseStatus(out, &g)
	if g.Branch != "main" || g.Upstream != "origin/main" || g.Ahead != 2 || g.Behind != 3 {
		t.Errorf("branch info: %+v", g)
	}
	if g.Changed != 3 || g.Conflicts != 1 || g.Untracked != 2 {
		t.Errorf("counts: %+v", g)
	}
}

func TestParseStatusDetached(t *testing.T) {
	var g GitInfo
	parseStatus("# branch.oid abcdef1234\n# branch.head (detached)\n", &g)
	if !g.Detached || g.Branch != "abcdef1" {
		t.Errorf("got %+v", g)
	}
}

func TestReadGitSkipsNonRepo(t *testing.T) {
	called := false
	run := func(context.Context, string, ...string) (string, error) { called = true; return "", nil }
	g := ReadGit(context.Background(), t.TempDir(), run)
	if g.Repo || called {
		t.Errorf("non-repo: got %+v, runner called: %v", g, called)
	}
}

func TestReadGitRealRepo(t *testing.T) {
	requireGit(t)
	base := t.TempDir()
	origin := filepath.Join(base, "origin")
	mkdir(t, origin)
	gitTest(t, origin, "init")
	writeFile(t, filepath.Join(origin, "README.md"), 5)
	gitTest(t, origin, "add", ".")
	gitTest(t, origin, "commit", "-m", "first")

	clone := filepath.Join(base, "my project (clone)")
	gitTest(t, base, "clone", origin, clone)
	writeFile(t, filepath.Join(clone, "new.txt"), 5)
	gitTest(t, clone, "add", ".")
	gitTest(t, clone, "commit", "-m", "second") // ahead by 1
	if err := os.WriteFile(filepath.Join(clone, "README.md"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(clone, "scratch.txt"), 1)

	g := ReadGit(context.Background(), clone, RunGit)
	if g.Error != "" {
		t.Fatalf("git error: %s", g.Error)
	}
	if !g.Repo || g.Branch != "main" || g.Upstream != "origin/main" {
		t.Errorf("repo info: %+v", g)
	}
	if g.Ahead != 1 || g.Behind != 0 || g.Changed != 1 || g.Untracked != 1 {
		t.Errorf("counts: %+v", g)
	}
	if g.LastCommit.IsZero() {
		t.Error("want last commit time")
	}
}
