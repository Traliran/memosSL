# memosSL

Most self-hosted Memos clients either open the web UI in a browser tab or ship an entire browser engine with the desktop app. **memosSL** is a native Linux client built with Go, GTK 4, and Libadwaita that talks directly to the Memos v1 API, caches notes in SQLite, and works offline without WebKitGTK, Electron, or Chromium.

## Why not the Memos web app / Electron wrappers / WebKitGTK wrappers?

The official Memos interface is a web application that needs a running browser and a tab. Electron-based wrappers bundle Chromium and a Node runtime, while WebKitGTK wrappers still embed a full web engine. `memosSL` is a single compiled binary using the system GTK 4 and Libadwaita libraries, with a flat SQLite cache and a native widget tree instead of a browser view.

## Key Features

- **Native GTK 4 + Libadwaita UI** with adaptive `Clamp` layout and automatic system light/dark theming.
- **Offline-first SQLite cache** loaded synchronously at startup, followed by background sync with the server.
- **Offline queue** for notes written while the server is unreachable, synced automatically on the next successful refresh.
- **Quick composer** with `Ctrl+Enter` submission, visibility selection, and a card-based feed with search, `#tag` filtering, edit, archive, delete, and copy actions.
- **No embedded web engine**: talks directly to the Memos v1 HTTP API with a bearer token.

## Quick Start

```sh
make
./memosSL
```

On first launch, enter your Memos server URL and personal access token in the setup dialog and press **Test Connection**, then **Save**. For scripted or environment-based setup:

```sh
export MEMOS_URL="https://memos.example.com"
export MEMOS_TOKEN="token_xxx"
./memosSL
```

See [Requirements](#requirements) for build dependencies and [Configuration](#configuration) for credential and cache locations.

## Requirements

- Linux with GTK 4 and Libadwaita 1.5+ development headers
- Go 1.27+ (as declared in `go.mod`) with CGO enabled
- A C compiler (`gcc`) and `pkg-config`

### Fedora

```sh
sudo dnf install golang gcc pkgconf-pkg-config gtk4-devel libadwaita-devel
```

### Debian / Ubuntu

```sh
sudo apt install golang-go gcc pkg-config libgtk-4-dev libadwaita-1-dev
```

If the distribution Go package is older than 1.27, install a newer Go toolchain from the official Go distribution.

### Arch Linux

```sh
sudo pacman -S go gcc pkgconf gtk4 libadwaita
```

## Build

```sh
make
sudo make install     # installs binary, desktop entry, and icon
sudo make uninstall   # removes installed files
make clean
```

The build runs `go build -ldflags="-s -w"` and produces the `memosSL` binary in the repository root. `make install` installs the existing binary without rebuilding it when it is already present; otherwise it builds it first. It installs:

- `/usr/local/bin/memosSL`
- `/usr/local/share/applications/io.github.traliran.memossl.desktop`
- `/usr/local/share/icons/hicolor/scalable/apps/io.github.traliran.memossl.svg`

`PREFIX` and `DESTDIR` are supported by the `Makefile` for packaging.

## First run

When no complete configuration is found in the config file or environment variables, the app opens a **Connect to Memos** dialog:

1. Enter the server URL (`http://` or `https://`).
2. Enter a personal access token (`GtkPasswordEntry`).
3. Press **Test Connection** to verify access with `GET /api/v1/memos?pageSize=1`.
4. Press **Save** to write the config and start syncing.

The same dialog is available from the settings button (`emblem-system-symbolic`) in the header bar.

## Configuration

Credentials are stored in `~/.config/gtk-memos/config.json` (honouring `$XDG_CONFIG_HOME`). The file is written with mode `600`.

```json
{
  "url": "https://memos.example.com",
  "token": "token_xxx"
}
```

You can enforce the permissions manually:

```sh
chmod 600 ~/.config/gtk-memos/config.json
```

If the file is missing or a field is empty, `MEMOS_URL` and `MEMOS_TOKEN` environment variables are used as fallbacks. Do not commit real tokens or use real credentials in example files.

The SQLite cache is stored at `~/.local/share/gtk-memos/cache.db` (honouring `$XDG_DATA_HOME`). It contains cached memos and the `pending_memos` offline queue.

## Usage

- **Composer**: write a note at the top of the feed, choose `Private`, `Protected`, or `Public`, and press **Post** or `Ctrl+Enter`.
- **Feed**: notes are rendered newest first with relative/local timestamps, a visibility badge, and selectable Markdown-styled text.
- **Search**: toggle the search button and type to filter cached notes locally by substring or `#tag`. Clicking a `#tag` in a note fills the search field with that tag.
- **Note actions**: each card has a menu button with **Copy Content**, **Edit**, **Archive**, and **Delete** (delete asks for confirmation). Pending notes can be copied or discarded.
- **Pagination**: press **Load More** to fetch the next page using the API `pageToken`.
- **Refresh**: the header refresh button spins while syncing and shows a toast if the server is unreachable.
- **Offline**: a note submitted while offline is queued in `pending_memos`, shown with a **Pending sync** badge, and created on the server during the next successful refresh.
- **Settings**: update the server URL or token at any time; saving starts a fresh sync.

## How it works

- `config.go` resolves credentials from the JSON config file or environment variables and writes new configs atomically with `0600` permissions.
- `db.go` opens the SQLite database in WAL mode, stores cached memos, and queues pending creations. The cache is loaded on startup before async network work begins.
- `api.go` implements the Memos v1 endpoints with `Authorization: Bearer <token>`:

| Method | Endpoint | Purpose |
| --- | --- | --- |
| `GET` | `/api/v1/memos?pageSize=30&pageToken=...` | List memos with pagination |
| `POST` | `/api/v1/memos` | Create a memo |
| `PATCH` | `/api/v1/memos/{memo_id}` | Update content or archive a memo |
| `DELETE` | `/api/v1/memos/{memo_id}` | Delete a memo |

- `ui.go` builds the Libadwaita interface (`adw.ApplicationWindow`, `adw.ToolbarView`, `adw.ToastOverlay`, `adw.Clamp`, `adw.AlertDialog`). Every UI update triggered from a goroutine is dispatched with `glib.IdleAdd()`. Network errors are logged to `stderr` and reported in toast notifications without crashing the app.
- `main.go` starts the application on a locked OS thread and exits when the last window closes.

## Project layout

```text
.
├── .gitignore      # ignores the built binary
├── LICENSE         # GPL-3.0-or-later license text
├── Makefile        # build/install/uninstall/clean targets
├── README.md       # project documentation
├── api.go          # Memos v1 HTTP client
├── data/
│   ├── io.github.traliran.memossl.desktop # desktop launcher
│   └── io.github.traliran.memossl.svg     # application icon
├── config.go       # config file, env fallbacks, validation
├── db.go           # SQLite cache and pending queue
├── go.mod          # Go module definition
├── go.sum          # Go module checksums
├── main.go         # application entry point
└── ui.go           # GTK 4 / Libadwaita interface and actions
```

## Contributing

Contributions are welcome. This repository does not include harness-specific folders.

### AI-Assisted Contributions

AI assistance is accepted only when you use the `TSkRun` skill from [https://github.com/Traliran/tskrun](https://github.com/Traliran/tskrun). Changes made with AI without following `TSkRun` will not be accepted.

In the pull request description, the **very first line** (right after the title/heading) must state that the patch was made with AI, followed by the `TSkRun` task report(s) (each strictly under 1000 tokens). If there were multiple AI tasks or runs, include **all** of them.

### Human Contributions

If a human wrote the patch, state that on the **first line after the heading** in the pull request description, followed by a description from the human author. There are no strict formatting rules for human descriptions beyond that first line.

## License

GNU General Public License v3.0 or later (GPL-3.0-or-later). See [LICENSE](LICENSE) for the full text.
