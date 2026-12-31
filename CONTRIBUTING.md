# Contributing to Farmchestra

Thank you for helping. Bug reports, printer reports, documentation fixes and code are all welcome.

- **Bugs and ideas:** open an [issue](https://github.com/kuzubov/farmchestra/issues). For a printer that is
  shown wrongly, turn on `raw_log: true` in `config.yaml`, reproduce the problem and attach the files from
  `<data folder>/raw/` (remove anything you consider private first: they hold your printer's serial number).
- **Security problems:** do not open a public issue; see [SECURITY.md](SECURITY.md).
- **Code:** open a pull request against `main`. Small, focused changes are easiest to review.

By contributing you agree that your contribution is licensed under the
[GNU Affero General Public License v3.0](LICENSE), like the rest of the project.

## Ground rules

- **Offline, always.** Farmchestra never connects to the internet by itself and works without it. No telemetry, update checks, CDNs,
  web fonts, cloud services or "phone home" of any kind. The test `internal/offline` fails on any internet
  address in the source; a link the user clicks (opened by the browser, not the server) may be added to
  its allowed list with the reason. The only downloads there are (the error codes of Bambu Lab and Creality, `internal/hms`) run only when
  a person presses the button; another one needs the same: optional, explained on the page, never automatic, agreed on first.
- **The printer is the source of truth.** Never keep or show stale printer state; what the printer reports wins.
- **Never surprise the user.** Nothing destructive on a printer (stopping a print, deleting files) without the
  user asking for it; no system changes (autostart, firewall, ...) without the user turning them on.
- **English and ASCII only** in code, comments, UI text, docs and commit messages. Check:
  `LC_ALL=C grep -rln '[^[:print:][:space:]]' internal web/src cmd`
- **No secrets in the repository:** printer access codes, serial numbers and your network addresses live in
  the data folder only. Test fixtures captured from real printers must be scrubbed.

## Building

You need [Go](https://go.dev/dl/) (version in `go.mod`) and [Node.js](https://nodejs.org/) 22.

```
cd web && npm ci && npm run build && cd ..      # web page -> internal/web/dist/app (embedded)
go build -o dist/farmchestra-server.exe ./cmd/farmchestra-server
go build -ldflags "-H windowsgui" -o dist/farmchestra.exe ./cmd/farmchestra    # Windows tray
```

Or on Windows `./build.ps1` (all targets into `dist/`; `-SkipUI` reuses the last web build;
`go install github.com/tc-hib/go-winres@latest` first to get the icon and version information into the
Windows programs). Build the web page **before** `go build`: it is embedded into the server.
All icons (programs, installer, tray, web pages, site) come from the logo `internal/logo/farmchestra.svg`;
after changing it run `go run ./build/icons` to write the icon files again.
A server built without it still serves the API and the wall monitor.

Releases are never built on a personal computer: GitHub Actions builds them from the tagged source
(`.github/workflows/release.yml`, `.goreleaser.yaml`), so every published file can be traced to the code.
Executables are never packed or compressed (no UPX): packers trip antivirus programs.

## Running from source

```
go run ./cmd/farmchestra-server -config config.yaml
```

A missing `config.yaml` is created with defaults (see `internal/config/default.yaml`). Open
http://localhost:8080 (operator page) or http://localhost:8080/monitor/ (wall monitor). `-debug` gives verbose
logs. Printers are added in the web page. A simulated printer (`brand: mock` in the config file) needs no hardware.

For work on the web page run the server on :8080, then `npm run dev` in `web/` (Vite with API proxy and hot reload).

### Windows tray program

`farmchestra.exe` starts `farmchestra-server.exe` (next to it) hidden and stays by the clock. Icon: green =
running, amber = starting or stopping, grey = stopped, red = the server process runs but does not answer. The
menu opens the web pages, starts, restarts or stops the server (a clean stop through `POST /api/server/stop`,
ended by force if it does not stop in 30 s) and opens the logs folder. A server that stops by itself is started
again within seconds; a clean stop leaves `farmchestra.stopped` next to the config file and is not undone. After 5
automatic restarts in 10 minutes the tray gives up and says so. The server's console output and crash logs
(newest 10) are in `console/` next to the config file.

Config file: `config.yaml` next to the program, one folder up, else `%LOCALAPPDATA%\Farmchestra\config.yaml`
(made on the first start; `-config` names another). `farmchestra -shortcut` puts a shortcut on the desktop.
"Start with Windows" in the menu (or `farmchestra -autostart on|off`) is off until the user turns it on
(registry `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, value `Farmchestra`).

To replace a running build: stop the server cleanly (`curl -X POST localhost:8080/api/server/stop`, not
`taskkill`, or the tray starts the old program again), replace the files, start `farmchestra.exe`.

## Checks before a pull request

```
gofmt -l .                     # no output
go vet ./...
go test ./...
cd web && npm run check                # types, and every text translated (see Texts and languages)
python build/check_themes.py           # every theme of the UI is readable (contrast)
python build/third_party.py --check    # after dependency changes: python build/third_party.py
```

CI runs the same on every pull request.

## Texts and languages

Write every text in English in the code; the English text is the key of its translation.

- Svelte markup needs nothing: the build wraps the texts. In scripts use `` say`Added: ${n}` `` or `plural(n, '{0} plate', '{0} plates')` from
  `web/src/lib/lang.ts`. Whole sentences only, never pieces glued together: other languages order words differently.
- What the server says stays English in Go; a message a person sees gets a line in `web/build/lang-server.json`, with `{0}`, `{1}` for the values.
- `cd web`, then `node build/lang.js` checks all, `node build/lang.js list de` prints what German lacks, and `node build/lang.js add de file.json`
  adds translations from `{"English text": "translation"}`. The catalogs `web/public/lang/*.js` are written by this tool (ASCII, so accents are `\u` codes).
- A correction of a wording is welcome: change it with `add`. A new language is a catalog, a line in `languages` of `web/public/region.js`
  and its file name in `internal/web/server.go`.

## Layout

```
cmd/farmchestra-server/   server entry point, wiring
cmd/farmchestra/          Windows tray program: starts/stops the server, icon shows its state
internal/logo/            the logo and its drawing at any size (all icons)
internal/config/          YAML config, where it is found, default file
internal/store/           SQLite + migrations
internal/printer/         brand-agnostic model and Driver interface
  bambu/                  Bambu Lab LAN driver (MQTT, FTPS, camera)
  moonraker/              Klipper / Moonraker driver (+ Creality CFS)
  mock/                   simulated printer
internal/fleet/           farm printer list: add/remove at runtime, network scan, access code matching
internal/discovery/       mDNS responder, subnet sweep, ARP cache
internal/hub/             live state of all printers, events, HMS rules, pub/sub
internal/hms/             error texts of Bambu Lab and Creality (downloaded or imported by the user) and levels
internal/progress/        smooth fractional progress estimator
internal/storage/         printer storage scans, browsing, safe deletion, download-then-delete
internal/jobs/            print job records, video collection and file cleanup after prints, photos
internal/launch/          print file vs printer checks, slicing for the printer, upload and start
internal/plates/          build plate types and the plate on each printer
internal/projects/        print project catalog: folders, files, 3MF/G-code metadata, switching printers
internal/presets/         OrcaSlicer presets sent by the Orca plugin
internal/queue/           print queue and plan
internal/intake/          projects sent by other programs; pack/ = knowledge pack for those programs
internal/operator/        operator tasks (stopped prints, plates to clear, errors, spool questions)
internal/manage/          purchases, filament stock, reports
internal/preview/         picture of a sliced print (printer screens, start confirmation)
internal/camera/          camera snapshots and live view
internal/power/           soft stop/restart of the farm and the computer
internal/offline/         the "never online" test
internal/datadir/         data folder layout, usage, move to another folder
internal/backup/          daily database copies
internal/groups/          printer groups (all, per model, user groups)
internal/slicer/          running Bambu Studio / OrcaSlicer command lines
internal/recording/       camera recording policy (off by default)
internal/rawlog/          raw printer messages for protocol research (off by default, kept 7 days)
internal/uptime/          when the server ran (for reports)
internal/colorlab/        colour difference (CIELAB delta E)
internal/web/             HTTP API, WebSocket, embedded pages (static/ = wall monitor, dist/app = operator page)
web/                      operator page source (Svelte 5 + TypeScript + Vite)
build/                    release helpers: Windows resources, installer, third-party notices, colour name table
site/                     the project site (GitHub Pages)
docs/                     technical documentation (API, internals)
```

More: [docs/internals.md](docs/internals.md) (how it works), [docs/api.md](docs/api.md) (HTTP API).
