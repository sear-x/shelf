//go:build !windows

// Package winproc holds small Windows process helpers; on other systems they do nothing.
package winproc

import (
	"fmt"
	"os"
	"os/exec"
)

// Hide is a no-op outside Windows.
func Hide(cmd *exec.Cmd) {}

// NewConsole is a no-op outside Windows.
func NewConsole(cmd *exec.Cmd) {}

// Alert prints to stderr outside Windows.
func Alert(title, msg string) { fmt.Fprintf(os.Stderr, "%s: %s\n", title, msg) }

// Info prints to stdout outside Windows.
func Info(title, msg string) { fmt.Printf("%s: %s\n", title, msg) }
