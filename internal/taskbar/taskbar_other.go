//go:build !windows

package taskbar

import "errors"

// ErrUnsupported is returned outside Windows.
var ErrUnsupported = errors.New("taskbar identity is only available on Windows")

// Brand is a no-op outside Windows.
func Brand(pid int, id Identity) (int, error) { return 0, ErrUnsupported }

// CreateShortcut is not available outside Windows.
func CreateShortcut(lnkPath string, id Identity) error { return ErrUnsupported }
