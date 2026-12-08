package scan

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"shelf/internal/winproc"
)

// GitInfo is a read-only summary of a project's git state.
type GitInfo struct {
	Repo       bool      `json:"repo"`
	Branch     string    `json:"branch,omitempty"`
	Detached   bool      `json:"detached,omitempty"`
	Upstream   string    `json:"upstream,omitempty"`
	Ahead      int       `json:"ahead"`
	Behind     int       `json:"behind"`
	Changed    int       `json:"changed"`
	Untracked  int       `json:"untracked"`
	Conflicts  int       `json:"conflicts"`
	LastCommit time.Time `json:"lastCommit,omitzero"`
	Error      string    `json:"error,omitempty"`
}

// GitRunner runs a git command in dir and returns stdout. Swappable in tests.
type GitRunner func(ctx context.Context, dir string, args ...string) (string, error)

const gitTimeout = 5 * time.Second

// RunGit runs git without taking optional locks. A plain "git status" may rewrite
// .git/index to refresh cached file stats; --no-optional-locks prevents that,
// so scanning never writes anything inside a project.
func RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{"--no-optional-locks", "-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	winproc.Hide(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return "", err
		}
		return "", fmt.Errorf("%s", firstLine(msg))
	}
	return stdout.String(), nil
}

// ReadGit summarizes git state for dir. Only folders with their own .git are treated
// as repos, so a project is never confused with a parent repository.
func ReadGit(ctx context.Context, dir string, run GitRunner) GitInfo {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return GitInfo{}
	}
	info := GitInfo{Repo: true}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	out, err := run(ctx, dir, "status", "--porcelain=v2", "--branch")
	if err != nil {
		info.Error = err.Error()
		return info
	}
	parseStatus(out, &info)

	if out, err := run(ctx, dir, "log", "-1", "--format=%ct"); err == nil {
		if sec, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err == nil {
			info.LastCommit = time.Unix(sec, 0)
		}
	}
	return info
}

// parseStatus reads `git status --porcelain=v2 --branch` output.
func parseStatus(out string, info *GitInfo) {
	var oid string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case strings.HasPrefix(line, "# branch.oid "):
			oid = strings.TrimPrefix(line, "# branch.oid ")
		case strings.HasPrefix(line, "# branch.head "):
			head := strings.TrimPrefix(line, "# branch.head ")
			if head == "(detached)" {
				info.Detached = true
			} else {
				info.Branch = head
			}
		case strings.HasPrefix(line, "# branch.upstream "):
			info.Upstream = strings.TrimPrefix(line, "# branch.upstream ")
		case strings.HasPrefix(line, "# branch.ab "):
			var a, b int
			if _, err := fmt.Sscanf(line, "# branch.ab +%d -%d", &a, &b); err == nil {
				info.Ahead, info.Behind = a, b
			}
		case strings.HasPrefix(line, "1 "), strings.HasPrefix(line, "2 "):
			info.Changed++
		case strings.HasPrefix(line, "u "):
			info.Conflicts++
			info.Changed++
		case strings.HasPrefix(line, "? "):
			info.Untracked++
		}
	}
	if info.Detached && len(oid) >= 7 {
		info.Branch = oid[:7]
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}
