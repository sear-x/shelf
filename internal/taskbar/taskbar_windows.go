//go:build windows

package taskbar

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"shelf/internal/appicon"
)

var (
	user32  = syscall.NewLazyDLL("user32.dll")
	shell32 = syscall.NewLazyDLL("shell32.dll")
	ole32   = syscall.NewLazyDLL("ole32.dll")

	procEnumWindows              = user32.NewProc("EnumWindows")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindow                = user32.NewProc("GetWindow")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procSendMessageW             = user32.NewProc("SendMessageW")
	procCreateIconFromResourceEx = user32.NewProc("CreateIconFromResourceEx")
	procGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	procSHGetPropertyStoreForWin = shell32.NewProc("SHGetPropertyStoreForWindow")
	procCoInitializeEx           = ole32.NewProc("CoInitializeEx")
	procCoUninitialize           = ole32.NewProc("CoUninitialize")
	procCoCreateInstance         = ole32.NewProc("CoCreateInstance")
)

const (
	gwOwner            = 4
	wmSetIcon          = 0x0080
	iconSmall          = 0
	iconBig            = 1
	coinitApartment    = 0x2
	clsctxInprocServer = 0x1
	vtLPWSTR           = 31
	browserWindowClass = "Chrome_WidgetWin_1" // Edge and Chrome top-level windows
)

type guid struct {
	d1     uint32
	d2, d3 uint16
	d4     [8]byte
}

type propertyKey struct {
	fmtid guid
	pid   uint32
}

// propVariant is a PROPVARIANT holding a string (24 bytes on 64-bit, 16 on 32-bit).
type propVariant struct {
	vt       uint16
	reserved [3]uint16
	str      *uint16
	_        uintptr
}

var (
	clsidShellLink    = guid{0x00021401, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIShellLinkW    = guid{0x000214F9, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFile   = guid{0x0000010B, 0, 0, [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPropertyStore = guid{0x886D8EEB, 0x8CF2, 0x4446, [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}

	appUserModel        = guid{0x9F4C2855, 0x9F79, 0x4B39, [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}}
	pkeyRelaunchCommand = propertyKey{appUserModel, 2}
	pkeyRelaunchIcon    = propertyKey{appUserModel, 3}
	pkeyRelaunchName    = propertyKey{appUserModel, 4}
	pkeyAppID           = propertyKey{appUserModel, 5}
)

// COM vtable slots used here.
const (
	mQueryInterface = 0
	mRelease        = 2
	// IPropertyStore
	mPSSetValue = 6
	mPSCommit   = 7
	// IShellLinkW
	mSLSetDescription  = 7
	mSLSetWorkingDir   = 9
	mSLSetIconLocation = 17
	mSLSetPath         = 20
	// IPersistFile
	mPFSave = 6
)

// comObject is a COM interface pointer: its first word points at the method table.
type comObject struct{ vtbl *[32]uintptr }

func (o *comObject) call(method int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func (o *comObject) release() { o.call(mRelease) }

func (o *comObject) query(iid *guid) (*comObject, error) {
	var out *comObject
	if hr := o.call(mQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))); failed(hr) {
		return nil, hrError("QueryInterface", hr)
	}
	return out, nil
}

// callString calls a method whose only argument is a string.
func (o *comObject) callString(name string, method int, s string) error {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return err
	}
	if hr := o.call(method, uintptr(unsafe.Pointer(p))); failed(hr) {
		return hrError(name, hr)
	}
	return nil
}

// setString sets a string property on an IPropertyStore.
func (o *comObject) setString(key *propertyKey, s string) error {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return err
	}
	v := propVariant{vt: vtLPWSTR, str: p}
	if hr := o.call(mPSSetValue, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v))); failed(hr) {
		return hrError("IPropertyStore.SetValue", hr)
	}
	return nil
}

func failed(hr uintptr) bool { return int32(hr) < 0 }

func hrError(what string, hr uintptr) error { return fmt.Errorf("%s failed: 0x%08X", what, uint32(hr)) }

// withCOM runs fn on one OS thread with COM initialised for it.
func withCOM(fn func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := procCoInitializeEx.Call(0, coinitApartment)
	if hr == 0 || hr == 1 { // S_OK or S_FALSE: ours to balance
		defer procCoUninitialize.Call()
	}
	return fn()
}

// Brand gives every visible top-level browser window of process pid Shelf's
// AppUserModelID, relaunch command and icon. It returns how many windows it changed;
// zero means the window has not appeared yet.
func Brand(pid int, id Identity) (int, error) {
	wins := windowsOf(uint32(pid))
	if len(wins) == 0 {
		return 0, nil
	}
	entries, err := appicon.ParseICO(id.ICO)
	if err != nil {
		return 0, err
	}
	err = withCOM(func() error {
		var errs []error
		for _, w := range wins {
			if err := setWindowIdentity(w, id); err != nil {
				errs = append(errs, err)
			}
			setWindowIcons(w, entries)
		}
		return errors.Join(errs...)
	})
	return len(wins), err
}

// setWindowIdentity puts the relaunch properties first and the ID last, as Windows requires.
func setWindowIdentity(hwnd uintptr, id Identity) error {
	var ps *comObject
	hr, _, _ := procSHGetPropertyStoreForWin.Call(hwnd, uintptr(unsafe.Pointer(&iidIPropertyStore)), uintptr(unsafe.Pointer(&ps)))
	if failed(hr) {
		return hrError("SHGetPropertyStoreForWindow", hr)
	}
	defer ps.release()
	for _, p := range []struct {
		key *propertyKey
		val string
	}{
		{&pkeyRelaunchCommand, `"` + id.Exe + `"`},
		{&pkeyRelaunchName, id.Name},
		{&pkeyRelaunchIcon, id.IconPath + ",0"},
		{&pkeyAppID, id.AppID},
	} {
		if err := ps.setString(p.key, p.val); err != nil {
			return err
		}
	}
	return nil
}

// setWindowIcons sets the title-bar and taskbar icons at the window's own DPI, each
// from the closest size in the .ico, so nothing is stretched.
func setWindowIcons(hwnd uintptr, entries []appicon.Entry) {
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		dpi = 96
	}
	for _, k := range []struct {
		which uintptr
		base  int
	}{{iconSmall, 16}, {iconBig, 32}} {
		px := (k.base*int(dpi) + 48) / 96
		e, ok := appicon.Best(entries, px)
		if !ok || len(e.Data) == 0 {
			continue
		}
		// The icon handle must outlive the window, so it is deliberately never destroyed.
		h, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&e.Data[0])), uintptr(len(e.Data)), 1, 0x00030000, uintptr(px), uintptr(px), 0)
		if h != 0 {
			procSendMessageW.Call(hwnd, wmSetIcon, k.which, h)
		}
	}
}

// windowsOf lists the visible, unowned browser windows of process pid.
var (
	enumMu   sync.Mutex
	enumPID  uint32
	enumHits []uintptr
	enumCB   = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var pid uint32
		procGetWindowThreadProcessID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid != enumPID {
			return 1
		}
		if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
			return 1
		}
		if owner, _, _ := procGetWindow.Call(hwnd, gwOwner); owner != 0 {
			return 1
		}
		if className(hwnd) == browserWindowClass {
			enumHits = append(enumHits, hwnd)
		}
		return 1
	})
)

func windowsOf(pid uint32) []uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumPID, enumHits = pid, nil
	procEnumWindows.Call(enumCB, 0)
	return enumHits
}

func className(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

// CreateShortcut writes a .lnk at lnkPath that starts id.Exe, shows id.IconPath and
// carries id.AppID, so Windows treats it and the branded window as the same app.
func CreateShortcut(lnkPath string, id Identity) error {
	return withCOM(func() error {
		var sl *comObject
		hr, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, clsctxInprocServer,
			uintptr(unsafe.Pointer(&iidIShellLinkW)), uintptr(unsafe.Pointer(&sl)))
		if failed(hr) {
			return hrError("create ShellLink", hr)
		}
		defer sl.release()
		if err := sl.callString("SetPath", mSLSetPath, id.Exe); err != nil {
			return err
		}
		if err := sl.callString("SetWorkingDirectory", mSLSetWorkingDir, filepath.Dir(id.Exe)); err != nil {
			return err
		}
		if err := sl.callString("SetDescription", mSLSetDescription, id.Description); err != nil {
			return err
		}
		icon, err := syscall.UTF16PtrFromString(id.IconPath)
		if err != nil {
			return err
		}
		if hr := sl.call(mSLSetIconLocation, uintptr(unsafe.Pointer(icon)), 0); failed(hr) {
			return hrError("SetIconLocation", hr)
		}

		ps, err := sl.query(&iidIPropertyStore)
		if err != nil {
			return err
		}
		err = ps.setString(&pkeyAppID, id.AppID)
		if err == nil {
			if hr := ps.call(mPSCommit); failed(hr) {
				err = hrError("IPropertyStore.Commit", hr)
			}
		}
		ps.release()
		if err != nil {
			return err
		}

		pf, err := sl.query(&iidIPersistFile)
		if err != nil {
			return err
		}
		defer pf.release()
		path, err := syscall.UTF16PtrFromString(lnkPath)
		if err != nil {
			return err
		}
		if hr := pf.call(mPFSave, uintptr(unsafe.Pointer(path)), 1); failed(hr) {
			return hrError("save shortcut", hr)
		}
		return nil
	})
}
