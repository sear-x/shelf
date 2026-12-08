package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"shelf/internal/fsinfo"
	"shelf/internal/fsutil"
)

// UserSettings are the parts of config.json the user (or the Folders dialog) controls.
type UserSettings struct {
	Roots         []string `json:"roots"`
	ExtraProjects []string `json:"extraProjects"`
	Downloads     string   `json:"downloads,omitempty"`
}

type userFile struct {
	Roots         *[]string `json:"roots"`
	ExtraProjects []string  `json:"extraProjects"`
	Downloads     string    `json:"downloads"`
}

// ReadUser reads config.json. A missing file, or one without "roots", means the
// default root. An explicit empty "roots" list means no roots (extras only).
func ReadUser(path string) (UserSettings, error) {
	def := UserSettings{Roots: []string{DefaultRoot}, ExtraProjects: []string{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return UserSettings{}, fmt.Errorf("read %s: %w", path, err)
	}
	var f userFile
	if err := json.Unmarshal(data, &f); err != nil {
		return UserSettings{}, fmt.Errorf("parse %s: %w", path, err)
	}
	u := def
	if f.Roots != nil {
		u.Roots = cleanList(*f.Roots)
	}
	u.ExtraProjects = cleanList(f.ExtraProjects)
	if f.Downloads != "" {
		u.Downloads = filepath.Clean(f.Downloads)
	}
	return u, nil
}

// SaveUser writes roots, extraProjects and downloads into config.json atomically,
// keeping any other keys the file already has.
func SaveUser(path string, u UserSettings) error {
	doc := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("config file %s is not valid JSON; fix or remove it first: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read %s: %w", path, err)
	}
	set := func(k string, v any) {
		raw, _ := json.Marshal(v)
		doc[k] = raw
	}
	set("roots", nonNil(cleanList(u.Roots)))
	set("extraProjects", nonNil(cleanList(u.ExtraProjects)))
	if u.Downloads != "" {
		set("downloads", filepath.Clean(u.Downloads))
	} else {
		delete(doc, "downloads")
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(out, '\n'))
}

// cleanList cleans paths, drops empties and case-insensitive duplicates.
func cleanList(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if seen[fsinfo.Key(p)] {
			continue
		}
		seen[fsinfo.Key(p)] = true
		out = append(out, p)
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ValidateFolder checks a folder typed by the user: an absolute path to an existing,
// real folder (not a junction), and not a drive root, the home folder or Windows.
// It returns the cleaned path.
func ValidateFolder(p, home string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsAbs(p) || filepath.VolumeName(p) == "" {
		return "", fmt.Errorf("%q: use a full path such as C:\\Projects: %w", p, ErrBadFolder)
	}
	p = filepath.Clean(p)
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return "", fmt.Errorf("%q: device paths are not allowed: %w", p, ErrBadFolder)
	}
	if filepath.Dir(p) == p {
		return "", fmt.Errorf("%q: a whole drive is too broad: %w", p, ErrBadFolder)
	}
	if home != "" && fsinfo.Key(p) == fsinfo.Key(home) {
		return "", fmt.Errorf("%q: the whole home folder is too broad: %w", p, ErrBadFolder)
	}
	if win := os.Getenv("WINDIR"); win != "" && fsinfo.Inside(win, p) {
		return "", fmt.Errorf("%q: Windows system folders are not allowed: %w", p, ErrBadFolder)
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return "", fmt.Errorf("%q does not exist: %w", p, ErrBadFolder)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%q is not a folder: %w", p, ErrBadFolder)
	}
	if fsinfo.IsReparse(fi) {
		return "", fmt.Errorf("%q is a junction or link: %w", p, ErrBadFolder)
	}
	return p, nil
}
