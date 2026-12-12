package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"shelf/internal/fsutil"
	"shelf/internal/taskbar"
	"shelf/web"
)

// installPaths are where -install puts Shelf: a per-user copy of the program (no admin
// rights needed) and a Start menu shortcut.
type installPaths struct {
	Dir, Exe, Icon, Shortcut string
}

func defaultInstallPaths() (installPaths, error) {
	local, err := os.UserCacheDir() // %LOCALAPPDATA%
	if err != nil {
		return installPaths{}, err
	}
	roaming, err := os.UserConfigDir() // %APPDATA%
	if err != nil {
		return installPaths{}, err
	}
	dir := filepath.Join(local, "Programs", "Shelf")
	return installPaths{
		Dir:      dir,
		Exe:      filepath.Join(dir, "shelf.exe"),
		Icon:     filepath.Join(dir, "shelf.ico"),
		Shortcut: filepath.Join(roaming, "Microsoft", "Windows", "Start Menu", "Programs", "Shelf.lnk"),
	}, nil
}

// install copies the running program to p.Exe and adds the Start menu shortcut.
// Running it again updates both.
func install(p installPaths) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return err
	}
	if !samePath(self, p.Exe) {
		if err := copyFile(self, p.Exe); err != nil {
			return fmt.Errorf("copy Shelf to %s (close Shelf if it is running from there): %w", p.Dir, err)
		}
	}
	if err := fsutil.WriteFileAtomic(p.Icon, web.ICO()); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.Shortcut), 0o755); err != nil {
		return err
	}
	return taskbar.CreateShortcut(p.Shortcut, appIdentity(p.Exe, p.Icon))
}

// uninstall removes only what install created: the shortcut, the program copy and its
// icon, and the folder if that leaves it empty. Settings and data are kept.
func uninstall(p installPaths) error {
	self, _ := os.Executable()
	var errs []error
	remove := func(path string) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	remove(p.Shortcut)
	remove(p.Icon)
	if samePath(self, p.Exe) {
		errs = append(errs, fmt.Errorf("Shelf is running from %s; delete that folder after it closes", p.Dir))
	} else {
		remove(p.Exe)
		_ = os.Remove(p.Dir) // only succeeds when empty
	}
	return errors.Join(errs...)
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// copyFile copies src over dst through a temporary file, so a failed copy never
// leaves a half-written program behind.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".shelf-*.exe")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
