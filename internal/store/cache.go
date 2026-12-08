package store

import (
	"encoding/json"
	"os"
	"time"

	"shelf/internal/scan"
)

const cacheVersion = 1

type cacheFile struct {
	Version  int            `json:"version"`
	SavedAt  time.Time      `json:"savedAt"`
	Projects []scan.Project `json:"projects"`
}

// LoadCache returns the last saved scan, or nil if there is none or it is unreadable.
// The cache is disposable, so a bad cache is simply ignored.
func LoadCache(path string) []scan.Project {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var f cacheFile
	if json.Unmarshal(raw, &f) != nil || f.Version != cacheVersion {
		return nil
	}
	return f.Projects
}

// SaveCache stores the latest scan so the next launch shows data instantly.
func SaveCache(path string, projects []scan.Project) error {
	raw, err := json.Marshal(cacheFile{Version: cacheVersion, SavedAt: time.Now(), Projects: projects})
	if err != nil {
		return err
	}
	return writeFileAtomic(path, raw)
}
