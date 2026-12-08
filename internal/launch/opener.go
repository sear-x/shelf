package launch

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"shelf/internal/winproc"
)

// Opener opens a project folder in another app. The server only ever passes it paths
// taken from the scan index, never paths sent by the browser.
type Opener interface {
	Explorer(path string) error
	Terminal(path string) error
}

// System opens folders with Windows Explorer and Windows Terminal (or PowerShell).
type System struct{}

// Explorer opens path in File Explorer.
func (System) Explorer(path string) error {
	if err := requireDir(path); err != nil {
		return err
	}
	return startDetached(exec.Command("explorer.exe", path))
}

// Terminal opens Windows Terminal in path, falling back to a PowerShell window.
func (System) Terminal(path string) error {
	if err := requireDir(path); err != nil {
		return err
	}
	// Windows Terminal treats ';' as a command separator, so such paths use PowerShell.
	if wt, err := exec.LookPath("wt.exe"); err == nil && !strings.Contains(path, ";") {
		cmd := exec.Command(wt, "-d", path)
		cmd.Dir = path
		return startDetached(cmd)
	}
	cmd := exec.Command("powershell.exe", "-NoExit", "-NoLogo")
	cmd.Dir = path // the shell starts here, so the path never needs quoting
	winproc.NewConsole(cmd)
	return startDetached(cmd)
}

func requireDir(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("folder not found: %w", err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a folder", path)
	}
	return nil
}
