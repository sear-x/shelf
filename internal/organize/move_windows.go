//go:build windows

package organize

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
)

const (
	errorFileExists    = syscall.Errno(80)
	errorAlreadyExists = syscall.Errno(183)
)

// moveNoReplace moves a file with MoveFileW, which fails if dst exists. (os.Rename uses
// MOVEFILE_REPLACE_EXISTING on Windows and would silently overwrite.)
func moveNoReplace(src, dst string) error {
	from, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	if err := syscall.MoveFile(from, to); err != nil {
		if errors.Is(err, errorFileExists) || errors.Is(err, errorAlreadyExists) {
			return fmt.Errorf("%s: %w", dst, fs.ErrExist)
		}
		return fmt.Errorf("move %s: %w", src, err)
	}
	return nil
}
