//go:build windows

package recycle

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

// shFileOpStruct is SHFILEOPSTRUCTW. On 64-bit Windows it uses natural alignment,
// which matches Go's layout (it is byte-packed only on 32-bit Windows).
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete = 0x0003

	fofNoConfirmation  = 0x0010 // no "are you sure?" (Shelf already asked)
	fofAllowUndo       = 0x0040 // Recycle Bin, not a permanent delete
	fofNoErrorUI       = 0x0400 // errors come back as a return code
	fofWantNukeWarning = 0x4000 // still ask before anything would be deleted permanently

	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
)

var (
	shell32          = syscall.NewLazyDLL("shell32.dll")
	ole32            = syscall.NewLazyDLL("ole32.dll")
	procSHFileOp     = shell32.NewProc("SHFileOperationW")
	procCoInitialize = ole32.NewProc("CoInitializeEx")
	procCoUninit     = ole32.NewProc("CoUninitialize")
)

func toRecycleBin(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("recycle %q: path must be absolute", path)
	}
	path = filepath.Clean(path)
	if _, err := os.Lstat(path); err != nil {
		return fmt.Errorf("recycle %s: %w", path, err)
	}
	// pFrom is a list of NUL-terminated paths ending with an extra NUL.
	u16, err := syscall.UTF16FromString(path)
	if err != nil {
		return err
	}
	from := append(u16, 0)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if hr, _, _ := procCoInitialize.Call(0, coinitApartmentThreaded|coinitDisableOLE1DDE); hr == 0 || hr == 1 {
		defer procCoUninit.Call()
	}

	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofNoErrorUI | fofWantNukeWarning,
	}
	rc, _, _ := procSHFileOp.Call(uintptr(unsafe.Pointer(&op)))
	runtime.KeepAlive(from)
	if op.fAnyOperationsAborted != 0 {
		return ErrAborted
	}
	if rc != 0 {
		return fmt.Errorf("recycle %s: Windows shell error 0x%X", path, rc)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("recycle %s: the folder is still there", path)
	}
	return nil
}
