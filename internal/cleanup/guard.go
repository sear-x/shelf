package cleanup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"shelf/internal/aihistory"
	"shelf/internal/fsinfo"
)

// Guard holds what a recycle target must never be.
type Guard struct {
	Roots    []string // scan roots: never recycled, and nothing above them either
	Projects []string // every indexed project: a target may not contain another one
	Home     string   // the user's home folder
	Skip     []string // system folders (AppData, temp, Windows, Program Files, ...)
}

// ErrRefused wraps every reason CheckFolder turns a target down.
var ErrRefused = errors.New("refused")

func refuse(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrRefused}, a...)...)
}

// CheckFolder verifies that path is safe to send to the Recycle Bin as a whole: an
// absolute, existing, real folder (no junction or link on the way from the drive), not a
// drive root, home or user folder, not a system folder, not a scan root or above one, and
// not holding another tracked project.
func (g Guard) CheckFolder(path string) error {
	if path == "" || !filepath.IsAbs(path) || filepath.VolumeName(path) == "" {
		return refuse("not an absolute path")
	}
	path = filepath.Clean(path)
	if filepath.Dir(path) == path {
		return refuse("%s is a drive root", path)
	}
	if g.Home != "" && (aihistory.TooBroad(path, g.Home) || fsinfo.Key(filepath.Dir(path)) == fsinfo.Key(g.Home)) {
		return refuse("%s is your home folder or one of its main folders", path)
	}
	for _, s := range g.Skip {
		if s != "" && (fsinfo.Inside(s, path) || fsinfo.Inside(path, s)) {
			return refuse("%s is a system or app-data folder", path)
		}
	}
	for _, r := range g.Roots {
		if fsinfo.Inside(path, r) {
			return refuse("%s is a scan folder (or holds one)", path)
		}
	}
	for _, p := range g.Projects {
		if fsinfo.StrictlyInside(path, p) {
			return refuse("%s holds another tracked project (%s)", path, p)
		}
	}
	if err := fsinfo.CheckNoLinks(filepath.VolumeName(path)+`\`, path); err != nil {
		if errors.Is(err, fsinfo.ErrLinked) {
			return refuse("%v", err)
		}
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return refuse("%s is not a folder", path)
	}
	return nil
}
