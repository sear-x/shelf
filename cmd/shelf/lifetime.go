package main

import (
	"context"
	"log"
	"os/exec"
	"time"
)

const (
	// handoffGrace: if the browser process exits this quickly, it handed the window to an
	// already-running browser (e.g. a second Shelf launch), so we fall back to heartbeats.
	handoffGrace = 3 * time.Second
	// idleTimeout: in heartbeat mode, exit after this long without hearing from the page.
	// It is well above 60s because browsers throttle timers in hidden tabs to once a minute.
	idleTimeout = 90 * time.Second
	checkEvery  = 2 * time.Second
)

// idleFor is how long the page has been silent: since its last heartbeat, or since
// startup if it never checked in.
func idleFor(now, start, lastBeat time.Time) time.Duration {
	ref := start
	if lastBeat.After(start) {
		ref = lastBeat
	}
	return now.Sub(ref)
}

// waitForExit blocks until Shelf should quit:
//   - the app window process exits (normal case: the user closed the window), or
//   - in heartbeat mode (no window process to watch), the page has been silent for idleTimeout, or
//   - ctx is cancelled (Ctrl+C in development).
func waitForExit(ctx context.Context, win *exec.Cmd, lastBeat func() time.Time, logger *log.Logger) {
	start := time.Now()
	var exited chan struct{}
	if win != nil {
		exited = make(chan struct{})
		go func() {
			_ = win.Wait()
			close(exited)
		}()
	}
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Print("interrupted")
			return
		case <-exited:
			if time.Since(start) > handoffGrace {
				logger.Print("app window closed")
				return
			}
			logger.Print("browser handed the window to an existing process; watching heartbeats instead")
			exited, win = nil, nil
		case now := <-ticker.C:
			if win == nil && idleFor(now, start, lastBeat()) > idleTimeout {
				logger.Print("no heartbeat from the page; exiting")
				return
			}
		}
	}
}
