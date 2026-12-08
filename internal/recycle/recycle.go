// Package recycle sends folders to the Windows Recycle Bin. It never deletes anything
// permanently: there is no os.Remove/os.RemoveAll here (enforced by recycle_test.go).
package recycle

import "errors"

// ErrAborted means the user cancelled (for example at Windows' "delete permanently?"
// prompt for a folder too big for the Recycle Bin), so nothing was removed.
var ErrAborted = errors.New("cancelled; nothing was moved to the Recycle Bin")

// ErrUnsupported means this platform has no Recycle Bin support in Shelf.
var ErrUnsupported = errors.New("the Recycle Bin is only supported on Windows")

// Binner sends one absolute path to the Recycle Bin. Swappable in tests.
type Binner interface {
	Recycle(path string) error
}

// System uses the real Windows Recycle Bin.
type System struct{}

// Recycle sends path to the Recycle Bin.
func (System) Recycle(path string) error { return toRecycleBin(path) }
