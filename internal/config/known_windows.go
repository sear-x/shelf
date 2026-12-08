//go:build windows

package config

import (
	"syscall"
	"unsafe"
)

// folderIDDownloads is FOLDERID_Downloads {374DE290-123F-4565-9164-39C4925E467B}.
var folderIDDownloads = syscall.GUID{
	Data1: 0x374DE290, Data2: 0x123F, Data3: 0x4565,
	Data4: [8]byte{0x91, 0x64, 0x39, 0xC4, 0x92, 0x5E, 0x46, 0x7B},
}

// knownDownloads asks Windows where the user's Downloads folder is.
func knownDownloads() (string, bool) {
	shell32 := syscall.NewLazyDLL("shell32.dll")
	proc := shell32.NewProc("SHGetKnownFolderPath")
	if proc.Find() != nil {
		return "", false
	}
	var out *uint16
	hr, _, _ := proc.Call(uintptr(unsafe.Pointer(&folderIDDownloads)), 0, 0, uintptr(unsafe.Pointer(&out)))
	if out != nil {
		defer syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(out)))
	}
	if hr != 0 || out == nil {
		return "", false
	}
	n := 0
	for ptr := unsafe.Pointer(out); *(*uint16)(ptr) != 0 && n < 32767; n++ {
		ptr = unsafe.Add(ptr, 2)
	}
	p := syscall.UTF16ToString(unsafe.Slice(out, n))
	return p, p != ""
}
