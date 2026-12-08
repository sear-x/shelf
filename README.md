# Shelf

A small, read-only Windows hub for your local AI projects. Shelf is a single Go binary.
It shows `C:\Projects` in a clean Edge app window: which AI tools touched each project,
git state, size, and how much of that is rebuildable bloat (`node_modules`, build caches).
You can also search, tag, pin, and open any project in Explorer or Terminal.

**Shelf never moves, renames or writes anything inside your projects.** The only files it
writes are its own, under `%APPDATA%\Shelf` (tags and pins) and `%LOCALAPPDATA%\Shelf`
(scan cache, log, browser profile). Closing the window exits the app.

## Build & run

```powershell
go build -trimpath -ldflags "-s -w -H=windowsgui" -o bin\shelf.exe .\cmd\shelf
.\bin\shelf.exe
```

For development, `go run ./cmd/shelf -no-window` prints a URL and logs to the console.

## Settings

To scan other folders, create `%APPDATA%\Shelf\config.json`:

```json
{ "roots": ["C:\\Projects", "D:\\Code"] }
```

## Keyboard

| Key | Action |
|---|---|
| `/` | Search |
| `↑` / `↓` | Select project |
| `Enter` / `Shift+Enter` | Open in Explorer / Terminal |
| `T` | Open in Terminal |
| `P` | Pin / unpin |

## Tests

```powershell
go test ./...
```

`internal/scan/readonly_test.go` proves that a full scan changes nothing on disk, including inside `.git`.
`readonly_guard_test.go` fails if file-writing calls are ever added to the scanner.
