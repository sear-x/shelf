// Package taskbar gives Shelf a proper Windows identity. Shelf's window really belongs
// to Edge (or Chrome), which would otherwise show a blurry, stretched favicon on the
// taskbar and group the window with the browser. Brand tags that window with Shelf's
// AppUserModelID and its multi-size icon; CreateShortcut makes a Start menu shortcut
// with the same ID, so the Start entry, a taskbar pin and the running window are one app.
package taskbar

// AppID is Shelf's AppUserModelID. The window and the Start menu shortcut must match.
const AppID = "sear-x.Shelf"

// Identity is what Brand puts on a window and CreateShortcut puts on a shortcut.
type Identity struct {
	AppID       string
	Name        string // display name, for example "Shelf"
	Exe         string // program the taskbar relaunches, and the shortcut target
	IconPath    string // .ico file on disk (for relaunch and the shortcut)
	ICO         []byte // the same icon, to set on the window directly
	Description string // shortcut tooltip
}
