// Package launch opens things outside Shelf: the app window, Explorer and Terminal.
package launch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Browser is a Chromium-based browser that supports --app windows.
type Browser struct {
	Name string // "Edge" or "Chrome"
	Exe  string
}

type browserSpec struct {
	name, exe string
	rel       []string // path relative to Program Files / LocalAppData
}

var browserSpecs = []browserSpec{
	{"Edge", "msedge.exe", []string{"Microsoft", "Edge", "Application", "msedge.exe"}},
	{"Chrome", "chrome.exe", []string{"Google", "Chrome", "Application", "chrome.exe"}},
}

// FindAppBrowser returns Edge if installed, else Chrome.
func FindAppBrowser() (Browser, bool) {
	for _, spec := range browserSpecs {
		for _, p := range candidatePaths(spec) {
			if fileExists(p) {
				return Browser{Name: spec.name, Exe: p}, true
			}
		}
	}
	return Browser{}, false
}

func candidatePaths(spec browserSpec) []string {
	var out []string
	if p := registryAppPath(spec.exe); p != "" {
		out = append(out, p)
	}
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		if base := os.Getenv(env); base != "" {
			out = append(out, filepath.Join(append([]string{base}, spec.rel...)...))
		}
	}
	return out
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// AppWindowArgs builds the command line for a chromeless app window. A dedicated
// profile folder makes the started process own the window, so Shelf can tell when it closes.
func AppWindowArgs(url, profileDir string) []string {
	return []string{
		"--app=" + url,
		"--user-data-dir=" + profileDir,
		"--window-size=1360,860",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-sync",
	}
}

// StartAppWindow launches b as an app window. The caller waits on the returned command.
func StartAppWindow(b Browser, url, profileDir string) (*exec.Cmd, error) {
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return nil, fmt.Errorf("create browser profile folder: %w", err)
	}
	cmd := exec.Command(b.Exe, AppWindowArgs(url, profileDir)...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", b.Name, err)
	}
	return cmd, nil
}

// OpenDefaultBrowser opens url in the user's default browser as a normal tab.
func OpenDefaultBrowser(url string) error {
	return startDetached(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url))
}

// startDetached starts cmd and reaps it in the background.
func startDetached(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
