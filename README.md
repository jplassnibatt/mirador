# Mirador

Mirador is a single-user, local case tracker built with Go and SQLite. It
organizes work as **categories → accounts → cases**, with reusable tags, a flat
due-date view, drag reordering, a trash with restore, and versioned JSON
export/import. The UI is server-rendered HTML with a small amount of vanilla
JavaScript; the same data is available through a JSON API under `/api/v1`.

The app has no login and is intended to run on the loopback interface. Keep the
default `127.0.0.1` bind unless you understand the exposure.

## Status

v1.0.0 — first stable release. The JSON API under `/api/v1` is committed; any
breaking change will be released as v2.

## Download prebuilt binaries

Prebuilt binaries for Linux and macOS are attached to each GitHub Release. No
compilation is needed — just download the binary for your platform and run it.

| Platform | Binary |
| --- | --- |
| Linux (64-bit) | `mirador-linux-amd64` |
| macOS Apple Silicon (M1/M2/M3) | `mirador-darwin-arm64` |
| macOS Intel | `mirador-darwin-amd64` |

```sh
# Make it executable and run
chmod +x mirador-darwin-arm64   # or mirador-linux-amd64, etc.
./mirador-darwin-arm64
```

Then open <http://127.0.0.1:8080> or <http://localhost:8080> in your browser.

### macOS: first launch warning

Because the binaries are not signed by Apple, macOS may block the first launch.
You'll see a warning about verification. Here's how to get around it:

**Option 1:** Open **System Settings** → **Privacy & Security** → scroll to
**Security** → click **Open Anyway** next to the blocked binary.

**Option 2:** Remove the quarantine flag:

```sh
xattr -d com.apple.quarantine mirador-darwin-arm64
```

This is a one-time step per machine.

## Create a macOS app bundle (.app)

Two ways, pick one.

### Option A — Package a downloaded binary (no build tools needed)

Download the right binary for your Mac from the [latest release](https://github.com/jplassnibatt/mirador/releases):

- Apple Silicon (M1/M2/M3): `mirador-darwin-arm64`
- Intel Mac: `mirador-darwin-amd64`

Then run the packaging script:

```sh
chmod +x package-mac-app.sh
./package-mac-app.sh mirador-darwin-arm64   # or the amd64 one
```

This creates `Mirador.app` using the binary you gave it. No Go, no Xcode required.

### Option B — Build from source, then package

Use this if you want to build Mirador yourself (e.g., for a custom change).

**Requirements:**
- **Go 1.22+** — `brew install go` on macOS, or [go.dev](https://go.dev/dl)
- **C compiler** — `xcode-select --install` (Xcode Command Line Tools)

Then:

```sh
chmod +x build-mac-app.sh
./build-mac-app.sh          # Apple Silicon, version 1.0.0
./build-mac-app.sh amd64    # Intel Mac
./build-mac-app.sh arm64 1.1.0  # custom arch + version
```

This builds the binary *and* packages it. **Must run on macOS** — the SQLite driver needs CGO, and cross-building from Linux produces a binary that cannot open the database.

---

### First launch (both options)

macOS blocks unsigned apps. Remove the quarantine flag once:

```sh
xattr -d com.apple.quarantine Mirador.app
```

Then double-click `Mirador.app`. It opens <http://127.0.0.1:8080> in your default browser and runs in the background without a Dock or Cmd+Tab icon. On macOS, running the binary directly also opens the default browser.

### Linux

```sh
go build -o mirador .
./mirador
```

### macOS

```sh
GOOS=darwin GOARCH=arm64 go build -o mirador .   # Apple Silicon
GOOS=darwin GOARCH=amd64 go build -o mirador .   # Intel
./mirador
```

Then open <http://127.0.0.1:8080>.

Or run directly without building:

```sh
go run .
```

### Configuration

| Flag | Environment variable | Default |
| --- | --- | --- |
| `-addr` | `MIRADOR_ADDR` | `127.0.0.1:8080` |
| `-db` | `MIRADOR_DB` | user config dir |

Example:

```sh
./mirador -addr 127.0.0.1:9090 -db /path/to/mirador.db
```

The server only accepts loopback `Host` headers (`127.0.0.1`, `::1`, `localhost`),
which blocks DNS-rebinding attacks. If you reach it through another hostname —
a reverse proxy or a LAN bind — list the allowed names in
`MIRADOR_ALLOWED_HOSTS` (comma-separated), or requests return `403`.

The process handles `SIGINT`/`SIGTERM` with a graceful shutdown.

## Check for updates

The app includes an update button in the sidebar. Clicking it checks GitHub for
a newer release and, if one exists, opens the releases page in your browser so
you can download it.

## Features

- Categories with color, custom sort order, and persisted expand/collapse.
- Accounts with hyperlink-capable info fields, notes, multiple tags, and ordering.
- Cases with due dates (or none), completion flag, overdue markers, and drag reordering.
- Tags with usage counts and editable colors.
- Soft-delete trash with restore for categories, accounts, and cases.
- Versioned JSON export/import of categories, tags, accounts, cases, and case notes (settings and API keys are not exported).
- JSON API under `/api/v1`.
- Light/dark theme that follows the OS and can be pinned from the sidebar.
- Fixed left sidebar with navigation, export/import, theme and compact controls,
  update check, version, today's date, and a health link.
- SFDC integration: post an internal comment, complete, or reject a linked Case
  through the `sf` CLI.
- Account and case details in stacked right-side drawers; two can be open at once.
- Per-field autosave in the drawers, with a save indicator and error toast.

## Constraints and notes

- Single-user with optional API keys; there is no login. Do not expose the listener publicly.
- API clients authenticate with a key from the `/api` page (`Mirador-Api-Key` or `Authorization: Bearer`); browser callers use a CSRF cookie plus `X-CSRF-Token`.
- Due dates are date-only (`YYYY-MM-DD`); times and time zones are not stored.
- Tag deletion is permanent; category, account, and case deletion is soft.
- Drag reordering changes order only within the same due date.
- Import appends cases every time; importing twice creates duplicate cases.
- SFDC actions need the `sf` CLI on the server (and email configured in the "About You" section) and `MIRADOR_SF_TARGET_ORG`
  (defaults to `default`).
- SFDC actions read the Case ID from the case's SFDC case field, a Salesforce Case
  link in the case's ticket or details, or the account's SFDC field — so paste the
  Case link (plain or `[text](url)`) into the ticket.
