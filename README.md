# Shelf

A small Windows hub for your local AI projects. Shelf is a single Go binary.
It shows `C:\Projects` in a clean Edge app window: which AI tool built each project, git
state, size, and how much of that is rebuildable bloat. You can also search, tag, pin, and
open any project in Explorer or Terminal.

**Primary AI.** The AI column shows one solid badge for the tool that did most of the work,
measured from its history (Claude Code sessions, Codex threads, Antigravity conversations),
with ties going to a tool whose own files (`.claude`, `AGENTS.md`, ...) are in the project.
Other tools that also worked there get small muted badges; hover for session counts. A tool
that only opened a file here while working in another folder does not count. Click the
cell to choose the primary AI yourself (saved in `state.json`). The AI filter chips match
the primary AI.

It also has three tidy-up tools, and all of them always preview first:

- **Downloads tab**: sorts the top level of your Downloads folder into Documents, Images,
  Installers, Archives, Video, Audio, Code and Other. Files changed in the last 24 hours and
  unfinished downloads are left alone. Nothing moves until you tick files and click Sort, an
  existing file is never overwritten, and **Undo last sort** moves everything back.
- **Clean bloat**: click a project's Bloat cell to pick caches (`node_modules`, `.next`, ...)
  or build output (`dist`/`build`, only in JS or Gradle projects) and send them to the
  **Recycle Bin**. Shelf never deletes permanently.
- **Cleanup tab**: suggests leftovers, grouped as **Safe to recycle** (empty folders, old
  eval-harness / `kr-*` / scratch run folders, idle caches), **Review first** (archive and
  export copies, older `-v2` snapshots, non-git folders idle for 14+ days) and **Never
  suggested** (pinned, uncommitted or unpushed work, git errors, anything changed in the
  last 7 days, non-git folders of 1 GB or more such as `C:\AI`). Every item says why.
  **Keep** stops a suggestion; **Move to Recycle Bin** asks for confirmation with the exact
  path and size, and the server re-checks size, changes and git right before moving.

## Safety

- **Shelf never moves, renames or writes anything inside your projects**, except the bloat
  folders and Cleanup suggestions you confirm, which go to the Recycle Bin.
- Nothing is ever deleted permanently; everything Shelf removes can be restored from the
  Recycle Bin, and a Downloads sort can be undone.
- The server listens on the loopback address only, rejects requests for any other host
  name, and requires a per-run token for every API call.
- Its own files live under `%APPDATA%\Shelf` (settings, tags and pins, `last-sort.json`)
  and `%LOCALAPPDATA%\Shelf` (scan cache, log, browser profile, icon). Closing the window exits
  the app.

## Requirements

- Windows 10 or 11
- Microsoft Edge (or Google Chrome) for the app window
- Go 1.27 or newer, to build

## Build & run

```powershell
go build -trimpath -ldflags "-s -w -H=windowsgui" -o bin\shelf.exe .\cmd\shelf
.\bin\shelf.exe
```

To add Shelf to the Start menu, run it once with `-install`:

```powershell
.\bin\shelf.exe -install
```

This copies Shelf to `%LOCALAPPDATA%\Programs\Shelf` (no admin rights needed) and adds a
Start menu shortcut. Then open Start, find Shelf under All apps, right-click it and choose
**Pin to Start** or **Pin to taskbar**; Windows only lets you, not programs, pin things.
The running window shares the shortcut's identity, so it shows the Shelf icon on the
taskbar and groups with the pin. `-uninstall` removes the shortcut and the installed copy
and keeps your settings.

For development, `go run ./cmd/shelf -no-window` prints a URL and logs to the console.
Add `-config <path>\config.json` to use a sandbox: its folder then also holds the state,
cache and undo journal, so testing never touches your real ones.

## Settings

Use the **Folders** button to choose scan folders, add single project folders that live
elsewhere, pick the Downloads folder, and add projects found in your AI tools' history.
It saves `%APPDATA%\Shelf\config.json`:

```json
{
  "roots": ["C:\\Projects", "D:\\Code"],
  "extraProjects": ["C:\\AI"],
  "downloads": "C:\\Users\\you\\Downloads"
}
```

## Keyboard

| Key | Action |
|---|---|
| `/` | Search |
| Up / Down | Select project |
| `Enter` / `Shift+Enter` | Open in Explorer / Terminal |
| `T` | Open in Terminal |
| `P` | Pin / unpin |

## Tests

```powershell
go test ./...
```

- `internal/scan/readonly_test.go` proves that a full scan changes nothing on disk, including
  inside `.git` and the AI tools' history folders.
- Guard tests fail if file-writing calls are added to the scanner, the history reader or the
  Cleanup rules, or if any delete call appears in the server or the Recycle Bin code.
- `$env:SHELF_RECYCLE_TEST = "1"; go test ./internal/recycle -run Real` also sends a tiny temp
  folder to the real Recycle Bin.

## License

MIT. See [LICENSE](LICENSE).
