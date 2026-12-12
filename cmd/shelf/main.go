// Command shelf is a read-only hub for local AI projects. It serves a small UI on
// 127.0.0.1 and shows it in an Edge (or Chrome) app window; closing the window exits.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"shelf/internal/config"
	"shelf/internal/launch"
	"shelf/internal/scan"
	"shelf/internal/server"
	"shelf/internal/store"
	"shelf/internal/winproc"
	"shelf/web"
)

func main() {
	noWindow := flag.Bool("no-window", false, "print the URL instead of opening a window, and run until Ctrl+C (development)")
	configPath := flag.String("config", "", `use this config.json instead of %APPDATA%\Shelf\config.json; its folder also holds state and the undo journal (testing)`)
	doInstall := flag.Bool("install", false, `copy Shelf to %LOCALAPPDATA%\Programs\Shelf and add it to the Start menu`)
	doUninstall := flag.Bool("uninstall", false, "remove the Start menu entry and the installed copy (settings are kept)")
	flag.Parse()
	if *doInstall || *doUninstall {
		os.Exit(runSetup(*doInstall))
	}
	if err := run(*noWindow, *configPath); err != nil {
		winproc.Alert("Shelf", err.Error())
		os.Exit(1)
	}
}

func run(noWindow bool, configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	logger, closeLog := openLog(cfg.LogPath, noWindow)
	defer closeLog()
	logger.Printf("config: %s", cfg.ConfigPath)
	logger.Printf("roots: %v; extra projects: %v; downloads: %s", cfg.Roots, cfg.ExtraProjects, cfg.Downloads)

	state, err := store.OpenState(cfg.StatePath)
	if state == nil {
		return err
	}
	if err != nil {
		logger.Printf("warning: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	scanCtx, cancelScan := context.WithCancel(ctx)
	defer cancelScan()

	scanner := scan.New(scan.Options{
		Roots:      cfg.Roots,
		Extras:     cfg.ExtraProjects,
		Markers:    cfg.Markers,
		BloatRules: cfg.BloatRules,
		History:    cfg.History,
		Logf:       logger.Printf,
		OnComplete: func(ps []scan.Project) {
			if err := store.SaveCache(cfg.CachePath, ps); err != nil {
				logger.Printf("save cache: %v", err)
			}
		},
	})
	scanner.Seed(store.LoadCache(cfg.CachePath))

	token, err := server.NewToken()
	if err != nil {
		return fmt.Errorf("create session token: %w", err)
	}
	srv := server.New(server.Options{
		Token: token, Scanner: scanner, State: state, Opener: launch.System{},
		Static: web.FS, ScanCtx: scanCtx, Log: logger,
		ConfigPath: cfg.ConfigPath, Home: cfg.Home, Downloads: cfg.Downloads,
		JournalPath: cfg.JournalPath, DiscoverSkip: discoverSkip(), Markers: cfg.Markers,
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("start local server: %w", err)
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          logger,
	}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("http server: %v", err)
		}
	}()

	scanner.Start(scanCtx)

	url := fmt.Sprintf("http://127.0.0.1:%d/#t=%s", ln.Addr().(*net.TCPAddr).Port, token)
	if noWindow {
		fmt.Println("Shelf is running at", url)
		fmt.Println("Press Ctrl+C to stop.")
		<-ctx.Done()
	} else {
		win := openWindow(url, cfg.BrowserDir, logger)
		if err := writeIcon(cfg.IconPath); err != nil {
			logger.Printf("write icon: %v", err)
		}
		exe, _ := os.Executable()
		pageLoaded := func() bool { return !srv.LastHeartbeat().IsZero() }
		go brandWindow(ctx, win, pageLoaded, appIdentity(exe, cfg.IconPath), logger)
		waitForExit(ctx, win, srv.LastHeartbeat, logger)
	}

	cancelScan()
	scanner.Wait()
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	logger.Print("bye")
	return nil
}

// runSetup handles -install / -uninstall and reports the result in a dialog, since
// the app has no console. It returns the process exit code.
func runSetup(installing bool) int {
	p, err := defaultInstallPaths()
	if err == nil {
		if installing {
			err = install(p)
		} else {
			err = uninstall(p)
		}
	}
	switch {
	case err != nil:
		winproc.Alert("Shelf", err.Error())
		return 1
	case installing:
		winproc.Info("Shelf", "Shelf is installed and in the Start menu.\n\nTo pin it, open Start, find Shelf under All apps, right-click it and choose Pin to Start or Pin to taskbar.")
	default:
		winproc.Info("Shelf", "Shelf was removed from the Start menu. Your settings and tags are kept.")
	}
	return 0
}

// discoverSkip lists folders whose contents are never suggested as projects:
// temp folders, AppData and system folders.
func discoverSkip() []string {
	dirs := []string{os.TempDir()}
	for _, env := range []string{"APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "WINDIR", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if v := os.Getenv(env); v != "" {
			dirs = append(dirs, v)
		}
	}
	return dirs
}

// openWindow opens the UI as an Edge/Chrome app window and returns its process,
// or falls back to a normal browser tab and returns nil (heartbeat mode).
func openWindow(url, profileDir string, logger *log.Logger) *exec.Cmd {
	if b, ok := launch.FindAppBrowser(); ok {
		cmd, err := launch.StartAppWindow(b, url, profileDir)
		if err == nil {
			logger.Printf("opened %s app window (%s)", b.Name, b.Exe)
			return cmd
		}
		logger.Printf("app window failed: %v", err)
	} else {
		logger.Print("no Edge or Chrome found; using the default browser")
	}
	if err := launch.OpenDefaultBrowser(url); err != nil {
		logger.Printf("open default browser: %v", err)
	}
	return nil
}

// openLog writes diagnostics to %LOCALAPPDATA%\Shelf\shelf.log (and stderr in dev mode).
// The URL token is never logged.
func openLog(path string, alsoStderr bool) (*log.Logger, func()) {
	var out io.Writer = io.Discard
	closeFn := func() {}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if f, err := os.Create(path); err == nil {
			out = f
			closeFn = func() { _ = f.Close() }
		}
	}
	if alsoStderr {
		out = io.MultiWriter(out, os.Stderr)
	}
	return log.New(out, "", log.LstdFlags), closeFn
}
