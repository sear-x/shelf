package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"os/exec"
	"time"

	"shelf/internal/fsutil"
	"shelf/internal/taskbar"
	"shelf/web"
)

// appIdentity is how Shelf presents itself to Windows: name, icon and AppUserModelID.
func appIdentity(exe, iconPath string) taskbar.Identity {
	return taskbar.Identity{
		AppID:       taskbar.AppID,
		Name:        "Shelf",
		Exe:         exe,
		IconPath:    iconPath,
		ICO:         web.ICO(),
		Description: "Your local AI projects, git state and cleanup",
	}
}

// writeIcon keeps a copy of the icon at path (rewritten only when it changed), for
// the taskbar's relaunch icon.
func writeIcon(path string) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, web.ICO()) {
		return nil
	}
	return fsutil.WriteFileAtomic(path, web.ICO())
}

const (
	brandPoll    = 250 * time.Millisecond
	brandTimeout = 30 * time.Second
)

// brandRepeats re-applies the identity shortly after the first time, in case the
// browser sets its own icon again once the page's favicon finishes loading.
var brandRepeats = []time.Duration{2 * time.Second, 6 * time.Second}

// brandWindow waits for the app window to appear and the page to load, then gives the
// window Shelf's taskbar identity and icon. It is cosmetic: failures are only logged.
func brandWindow(ctx context.Context, win *exec.Cmd, pageLoaded func() bool, id taskbar.Identity, logger *log.Logger) {
	if win == nil || win.Process == nil {
		return
	}
	pid := win.Process.Pid
	deadline := time.Now().Add(brandTimeout)
	for !pageLoaded() || !brandOnce(pid, id, logger) {
		if time.Now().After(deadline) {
			logger.Print("taskbar identity: app window not found")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(brandPoll):
		}
	}
	logger.Print("taskbar identity applied")
	for _, d := range brandRepeats {
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
			brandOnce(pid, id, logger)
		}
	}
}

func brandOnce(pid int, id taskbar.Identity, logger *log.Logger) bool {
	n, err := taskbar.Brand(pid, id)
	if err != nil {
		logger.Printf("taskbar identity: %v", err)
	}
	return n > 0
}
