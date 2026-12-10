# recordo

[![CI](https://github.com/waarispierre/recordo/actions/workflows/ci.yml/badge.svg)](https://github.com/waarispierre/recordo/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-MIT%20OR%20Apache--2.0-blue.svg)](#licence)

Screen recordings with a cursor-following camera.

Records an app window or the whole display, then re-renders it with a smooth auto-zoom
that follows your cursor, rounded corners, a drop shadow and a styled background. For
browsers it keeps only the web page and draws a clean window frame around it, so the
video shows no tabs, bookmarks, profile avatar or URL history.

macOS 15 (Sequoia) or later.

## Install

You need Go, the Xcode Command Line Tools, and FFmpeg to render:

```sh
brew install go ffmpeg
xcode-select --install          # if you have not already
```

Then either clone and run the installer:

```sh
git clone https://github.com/waarispierre/recordo.git
cd recordo
./install.sh
```

or, with Go already on your `PATH`, install in one line:

```sh
go install github.com/waarispierre/recordo/cmd/recordo@latest
```

Both put `recordo` in Go's bin folder (`$(go env GOPATH)/bin` unless you set `GOBIN`).
The installer checks every prerequisite before building, so a missing one surfaces
immediately, stamps the version from git, and tells you if that folder is not on your
`PATH`. Then:

```sh
recordo doctor
```

<details>
<summary>Why not Homebrew?</summary>

A tap would mean a second repository to maintain and a release process. That is a poor
trade this early for one binary on one platform.

</details>

`doctor` checks permissions and tooling and prints where settings and videos live.

| Permission | Needed for | If denied |
|---|---|---|
| Screen Recording | capturing at all | recording fails with a clear error |
| Input Monitoring | click detection | records and pans, but never click-zooms |
| Accessibility | exact web page bounds | browser pages fall back to a fixed crop guess |
| Microphone | voice over | recording fails with a clear error, only if `--mic` or `audio.microphone` is on |
| Camera | webcam overlay | recording continues without the webcam, only if `--webcam` or `webcam.enabled` is on |

Screen Recording requires quitting and reopening your terminal after granting it.

## Use

Run it bare and it opens a full-screen app, like lazygit:

```sh
recordo
```

```
 recordo   record   settings   recordings
┌─ what to record ─────────────────────────────────────┐
│ ❯ entire display                                     │
│   Ghostty — ~/code/recordo (1001x815)          │
│   Safari — Psicle Web Versions (1496x932)            │
└──────────────────────────────────────────────────────┘
 j/k move · enter select · tab switch · q quit
```

`tab` cycles panes (or `1`/`2`/`3`), `j`/`k` move, `enter` acts, `q` quits. On the record
pane `w` shows a live webcam preview for framing, and while recording `p` pauses — paused
stretches are cut from the video. The settings pane shows each option's explanation beside
it and a colour swatch for colours. Recording, rendering and compressing all run inside
the app, with their progress drawn in place.

Everything is also available as plain subcommands, which is what runs in scripts and over
a pipe:

```sh
recordo record          # pick a window, record until you press Enter
recordo -a Safari       # record Safari
recordo -w 422          # record a specific window id
recordo -d              # record the whole display
recordo -s 10           # stop after 10 seconds
recordo -z 30           # 30% zoom for this run only
recordo --mic            # record voice over for this run only
recordo --webcam         # show the webcam overlay for this run only
```

Recording stops on Enter or Ctrl-C. The finished video opens automatically; pass
`--no-open` to suppress that, or `--no-render` to capture without rendering.

Recordings go to `~/Movies/Recordo/<timestamp>/`, each folder holding the raw
capture, its sidecars and the finished `export.mp4`.

```sh
recordo windows         # list recordable windows and their ids
recordo devices         # list microphones and cameras, and the names the config accepts
recordo list            # list past recordings, newest first
recordo delete 2        # move recording 2 from the list (or a folder name) to the Trash
recordo render          # re-render the most recent recording
recordo render <path>   # re-render a specific one
recordo compress --max-mb 25    # shrink the latest export for an upload limit
recordo config          # browse and edit settings
```

`render` picks up config changes without needing a new capture.

### Recording a Rex terminal pane

In [Rex](https://www.superlogical.com/rex), recordo can record another pane's terminal
instead of a window:

```sh
recordo rex                     # pick from the terminal panes in this Rex session
recordo rex <block>             # a block ID, the end of one, or a label (see `rex block ls`)
recordo rex ls                  # list the panes it can record
recordo rex convert             # redraw the latest terminal recording, e.g. --font-size 16
```

It records the pane's **text**, not its pixels: Rex reports each change to the screen and
recordo redraws it, so the pane does not have to be on screen. It is drawn the way the Rex
app draws it: the app's terminal font, the pane's cell size and the theme's background,
text and cursor colours, read from Rex.app when recording starts. The camera holds still
and the pane keeps its layout; `--zoom 45` makes the camera follow the text cursor and zoom
in while you type, and `--fill-tab` zooms the pane to fill its tab while recording. The
pane gets Rex's pane header — its title (live, as the program changes it) and the pane
controls — in place of the drawn window frame; `--no-header` leaves just the terminal.
Otherwise it renders like any other recording.

`--font` and `--font-size` override the font; for a `-Regular` font file its `-Bold`,
`-Italic` and `-BoldItalic` siblings are picked up too. A Nerd Font in `~/Library/Fonts`
supplies prompt icons. Run recordo from a different pane than the one you record.

## Settings

```sh
recordo config          # browse and edit interactively
```

This is the same settings pane the full-screen app shows, for when you only want the
settings.

Arrow keys to move, Enter to edit, Esc to leave. Each setting shows its own explanation
from the config file, and blank input keeps the current value.

```
? settings ›
❯ camera.zoom_percent     45.0
  camera.zoom_in_s        0.45
  style.padding           48.0
  style.chrome            "auto"
  open in $EDITOR
  reset to defaults
  done
```

Non-interactive forms, for scripts:

```sh
recordo config show
recordo config get camera.zoom_percent
recordo config set camera.zoom_percent 30
recordo config edit     # open in $EDITOR
recordo config reset
```

Edits preserve the file's comments. Values are validated on write and rolled back if
invalid, so a bad value is reported immediately rather than at render time — including a
`background_image` path that does not exist. Piping the output
(`recordo config | cat`) prints the settings instead of opening the menu.

### Camera deadzone

By default the camera ignores the cursor until it leaves a circle covering 10% of the
visible width, then moves only far enough to bring it back to that boundary. Without it,
every small movement while pointing or reading drags the camera along.

```sh
recordo config set camera.follow_deadzone_percent 20   # calmer
recordo config set camera.follow_deadzone_percent 0    # follow continuously
```

Measured against a real 42-second recording:

| deadzone | camera travel | largest single-frame move |
|---|---|---|
| `0` | 3380px | 41px |
| `10` (default) | 2432px | 27px |
| `20` | 641px | 8px |

The radius is a share of the *visible* area rather than the source, so it covers the same
portion of the exported frame at every zoom level.

### Colours

Colours are stored as `[r, g, b]` floats but **accepted as hex**, which is the form design
tools and brand guidelines actually give you:

```sh
recordo config set style.bg_top "#5C66C7"
```

`config show`, the menu and the full-screen app all draw a swatch in the colour itself, so
a triple of floats does not have to be imagined.

### Background image

`style.background_image` is a normal setting — set it in the app, the menu, or directly:

```sh
recordo config set style.background_image "~/Pictures/backdrop.jpg"
recordo config set style.background_image ""      # back to the gradient
```

The image is scaled to **cover** and centre-cropped, so any aspect ratio works.

| Setting | Meaning |
|---|---|
| `camera.zoom_percent` | how far to zoom in; `0` disables zooming, `45` means 1.45x |
| `camera.zoom_in_s` / `hold_s` / `zoom_out_s` | how long the zoom ramps, dwells and releases |
| `camera.follow_hz` | cursor-follow springiness; higher tracks more tightly |
| `camera.follow_deadzone_percent` | how far the cursor may wander before the camera follows, as a percentage of the visible width. `0` follows continuously |
| `style.padding` | how much background shows around the window |
| `style.corner_radius` | window corner rounding |
| `style.bg_top` / `bg_bottom` | background gradient, RGB 0-1 |
| `style.background_image` | image behind the window; overrides the gradient. `""` uses the gradient. Accepts `~` and relative paths |
| `style.chrome` | `auto`, `none`, `window` or `browser` |
| `audio.microphone` | record voice over alongside the screen. Off by default |
| `audio.device` | which microphone, matched by name. Empty uses the system default |
| `webcam.enabled` | show a webcam picture-in-picture over the recording. Off by default |
| `webcam.device` | which camera, matched by name. Empty uses the system default |
| `webcam.position` | corner it sits in: `bottom-left`, `bottom-right`, `top-left` or `top-right` |
| `webcam.inset` / `offset` | distance from that corner, and a nudge on top of it, in points |
| `webcam.size_percent` | height, as a percentage of the exported frame's height |
| `webcam.shape` | `circle` or `rect` |
| `webcam.corner_radius` | corner rounding for `rect`; ignored for `circle` |
| `webcam.mirror` | mirror the image, so it reads the way a mirror does |

All lengths are in **points** and scale with the capture, so the look is identical on
Retina and non-Retina displays.

### Window chrome

`chrome = "auto"` decides per recorded app:

- **Browsers** get a drawn macOS frame with traffic lights and a blank URL pill, and only
  the web page is kept. The page bounds come from the browser itself via the
  Accessibility API, so they adapt to a toggled bookmarks bar.
- **Native apps** get no added frame — they already draw a title bar, and adding another
  gives a window inside a window.

Without Accessibility permission, browsers fall back to cropping `style.browser_crop_top`
points off the top, which is only a guess. The renderer says so when it happens.

### Voice over

Off by default — a recording should never pick up the room by surprise.

```sh
recordo config set audio.microphone true
recordo --mic -s 30              # or just for this run
recordo devices                  # see which microphone will be used
recordo config set audio.device "Space Q45"
```

The microphone is captured by the same ScreenCaptureKit stream as the screen, so it needs
no separate encoding pass and no manual sync: both land in `capture.mp4` on the same
clock, and `render`/`export` carry the audio through untouched. macOS asks for Microphone
permission the first time; `doctor` reports whether it is granted.

### Webcam

Off by default, same reasoning as voice over.

```sh
recordo config set webcam.enabled true
recordo --webcam -s 30            # or just for this run
recordo devices                   # see which camera will be used
recordo config set webcam.device "Desk View Camera"
recordo config set webcam.position top-right
recordo config set webcam.shape rect
```

The camera records to its own `camera.mp4` alongside `capture.mp4`, on the same host
clock ScreenCaptureKit uses, so the render step lines the two up exactly rather than
guessing an offset from how long the camera took to start. A camera that is missing, in
use elsewhere, or denied degrades the recording to screen-only rather than failing it —
the same way a denied Input Monitoring degrades to "records and pans, never click-zooms".
`camera.mp4` is removed by `recordo prune` along with the rest of the raw capture.

## Privacy

Everything stays on this machine. There is no account, no upload, no telemetry and no
network code — `scripts/check-local-only.sh` asserts that against the built binary on
every run, rather than leaving it as a promise.

```sh
go build -o bin/recordo ./cmd/recordo && ./scripts/check-local-only.sh bin/recordo
```

It checks the Go code the linker kept rather than socket imports, which every Go binary on
macOS declares whether or not it networks: no dialer, listener, resolver, connection, HTTP
or TLS code may survive into the binary. A second check fails the moment a networking
package enters the dependency graph. Both run in CI, which you can reproduce locally with
`go run ./ci`.

Recordings live in `~/Movies/Recordo/`, created `0700` with every file `0600`, so
other accounts on the machine cannot read them. The config directory is the same.

The cursor tap listens for **mouse events only** — no keyboard event type is registered,
so it cannot observe keystrokes even with Input Monitoring granted. Cursor position is
polled and needs no permission at all.

A terminal recording talks to Rex only through the `rex` command, which reaches the local
Rex server. Its `terminal.jsonl` holds every screen the pane showed, as text, and counts
as raw: `prune` removes it along with `capture.mp4`.

`capture.mp4` is the **unredacted** recording: for a browser it still contains the tab
strip and address bar that the render removes. Keeping it lets you re-render without
re-recording, but it does mean the raw version stays on disk:

```sh
recordo prune                  # drop raw captures, keep the rendered videos
recordo prune --older-than 7   # only recordings a week old or more
recordo prune --all            # remove recordings entirely
```

Without `--all` it only touches recordings that already have a render, so it cannot delete
the sole copy of anything. See [SECURITY.md](SECURITY.md) for the full picture,
including known limitations.

## Known limitations

- **Windows on another Space cannot be recorded.** macOS reports a bogus position for
  them, which would produce a black video, so the tool refuses with an explanation.
  Switch to that Space first.
- **Chromium browsers** (Edge, Chrome, Brave) only expose their accessibility tree on
  request, and not at all while parked on another Space. Safari is reliable.
- **A window that runs past the edge of the screen cannot be recorded as it is**, since
  the capture is cropped from one display. Move it fully onto the screen.
- Rendering runs several times faster than real time at laptop resolutions, with less
  headroom at 4K.
- **Terminal recordings** (`recordo rex`) record no voice over or webcam yet, and draw
  no inline images (kitty graphics, sixel). Rex's theme and font are read from the app's
  preferences rather than an API, so a future Rex version could move them; recordo then
  says so and falls back to palette colours and Go Mono. Cursor effects (Rex's cursor
  shaders) are not drawn. recordo cannot record the pane it runs in.


## Licence

Dual-licensed under either of:

- MIT ([LICENSE-MIT](LICENSE-MIT))
- Apache License 2.0 ([LICENSE-APACHE](LICENSE-APACHE))

at your option.

### On FFmpeg

recordo **executes** `ffmpeg` as a separate process and never links against it, so
FFmpeg's GPL licence does not extend to this project. No FFmpeg binary or library is
bundled or redistributed here — you install it separately.

Video is encoded with `h264_videotoolbox`, the hardware encoder built into macOS, so
H.264 patent licensing is covered by Apple's operating system rather than by this
project.

`go run ./ci` reads every dependency's licence and fails the build on any copyleft
licence, so nothing GPL can be linked in by accident.

## How it is built

Go, with the macOS APIs (ScreenCaptureKit, AVFoundation, Accessibility) reached through
small Objective-C files via cgo, compositing on the GPU through WebGPU, and the terminal
interface built on [Charm](https://charm.land)'s Bubble Tea, Lip Gloss, Huh and Fang.
The code is organised as vertical slices — one folder per feature, holding its logic, its
command and its screen. [docs/code-tour.md](docs/code-tour.md) walks through it.

### Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Contributions are accepted under the same dual
licence.
