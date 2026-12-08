// Package cleanup suggests throwaway folders and idle caches that could go to the
// Recycle Bin. It only reads: it classifies scan results and checks paths, and never
// creates, changes, moves or deletes anything (enforced by cleanup_test.go). Recycling
// happens in the server, through package recycle, after these checks pass again.
package cleanup

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"shelf/internal/config"
	"shelf/internal/fsinfo"
	"shelf/internal/scan"
)

// Confidence groups suggestions.
type Confidence string

const (
	Safe      Confidence = "safe"      // fine to recycle
	Review    Confidence = "review"    // probably fine; look first
	Protected Confidence = "protected" // matched a rule, but Shelf will never offer it
)

// Suggestion kinds.
const (
	KindFolder = "folder" // the whole project folder
	KindCaches = "caches" // the project's cache folders (node_modules, .venv, ...)
)

// Thresholds. All rules are deterministic and use only scan results and the clock.
const (
	RecentWindow   = 7 * 24 * time.Hour  // anything changed this recently is protected
	ReviewIdle     = 14 * 24 * time.Hour // idle time before a stale folder is worth a look
	CachesIdle     = 30 * 24 * time.Hour // idle time before a project's caches are offered
	ThrowawayMax   = 200 << 20           // throwaway folders bigger than this need a review
	UtilityMin     = 1 << 30             // a non-git folder this big is treated as a tool or data folder
	CachesMin      = 50 << 20            // caches smaller than this are not worth a suggestion
	maxSuggestions = 500
)

// Input is one indexed project plus the user's pin.
type Input struct {
	Project scan.Project
	Pinned  bool
}

// Suggestion is one thing Shelf could send to the Recycle Bin.
type Suggestion struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	ProjectID  string     `json:"projectId"`
	Name       string     `json:"name"`
	Path       string     `json:"path"`
	Rels       []string   `json:"rels,omitempty"` // for KindCaches: the cache folders, relative to Path
	Bytes      int64      `json:"bytes"`
	Modified   time.Time  `json:"modified"`
	Confidence Confidence `json:"confidence"`
	Reason     string     `json:"reason"`
	Git        string     `json:"git"` // plain-English git state
}

// Report is the advisor's full answer.
type Report struct {
	Safe      []Suggestion `json:"safe"`
	Review    []Suggestion `json:"review"`
	Protected []Suggestion `json:"protected"`
	Kept      []Suggestion `json:"kept"`      // suggestions the user chose to keep
	Measuring int          `json:"measuring"` // projects skipped because their size is not known yet
}

// Find returns the suggestion with id from Safe, Review or Protected.
func (r Report) Find(id string) (Suggestion, bool) {
	for _, list := range [][]Suggestion{r.Safe, r.Review, r.Protected, r.Kept} {
		for _, s := range list {
			if s.ID == id {
				return s, true
			}
		}
	}
	return Suggestion{}, false
}

// SuggestionID is a stable id for one kind of suggestion on one folder.
func SuggestionID(kind, path string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + fsinfo.Key(path)))
	return "c" + hex.EncodeToString(sum[:8])
}

var (
	// Folders AI tools and test harnesses create for one run.
	throwawayNames = []*regexp.Regexp{
		regexp.MustCompile(`^kr-[a-z0-9]{3,8}$`),
		regexp.MustCompile(`^jd-[a-z0-9]+-q[0-9]+$`),
		regexp.MustCompile(`scratch`),
		regexp.MustCompile(`^(tmp|temp)[-_]`),
	}
	archiveName = regexp.MustCompile(`(?i)(^|[-_ .])(archive|archived|export|exported|backup|bak|old|copy)([-_ .(]|$)`)
	versionName = regexp.MustCompile(`(?i)^(.+?)[-_ ]v([0-9]{1,2})$`)
)

// throwaway reports why path looks like a one-off AI run folder ("" if it does not).
func throwaway(path string) string {
	key := fsinfo.Key(path)
	if strings.Contains(key, `\eval-harness\`) || strings.HasSuffix(filepath.Dir(key), `\eval-harness`) {
		return "Eval-harness run folder"
	}
	name := strings.ToLower(filepath.Base(path))
	for _, re := range throwawayNames {
		if re.MatchString(name) {
			return "Looks like a one-off AI test or scratch folder"
		}
	}
	return ""
}

// snapshot reports why name looks like an archive, export or old version of another
// indexed project ("" if it does not). names holds every indexed project name, lowercased.
func snapshot(name string, names map[string]int) string {
	if archiveName.MatchString(name) {
		return "Name looks like an archive, export or backup copy"
	}
	// "app-v2" is a snapshot only if a newer copy exists: "app-v3", or plain "app".
	// The newest version is never suggested.
	if base, v, ok := splitVersion(name); ok {
		if names[base] > 0 {
			return fmt.Sprintf("Looks like an older snapshot of %q", base)
		}
		for n, c := range names {
			if b2, v2, ok := splitVersion(n); c > 0 && ok && b2 == base && v2 > v {
				return fmt.Sprintf("Older version: %q also exists", n)
			}
		}
	}
	return ""
}

// splitVersion splits "App-v3" into ("app", 3).
func splitVersion(name string) (string, int, bool) {
	m := versionName.FindStringSubmatch(name)
	if m == nil {
		return "", 0, false
	}
	v, _ := strconv.Atoi(m[2]) // the pattern only matches 1-2 digits
	return strings.ToLower(m[1]), v, true
}

// Classify sorts every measured project into Safe, Review or Protected (or leaves it
// out when no rule matches). kept holds suggestion ids the user chose to keep.
func Classify(items []Input, kept map[string]time.Time, now time.Time) Report {
	r := Report{Safe: []Suggestion{}, Review: []Suggestion{}, Protected: []Suggestion{}, Kept: []Suggestion{}}
	names := map[string]int{}
	for _, it := range items {
		names[strings.ToLower(it.Project.Name)]++
	}
	for _, it := range items {
		p := it.Project
		if !p.Size.Done || p.Size.Stale {
			r.Measuring++
			continue
		}
		s, ok := suggest(it, items, names, now)
		if !ok {
			continue
		}
		switch {
		case s.Confidence == Protected:
			r.Protected = append(r.Protected, s)
		case !kept[s.ID].IsZero():
			r.Kept = append(r.Kept, s)
		case s.Confidence == Safe:
			r.Safe = append(r.Safe, s)
		default:
			r.Review = append(r.Review, s)
		}
	}
	for _, list := range []*[]Suggestion{&r.Safe, &r.Review, &r.Protected, &r.Kept} {
		sort.SliceStable(*list, func(i, j int) bool {
			a, b := (*list)[i], (*list)[j]
			if a.Bytes != b.Bytes {
				return a.Bytes > b.Bytes
			}
			return strings.ToLower(a.Path) < strings.ToLower(b.Path)
		})
		if len(*list) > maxSuggestions {
			*list = (*list)[:maxSuggestions]
		}
	}
	return r
}

// suggest finds the first matching rule for one project, then applies protection.
// A folder suggestion wins over a caches suggestion for the same project.
func suggest(it Input, all []Input, names map[string]int, now time.Time) (Suggestion, bool) {
	p := it.Project
	idle := now.Sub(p.Modified)
	base := Suggestion{
		ProjectID: p.ID, Name: p.Name, Path: p.Path, Modified: p.Modified, Git: GitSummary(p.Git),
	}

	if s, ok := folderRule(p, idle, names); ok {
		s.ID, s.Kind, s.Bytes = SuggestionID(KindFolder, p.Path), KindFolder, p.Size.Total
		s.ProjectID, s.Name, s.Path, s.Modified, s.Git = base.ProjectID, base.Name, base.Path, base.Modified, base.Git
		if why := protectFolder(it, all, idle, s.throwaway); why != "" {
			s.Confidence, s.Reason = Protected, why+". (Matched: "+lowerFirst(s.Reason)+")"
		}
		return s.Suggestion, true
	}

	rels, bytes := cacheDirs(p)
	if bytes >= CachesMin && idle >= CachesIdle {
		s := base
		s.ID, s.Kind, s.Rels, s.Bytes = SuggestionID(KindCaches, p.Path), KindCaches, rels, bytes
		s.Confidence = Safe
		s.Reason = fmt.Sprintf("%s of rebuildable caches (%s) in a project untouched for %s; your tools recreate them when needed",
			fmtBytes(bytes), strings.Join(firstN(baseNames(rels), 3), ", "), fmtAge(idle))
		if why := protectCaches(it, idle); why != "" {
			s.Confidence, s.Reason = Protected, why+". (Matched: idle caches)"
		}
		return s, true
	}
	return Suggestion{}, false
}

type folderMatch struct {
	Suggestion
	throwaway bool
}

// folderRule decides whether the whole folder is a candidate, before protection.
func folderRule(p scan.Project, idle time.Duration, names map[string]int) (folderMatch, bool) {
	g := p.Git
	m := folderMatch{}
	switch {
	case p.Size.Total == 0 && p.Size.Files == 0:
		m.Confidence, m.Reason = Safe, "Empty folder (0 B, no files)"
		return m, true

	case throwaway(p.Path) != "":
		why := throwaway(p.Path)
		m.throwaway = true
		switch {
		case idle < RecentWindow:
			m.Confidence, m.Reason = Safe, why // protection reports it as recent
		case p.Size.Total > ThrowawayMax:
			m.Confidence, m.Reason = Review, fmt.Sprintf("%s, but large (%s)", why, fmtBytes(p.Size.Total))
		case localOnly(g):
			m.Confidence, m.Reason = Review, fmt.Sprintf("%s, %s, untouched for %s; its git history exists only on this PC",
				why, fmtBytes(p.Size.Total), fmtAge(idle))
		default:
			m.Confidence, m.Reason = Safe, fmt.Sprintf("%s, %s, untouched for %s, %s",
				why, fmtBytes(p.Size.Total), fmtAge(idle), remoteNote(g))
		}
		return m, true

	// Archive and export copies are snapshots by nature: only the general "changed
	// recently" protection holds them back, not the longer idle rule below.
	case snapshot(p.Name, names) != "":
		m.Confidence, m.Reason = Review, fmt.Sprintf("%s; untouched for %s (%s)", snapshot(p.Name, names), fmtAge(idle), fmtBytes(p.Size.Total))
		return m, true

	case !g.Repo && idle >= ReviewIdle:
		m.Confidence, m.Reason = Review, fmt.Sprintf("Not a git repository and untouched for %s (%s)", fmtAge(idle), fmtBytes(p.Size.Total))
		return m, true
	}
	return m, false
}

// protectFolder returns why a whole folder must never be offered ("" if it may be).
func protectFolder(it Input, all []Input, idle time.Duration, isThrowaway bool) string {
	p, g := it.Project, it.Project.Git
	switch {
	case it.Pinned:
		return "Pinned"
	case g.Error != "":
		return "Git could not read this repository"
	case g.Changed+g.Untracked+g.Conflicts > 0:
		return fmt.Sprintf("Has uncommitted changes (%d changed, %d untracked)", g.Changed, g.Untracked)
	case g.Ahead > 0:
		return fmt.Sprintf("Has %d commit(s) not pushed", g.Ahead)
	case localOnly(g) && !isThrowaway:
		return "Its git history exists only on this PC (no remote)"
	case idle < RecentWindow:
		return fmt.Sprintf("Changed recently (%s ago)", fmtAge(idle))
	case p.Size.Errors > 0:
		return "Some subfolders could not be read, so its size and contents are not fully known"
	case !g.Repo && p.Size.Total >= UtilityMin:
		return fmt.Sprintf("Large folder without git (%s); looks like a tool or data folder", fmtBytes(p.Size.Total))
	}
	for _, o := range all {
		if fsinfo.StrictlyInside(p.Path, o.Project.Path) {
			return fmt.Sprintf("Contains another tracked project (%s)", o.Project.Name)
		}
	}
	return ""
}

// protectCaches returns why a project's caches must not be offered ("" if they may be).
func protectCaches(it Input, idle time.Duration) string {
	g := it.Project.Git
	switch {
	case it.Pinned:
		return "Pinned"
	case g.Error != "":
		return "Git could not read this repository"
	case g.Changed+g.Untracked+g.Conflicts > 0:
		return "Has uncommitted changes"
	case idle < RecentWindow:
		return "Changed recently"
	}
	return ""
}

// localOnly is a repository with commits but no upstream to restore them from.
func localOnly(g scan.GitInfo) bool {
	return g.Repo && g.Upstream == "" && !g.LastCommit.IsZero()
}

func remoteNote(g scan.GitInfo) string {
	switch {
	case !g.Repo:
		return "no git"
	case g.LastCommit.IsZero():
		return "git repository with no commits"
	default:
		return "everything is pushed"
	}
}

// GitSummary describes git state in a few words.
func GitSummary(g scan.GitInfo) string {
	switch {
	case !g.Repo:
		return "No git"
	case g.Error != "":
		return "Git error"
	case g.Changed+g.Untracked+g.Conflicts > 0:
		return fmt.Sprintf("%d uncommitted", g.Changed+g.Untracked)
	case g.Ahead > 0:
		return fmt.Sprintf("%d unpushed", g.Ahead)
	case g.LastCommit.IsZero():
		return "Git, no commits"
	case g.Upstream == "":
		return "Clean, local only"
	default:
		return "Clean, pushed"
	}
}

func cacheDirs(p scan.Project) ([]string, int64) {
	var rels []string
	var n int64
	for _, d := range p.Size.BloatDirs {
		if d.Kind == config.KindCache || d.Kind == "" {
			rels = append(rels, d.Rel)
			n += d.Bytes
		}
	}
	return rels, n
}

func baseNames(rels []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range rels {
		b := filepath.Base(r)
		if !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	return out
}

func firstN(s []string, n int) []string {
	if len(s) > n {
		return append(s[:n:n], "…")
	}
	return s
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func fmtAge(d time.Duration) string {
	days := int(d.Hours() / 24)
	switch {
	case days >= 2:
		return fmt.Sprintf("%d days", days)
	case days == 1:
		return "1 day"
	case d >= time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return "minutes"
	}
}

func fmtBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
