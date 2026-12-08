//go:build windows

package launch

import (
	"strings"
	"syscall"
	"unsafe"
)

// registryAppPath reads the default value of
// HKCU/HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\<exe>.
func registryAppPath(exe string) string {
	sub, err := syscall.UTF16PtrFromString(`SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\` + exe)
	if err != nil {
		return ""
	}
	for _, root := range []syscall.Handle{syscall.HKEY_CURRENT_USER, syscall.HKEY_LOCAL_MACHINE} {
		var key syscall.Handle
		if syscall.RegOpenKeyEx(root, sub, 0, syscall.KEY_READ, &key) != nil {
			continue
		}
		buf := make([]uint16, 1024)
		size := uint32(len(buf) * 2)
		var typ uint32
		err := syscall.RegQueryValueEx(key, nil, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size)
		syscall.RegCloseKey(key)
		if err != nil || typ != syscall.REG_SZ || size < 2 {
			continue
		}
		if p := strings.Trim(syscall.UTF16ToString(buf[:size/2]), `" `); p != "" {
			return p
		}
	}
	return ""
}
