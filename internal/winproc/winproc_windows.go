//go:build windows

// Package winproc holds small Windows process helpers (hidden child processes, message boxes).
package winproc

import (
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	createNoWindow    = 0x08000000
	createNewConsole  = 0x00000010
	mbIconError       = 0x00000010
	mbIconInformation = 0x00000040
)

// Hide makes a console child process (like git) run without flashing a window.
func Hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// NewConsole gives a console child process (like PowerShell) its own visible window.
func NewConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewConsole}
}

// Alert shows a native error dialog. Used for fatal startup errors, since the app has no console.
func Alert(title, msg string) { messageBox(title, msg, mbIconError) }

// Info shows a native information dialog.
func Info(title, msg string) { messageBox(title, msg, mbIconInformation) }

func messageBox(title, msg string, flags uintptr) {
	user32 := syscall.NewLazyDLL("user32.dll")
	proc := user32.NewProc("MessageBoxW")
	t, _ := syscall.UTF16PtrFromString(title)
	m, _ := syscall.UTF16PtrFromString(msg)
	_, _, _ = proc.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
}
