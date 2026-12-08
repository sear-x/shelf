package main

import (
	"context"
	"io"
	"log"
	"testing"
	"time"
)

func TestIdleFor(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := start.Add(100 * time.Second)
	if got := idleFor(now, start, time.Time{}); got != 100*time.Second {
		t.Errorf("never beat: got %v", got)
	}
	if got := idleFor(now, start, start.Add(95*time.Second)); got != 5*time.Second {
		t.Errorf("recent beat: got %v", got)
	}
}

func TestWaitForExitStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		waitForExit(ctx, nil, func() time.Time { return time.Now() }, log.New(io.Discard, "", 0))
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("waitForExit did not return after cancel")
	}
}
