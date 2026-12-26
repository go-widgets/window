# go-widgets/window

A **pure-Go, CGO-free** windowing backend for the
[go-widgets](https://github.com/go-widgets) toolkit, with eight interchangeable
backends behind one `Open`/`Run` API — **X11**, **Wayland**, **GTK4** (opt-in),
**macOS Cocoa/AppKit**, **Windows Win32/GDI**, **Android**, **wasmbox** (the
[wasmdesk/wasmbox](https://github.com/wasmdesk/wasmbox) browser compositor) and
a **browser tab** `<canvas>`.
`Open` auto-selects per environment: a real X11/Wayland window on Linux, a real
NSWindow on macOS, a real Win32 window on Windows, a real Activity surface on
Android, and — when built for `js/wasm` — a wasmbox external client, or a `<canvas>` in an ordinary browser tab.
**One go-widgets application runs unchanged natively AND inside wasmdesk.**

The macOS backend reaches AppKit through the fleet's shared purego Objective-C
bridge [`go-macos/objc`](https://github.com/go-macos/objc) — no cgo; the Windows
backend reaches Win32/GDI through the process' own user32/gdi32/kernel32 DLLs via
`syscall.NewLazyDLL` and a `syscall.NewCallback` WNDPROC — no cgo — so both link
with `CGO_ENABLED=0`.

It implements the **X11 core protocol (v11.0) from scratch over the unix
socket** — no Xlib, no XCB, no cgo — the same sovereign transport + wire-codec
approach used by [`godbus/dbus/v5`](https://github.com/godbus/dbus).
It opens a **real window** on Linux, blits the toolkit's RGBA framebuffer into it
via the core-protocol `PutImage`, and routes X input into `toolkit.Event`.

```
┌──────────────────────────────────────────────────────────────┐
│  go-widgets/toolkit widget tree  (Button, Label, VBox, …)      │
├──────────────────────────────────────────────────────────────┤
│  window.Window   layout → painter.PixelPainter → RGBA buffer   │
│                  X events → toolkit.Event → root.OnEvent       │
├──────────────────────────────────────────────────────────────┤
│  internal/x11    sovereign X11 core protocol (from scratch)    │
│    · wire codec (both byte orders)  · setup handshake          │
│    · MIT-MAGIC-COOKIE-1 Xauthority  · keycode→keysym mapping   │
│    · request/reply/error/event demux                           │
│    · PutImage (RGBA→visual pixel packing, max-request tiling)  │
│    · MIT-SHM 1.2 fast path (shm fd over SCM_RIGHTS, ShmPutImage)│
├──────────────────────────────────────────────────────────────┤
│  unix socket  /tmp/.X11-unix/X<n>   →  X server                │
└──────────────────────────────────────────────────────────────┘
```

## Usage

```go
package main

import (
	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/window"
)

func main() {
	w, err := window.Open(window.Config{Title: "Demo", Width: 480, Height: 320})
	if err != nil {
		panic(err)
	}
	defer w.Close()

	box := toolkit.NewVBox()
	box.Append(toolkit.NewLabel("Hello from a pure-Go X11 window"))
	box.Append(toolkit.NewButton("Click me", func() { /* ... */ }))

	w.Run(box) // drives layout/draw/present + dispatches input until closed
}
```

Run the bundled example: `go run ./cmd/windowdemo`.

## Backends

`Open` returns a `Backend` (`Run`/`Close`/`Size`/`String`); the application is
backend-agnostic. The environment selects the implementation:

| GOOS/env | Backend | Transport |
| --- | --- | --- |
| Linux, `$GO_WIDGETS_GTK` set | **GTK4** (`internal/gtk`), opt-in | GTK owns the window; the framebuffer is a `GtkPicture`, and native controls (`toolkit.NativeControl`) are real GTK widgets above it. Needs the libgtk-4 runtime |
| Linux, `$WAYLAND_DISPLAY` set | Wayland (`internal/wayland`) | xdg-shell over the compositor unix socket |
| Linux, else `$DISPLAY` | X11 (`internal/x11`) | X11 core protocol over the unix socket (+ MIT-SHM) |
| macOS (`darwin`) | **Cocoa/AppKit** (`internal/cocoa`) | NSWindow + NSView via `go-macos/objc` (purego), NSBitmapImageRep present |
| Windows (`windows`) | **Win32/GDI** (`internal/win32`) | top-level HWND via user32/gdi32 syscalls + `NewCallback` WNDPROC, StretchDIBits BGRA present |
| Android, `$GW_ANDROID_SOCKET` set | **Android host** ([`go-widgets/android`](https://github.com/go-widgets/android)) | framed protocol over an abstract `LocalSocket` + a memfd surface shared with the Java host |
| Android, else | Wayland or X11, as on Linux | a shell under Termux still has a display server to dial |
| `js/wasm` | **wasmbox** (`internal/wasmbox`) | wasmbox client protocol over a `MessagePort` + a `SharedArrayBuffer` surface |
| `js/wasm`, an ordinary page | **browser tab** (`internal/tab`) | a `<canvas>` through [go-widgets/webcanvas](https://github.com/go-widgets/webcanvas): no compositor, no `SharedArrayBuffer`, no cross-origin isolation |
| other (BSD, …) | stub → `ErrUnsupported` | — |

### Native dialogs on GTK4

The GTK4 backend implements `Dialogs`, so `window.OpenFile`, `window.SaveFile`,
`window.Alert` and `window.Confirm` show `GtkFileDialog` and `GtkAlertDialog`.
Those classes are new in GTK 4.10: on an older GTK the calls answer
`ErrNotSupported` instead of crashing. Cancel and Escape are `ErrCancelled`, paths
come back as `g_file_get_path` gives them, and the callback runs once on its own
goroutine. CI drives each dialog on real GTK under Xvfb; portal-backed dialogs
(Flatpak, a desktop session) are not exercised there.

### Input methods in painted fields

A focused `Entry` or `TextView` that implements `toolkit.Composer` is driven by
the platform's input method on the Cocoa (`NSTextInputClient`), GTK4
(`GtkIMContext`) and Win32 (IMM32) backends: preedit shown at the caret, commit,
cancel, and the candidate window anchored at `CompositionRect`. The preedit is
bounded (`toolkit.MaxPreeditRunes`, `MaxPreeditSegments`) and fuzzed
(`FuzzBuildPreedit`). Proven: macOS live (a dead key on the French layout gives
ê), GTK under Xvfb with `GtkIMContextSimple` driven by xdotool, and the Win32
mapping. Not proven: a live Windows IME, its candidate window or TSF, ibus and
fcitx, and Kana on macOS (the input source cannot be enabled non-interactively).

### macOS Cocoa/AppKit backend (`darwin`)

On macOS `Open` creates a real **NSWindow** with a flipped content **NSView**,
presents the toolkit's RGBA framebuffer by wrapping it in an
**NSBitmapImageRep** drawn in `-drawRect:`, and decodes native
`NSEvent` mouse/scroll/key input into `toolkit.Event`. It honours the opt-in
`DamageRenderer` (only damaged rectangles are invalidated via
`-setNeedsDisplayInRect:` and re-blitted). Everything runs through
[`go-macos/objc`](https://github.com/go-macos/objc) over
[purego](https://github.com/ebitengine/purego) — **no cgo**. The OS-independent
`NSEvent`→`toolkit.Event` mapping, flipped-view coordinate maths and
damage→dirty-rect conversion live in a sovereign, 100%-covered codec
(`internal/cocoa/mapping.go`); the darwin-only AppKit glue
(`internal/cocoa/cocoa_darwin.go`) is proven live on-device by the
`darwin (cocoa)` CI lane (open a window, render it, assert sampled pixels,
synthesise a click + key and assert the dispatched event + the button counter).

**On the GPU (`Config.GPU`):**
- **Drawing:** the widgets are recorded through
  [go-widgets/gpupainter](https://github.com/go-widgets/gpupainter) into a
  [go-gfx/gpu2d](https://github.com/go-gfx/gpu2d) list, which its Metal renderer
  draws.
- **Presenting:** a second kernel copies the frame into a **CAMetalLayer**
  inserted as the bottom sublayer of the view's layer. The frame never comes
  back to the CPU, and `-drawRect:` has nothing to blit.
- **Native controls:** they are subviews, so they stay above the frame.
- **Exactness:** the frame is the CPU path's, byte for byte.
  `TestLiveCocoaWindowOnTheGPUDrawsTheCPUFrame` compares it with
  `PixelPainter` on a live window, before and after a resize. gpu2d's own test
  reads the drawable back on the GPU and finds every byte.
- **Fallbacks:** a window with a translucent material stays on the CPU path,
  because its effect views show through holes punched in the CPU framebuffer.
  So does a machine where Metal will not start. The window works as it would
  without the option, and `GPU()` / `GPUError()` on the back-end say which
  happened.

```go
w, err := window.Open(window.Config{Title: "on the GPU", GPU: true})
```

`BenchmarkLiveCocoaWindowFrame` measures one whole frame painted and presented
in a live window. Setup: Apple M4 Max, 8 interleaved rounds under abbench
`--max-load 8`, benchstat medians, process CPU time per frame:

| window | CPU path | GPU path |
|---|---:|---:|
| 960 × 640 | 1.58 ms | 0.59 ms (−62.6 %) |
| 1920 × 1200 | 5.96 ms | 0.99 ms (−83.4 %) |

On the GPU path the wall time per frame is the display's refresh (8.3 ms on a
120 Hz panel). Presenting faster than the display shows frames waits in
`nextDrawable`, which is the intended vsync.

**On the GPU on Linux (`Config.GPU`, X11 and Wayland):**
- **Drawing:** the same recording through gpupainter into a gpu2d list, drawn by
  gpu2d's **Vulkan** back-end (`gpu2d/vulkan`, over
  [go-gfx/vulkan](https://github.com/go-gfx/vulkan): pure Go, `libvulkan.so.1`
  through purego, no cgo).
- **Presenting:** the renderer's `Pixels()` are copied into the window's own
  framebuffer, which the back-end presents as it always did: MIT-SHM (or
  `PutImage`) on X11, `wl_shm` on Wayland. The frame therefore crosses the CPU
  once; nothing is shared with the display server by dma-buf yet (that is L2
  and L3 of gpu2d's `docs/NATIVE.md`). It is the "Vulkan raster with CPU
  present" fallback of that design, shipped as the first step.
- **Exactness:** the frame is the CPU path's, byte for byte, under lavapipe.
  `TestLiveGPUX11ShowsTheCPUFrame` reads the window back from Xvfb with
  `XGetImage` and compares it with a window that did not ask for the GPU and
  with `PixelPainter`, before and after a resize.
  `TestLiveGPUWaylandShowsTheCPUFrame` compares the `wl_shm` buffer the window
  committed with the CPU window's and with `PixelPainter` packed as ARGB8888,
  and, under its own headless sway, grim's capture of the output. Whether a
  given hardware device agrees is gpu2d's parity measurement, not this
  package's.
- **Fallbacks:** where Vulkan is unavailable (`gpu2d/vulkan.ErrUnsupported`: no
  loader, no driver) or a frame is refused (`gpu2d.ErrTooLarge`, a lost device,
  a timeout), the window draws on the CPU, keeps running, and says why through
  `GPU()` and `GPUError()` on the back-end, as on macOS. As on macOS a refusal
  is for good: the renderer is released and every later frame is a CPU frame
  (the first of them a whole one, even for an incremental root, whose damage was
  not tracked while the GPU drew). While the GPU draws, an incremental root is
  redrawn whole. On android (CGO-free) there is no Vulkan binding
  (go-gfx/vulkan v0.2.1 builds its stub there), so the window stays on the CPU
  and `GPUError` says so.
- **The live proof off a GPU:** `test/gpu-linux/Dockerfile` is lavapipe, Xvfb
  and headless sway in a container; the tests start the servers themselves
  (`WINDOW_GPU_SPAWN=1`) and `WINDOW_GPU_REQUIRE=1` makes a missing device a
  failure. The same tests are the `live GPU (lavapipe, X11 + Wayland)` CI lane.

`BenchmarkLiveGPUFrame` measures one whole frame painted and presented in a live
window. **These are software numbers:** the "GPU" is lavapipe (llvmpipe, LLVM
19.1.7, 16 threads) in a linux/arm64 container on an Apple M4 Max, so the GPU
path is a CPU rasterizer plus the copy, and a hardware device is a different
measurement. 6 interleaved rounds (cpu, gpu, cpu, ...) under abbench
`--max-load 8`, 30 frames each, benchstat medians; `cpu-ns` is the process's
CPU time per frame, every thread. A Wayland frame includes one round trip with
the compositor, for both paths.

| window | protocol | CPU path, wall / cpu | GPU path (lavapipe), wall / cpu | allocs/op CPU / GPU |
|---|---|---:|---:|---:|
| 960 × 640 | X11 | 2.47 ms / 2.48 ms | 3.62 ms / 25.8 ms | 30 / 89 |
| 960 × 640 | Wayland | 2.14 ms / 2.13 ms | 3.26 ms / 23.3 ms | 64 / 127 |
| 1920 × 1200 | X11 | 8.41 ms / 8.46 ms | 11.7 ms / 89.7 ms | 30 / 89 |
| 1920 × 1200 | Wayland | 7.75 ms / 7.71 ms | 10.5 ms / 86.9 ms | 64 / 128 |

Under lavapipe the GPU path costs more CPU time than the CPU path (about ten
times) and more wall time (35 to 52 %): there is no GPU to take the work. The
fractal run (RADV) that decides whether it pays on a real one is pending.

**On the GPU on Windows (`Config.GPU`, opt-in):**
- **Drawing:** the same recording through gpupainter into a gpu2d list, drawn by
  gpu2d's **Direct3D 11** back-end (`gpu2d/d3d11`, over go-mswin/d3d11), and
  copied by a second kernel into the back buffer of a **flip-model swap chain**
  (`FLIP_DISCARD`, `R8G8B8A8_UNORM`, back buffers used as UAVs) on the window's own
  HWND: the frame never returns to the CPU. While the swap chain exists `WM_PAINT`
  only validates the update region, because a flip-model window shows nothing but
  its swap chain.
- **Proof, and what it is not:** `TestLiveGPUWindowPresentsTheCPUFrame` runs on
  `windows-latest`, with a real window and gpu2d's **WARP** (software) device:
  the back buffer, read through staging just before the swap chain presents it,
  equals the frame `PixelPainter` draws from the same widgets, byte for byte,
  before and after a resize. Nothing observed what a screen showed (a hosted
  runner has no one to look), and **no Windows GPU has run it**: whether a
  given GPU's driver accepts a UAV on a flip-model back buffer is unknown (the
  documentation neither promises nor forbids it; WARP accepts it) and is
  gpu2d's parity measurement to make. A frame the device refuses, or a device
  that will not start, leaves the window on the GDI path, with `GPUError()`
  saying why; both are tested. Child controls (the native-control seam) over a
  swap chain have not been tried.

### Windows Win32/GDI backend (`windows`)

On Windows `Open` declares **Per-Monitor-V2 DPI awareness**, registers a window
class and creates a real **titled, resizable top-level HWND**, presents the
toolkit's RGBA framebuffer by packing it **BGRA** into a top-down 32bpp DIB and
blitting it with **`StretchDIBits`** on `WM_PAINT`, and decodes native `WM_*`
mouse/wheel/key messages into `toolkit.Event`. It honours the opt-in
`DamageRenderer` (only damaged rectangles are re-packed and `InvalidateRect`'d,
so `WM_PAINT`'s update region blits just those). To stay readable on HiDPI it
renders the toolkit at **logical size** and lets the OS up-sample to the physical
client area (scale = `GetDpiForWindow`/96), rather than rendering at device
pixels and presenting into a smaller area. The whole path reaches Win32 through
the process' own **user32/gdi32/kernel32** DLLs via `syscall.NewLazyDLL` and a
`syscall.NewCallback` WNDPROC — **no cgo**. The OS-independent `WM_*`→
`toolkit.Event` mapping, RGBA→BGRA DIB packing, DPI/size maths and
damage→`InvalidateRect` conversion live in a sovereign, 100%-covered codec
(`internal/win32/mapping.go`); the windows-only Win32 glue
(`internal/win32/win32_windows.go`) is proven live **on-device** on a Windows 11
**arm64** QEMU VM — a real Win32 window rendering a `VBox`+`Label`+`Button`
([capture](internal/win32/win32-capture-2026-08-10.png)), with three injected
`WM_LBUTTONDOWN`/`UP` messages driving the button's counter `0 → 3` end to end
through the WNDPROC ([after](internal/win32/win32-input-2026-08-10.png)).

### Android backend (`android`)

Android is the one target where a CGO-free process **cannot own a window at
all**: the entire graphics and input API sits behind JNI, so there is no
syscall-level surface to claim the way X11, Wayland, Win32 and AppKit each
offer one. The backend answers that by not trying — the application runs as the
Go half of [`go-widgets/android`](https://github.com/go-widgets/android), where
a thin Java host owns the `Activity` and the `SurfaceView`, and the Go side owns
layout, widgets, theme and hit-testing. Pixels cross through a **memfd** both
processes map (Go writes RGBA\_8888, which is Android's ARGB\_8888 byte for
byte, so the blit is a plain copy); input, insets, IME text and the
accessibility tree cross a framed protocol over an abstract `LocalSocket`.

`GOOS=android` names **two** environments, and `Open` distinguishes them by the
one fact only a host can produce: it exports `$GW_ANDROID_SOCKET` when it spawns
the application. Set means an APK, and the host is dialled. Unset means a shell
— under Termux, against Termux:X11 or a Wayland compositor — where the ordinary
Linux path is both right and available, so `Open` falls through to it. One
binary serves both, chosen by what is actually there rather than by a build tag.

The `Backend` that `Open` returns there wraps the `*android.Client` and keeps its
methods (`SetTheme`, `Insets`, `Density`, …), adding `AppearanceReader`. A type
assertion to `*android.Client` itself no longer holds.

⚠ **`android/arm64` is the only Android target Go links CGO-free**; `arm`,
`amd64` and `386` all require external cgo linking. CI asserts both halves of
that — the one that works and the three that do not — so the day Go widens it,
the build says so.

### Browser tab backend (`js/wasm`, an ordinary page)

When the page is not a wasmbox client -- it has a `document` and the wasmbox
worker never installed its hook -- `Open` returns a backend that draws into a
`<canvas>` of the page (`Config.Canvas`, default `"screen"`) through
[go-widgets/webcanvas](https://github.com/go-widgets/webcanvas). The page needs
nothing special: no COOP/COEP headers, so it can be served as static files from
anywhere, behind any web tier. The same `w.Run(root)` drives the tree: pointer,
wheel and keyboard become toolkit events carrying Ctrl, Shift, Alt and Meta,
drag-and-drop goes through the same controller as the other backends, the
canvas follows the page's layout, and a root that renders incrementally repaints
only its damage. It is a `Repainter` like the native backends: `Repaint`, from
any goroutine, draws the next animation frame, so a result that arrives with
nobody touching the page still reaches it.

The tab is readable by a screen reader. The tree's accessibility nodes (role,
name, value, focus, disabled, read-only, multiline, range, a stable key) become
webcanvas's accessibility mirror, a hidden DOM subtree beside the canvas, and
every `TextView` or `CodeEditor` gets webcanvas's text layer, so a text field is
one `textbox` that the browser's find, selection and assistive technology see.
Names come from widgets and reach the DOM only as text. A field with no name is
still published, as on the native bridges. The conversion is one exported
package, `github.com/go-widgets/window/webmirror`, which any scene drawn on a
webcanvas can reuse (`webmirror.Host` implements `webcanvas.A11yAware` and
`webcanvas.TextInputHost` over one or several widget trees).

```html
<canvas id="screen" style="width:100vw;height:100vh"></canvas>
<script src="wasm_exec.js"></script>
<script>
  const go = new Go();
  WebAssembly.instantiateStreaming(fetch("app.wasm"), go.importObject).then(r => go.run(r.instance));
</script>
```

### wasmbox client backend (`js/wasm`)

On `js/wasm` the environment *is* the [wasmdesk/wasmbox](https://github.com/wasmdesk/wasmbox)
browser compositor, so instead of dialling a display server the backend runs as
an **external client** of the compositor: it allocates the surface
`SharedArrayBuffer`, posts `hello` over its per-client `MessagePort`, awaits
`welcome`, paints the widget tree into the SAB and posts `commit` — whole-surface,
or (when the root implements `DamageRenderer`, e.g. `toolkit/scene.HostRoot`)
just the damaged rectangles. Incoming `input` messages map to `toolkit.Event`
exactly as the X11/Wayland backends do. The wire protocol
([wasmbox `docs/protocol.md`](https://github.com/wasmdesk/wasmbox/blob/main/docs/protocol.md))
is implemented in a sovereign, transport-agnostic codec (`internal/wasmbox/protocol.go`,
unit-tested to 100% on every GOOS); the `syscall/js` glue (`client_js.go`) only
carries the live JS handles. **The wasmbox repository is not modified** — this is
purely a client-side backend plus a worker shim.

Build the client and run it inside a compositor:

```sh
clients/gowidgets/build.sh          # → clients/gowidgets/{gowidgets.wasm,wasm_exec.js}
# a wasmbox compositor spawns it via:
#   wasmboxSpawnExternal("<origin>/clients/gowidgets/worker.js")
```

The live browser proof (headless Chromium via Playwright, served by wasmbox's
own COOP/COEP `cmd/serve`) lives in `test/`, in two tiers:

- **Real desktop** (`test/probe-wasmbox-real.mjs`) — drives the **actual
  wasmdesk/wasmbox Ruby compositor** (`compositor/*.rb` on the pure-Go rbgo
  interpreter, baked into `wasmbox.wasm`). It boots the real desktop, spawns
  this client with the documented
  `globalThis.wasmboxSpawnExternal("clients/gowidgets/worker.js")` hook (a real
  external Worker + wasm instance over the step-C.1 `MessagePort` + SAB), reads
  the compositor's own composited pixels (`__wasmboxReadRegion`) to assert the
  VBox+Label+Button rendered at the window's live focused rect, and injects a
  **real** `page.mouse.click` that the compositor routes to the focused window —
  asserting the counter goes `0→1` (input → `toolkit.Event` through the real
  input routing). Captured: `test/wasmbox-live-proof-real-desktop-2026-08-09.png`
  (the go-widgets window composited on the rbgo desktop, reading "Clicks: 1").
  The wasmbox repo is **unmodified**; the client is served same-origin via a
  symlink overlay — see [`test/README-real-desktop.md`](test/README-real-desktop.md).
- **Deterministic floor** (`test/probe-wasmbox.mjs`) — the same assertions
  against `test/harness.html`, a protocol-faithful compositor stand-in, so the
  wire + SAB + input round-trip are exercised even without building the ~80 MB
  Ruby compositor. Captured: `test/wasmbox-live-proof-2026-08-09.png`.

## Public API

- `window.Open(cfg Config) (Backend, error)` — open a window on the back-end
  the environment calls for (see [Backends](#backends)). Where there is none
  (the BSDs, …) it returns `window.ErrUnsupported`, so cross-builds stay green.
- `Backend.Run(root toolkit.Widget) error` — the host loop: initial
  layout/draw/present, then translate the platform's input (on X11: `Expose`,
  `KeyPress/Release`, `ButtonPress/Release`, `MotionNotify`, `ConfigureNotify`,
  `ClientMessage`) into `toolkit.Event` and dispatch it, re-laying-out on resize.
- `Backend.Close() error`, `Backend.Size() (int, int)`, `Backend.String() string`.
- `window.Screens() ([]Screen, error)` — enumerate the attached displays,
  primary first, in logical points with the desktop's panels excluded. Safe to
  call before `Open`, since picking an output is something an application does
  on the way in. **macOS** answers through Cocoa, **X11** through RANDR 1.5
  (shared with the screen capture in
  [`go-freedesktop/x11`](https://github.com/go-freedesktop/x11), not a second
  copy of it), **Wayland** through `wl_output`, and **Windows** through
  `EnumDisplayMonitors` (shared with `go-mswin/screencapture` through
  [`go-mswin/win32`](https://github.com/go-mswin/win32)). Only `js/wasm` still
  returns `window.ErrScreensUnsupported`.

  `Screen.Name` is the panel's **own** name where the platform offers one — the
  product string out of its EDID, `"DELL U2720Q"` — falling back to the
  connector (`"HDMI-1"`, `"DP-2"`, `\\.\DISPLAY1`) on a display that
  publishes none, **and also when two attached displays publish the same one**:
  two identical monitors say the identical thing about themselves, and a name
  that cannot tell them apart is not a name. That is what an application
  recognising a particular headset has to match on.

  On Windows the EDID lives in the registry under the monitor's device
  instance, and a panel with none falls back to the description its driver
  gives — which for the inbox monitor driver is `"Generic PnP Monitor"` for
  every panel attached, hence the rule above. Windows is also the one platform
  with **no single logical coordinate space**: each display's rectangle is in
  its own points, so on a mixed-DPI desktop they do not tile. Nothing depends
  on them tiling — `Config.Screen` takes the `Screen` value back and the
  back-end re-resolves it — but a caller doing arithmetic across two Windows
  displays should know.
- `window.VisibleScreenSize() (w, h int, ok bool)` — the usable area of the
  primary display, superseded by `Screens` for anything multi-display.
- `window.OpenChild(parent, cfg, root, onClose) (Child, error)` — the `Windows`
  capability: open a **secondary top-level window** with its own widget tree on
  the loop the parent already runs (no second `Run`). Call it from the parent's
  UI thread, e.g. a "+" button's handler; `root` is bound and its first frame
  presented before it returns. `Child` has `Close`, `Raise`, `Size` and
  `String`; `onClose` fires once, on the UI thread, whether the user or `Close`
  closed it. Closing a child never ends the parent's `Run`; closing the parent
  closes its children. Implemented by the Cocoa, GTK4 (`GO_WIDGETS_GTK=1`) and
  Win32 back-ends; X11, Wayland, wasmbox and Android answer
  `window.ErrNotSupported`. `cmd/childdemo` shows it.
- `window.SetContentSize(target, w, h)` — the `ContentSizer` capability: resize
  an open window's content area, in **logical points** (the unit of
  `Config.Width`/`Height`), keeping its top-left corner fixed; the handler sees
  it as a normal `Resize`. It lets a window fit its content as the content
  changes. Implemented by Cocoa (main window and children); the other
  back-ends answer `window.ErrNotSupported`, so callers fall back to the
  opening size.
- `window.Show(b)`, `window.Hide(b)`, `window.Raise(b)` — the `Visibility`
  capability: take an open window off the screen **without closing it** (`Run`
  keeps running and the widget tree keeps its state), put it back, and bring it
  to the front with the keyboard focus. It is what a system-tray application
  needs: its "Open" item raises the window already there, and its window can
  hide while the application carries on in the tray. Safe from any goroutine;
  each returns once the request is on its way to the window's own thread.
  A back-end that cannot do one says so with `window.ErrNotSupported`, and a
  closed window answers `window.ErrClosed`.

  | back-end | Show | Hide | Raise |
  |---|---|---|---|
  | X11 | `MapWindow` | ICCCM withdraw (unmap + synthetic `UnmapNotify`), so it leaves the taskbar | map, stack above, EWMH `_NET_ACTIVE_WINDOW` |
  | Wayland | the initial commit again, then the next configure maps it | null buffer + commit (unmap) | `ErrNotSupported`: xdg-shell has no such request, and xdg-activation needs a token from the user's input to this window |
  | macOS (Cocoa) | `orderFront:` | `orderOut:` | out of the Dock, activate the app, `makeKeyAndOrderFront:` (a passive window is only ordered front) |
  | Windows (Win32) | `SW_SHOWNA` | `SW_HIDE` | `SW_RESTORE`/`SW_SHOW` + `SetForegroundWindow` |
  | GTK4 | `gtk_widget_set_visible(true)` | `gtk_widget_set_visible(false)` | `gtk_window_present` (a Wayland compositor may only mark the window as wanting attention) |
  | Android, wasmbox | `ErrNotSupported` | `ErrNotSupported` | `ErrNotSupported` |

  Focus is the platform's to grant: under focus-stealing prevention a window
  manager, or Windows' foreground lock, may mark the window as wanting
  attention instead, and Raise cannot tell. Under an X11 window manager a
  window shown again is placed by the manager, as a new one would be.
- `Config.HideOnClose` — the window's own close control (title-bar button,
  `WM_DELETE_WINDOW`, `WM_CLOSE`, the compositor's close request) hides the
  window instead of ending `Run`; only `Backend.Close` ends it. This is the
  other half of a tray application: the window goes away, the process stays.
  Honoured by X11, Wayland, GTK4, macOS and Windows; `Open` answers
  `window.ErrNotSupported` on Android and wasm rather than quit on close
  after being asked not to.
- Native control extras. A `toolkit.NativeControl`'s `Menu` (context menu) and
  `Image`/`ImageOnly` (a PNG on a button) are applied on every native host:
  Cocoa as before; GTK4 as a popover menu on right-click and a picture in the
  button; Win32 as a `TrackPopupMenu` on `WM_CONTEXTMENU` and a bitmap on the
  button (beside the caption with comctl32 v6, alone otherwise). They are
  reapplied only when they change, a pick runs the newest closure, and the PNG
  is bounded to 1 MiB and 1024x1024 before any pixel is allocated. A Win32
  edit field keeps its own Cut/Copy/Paste menu.

### The menu bar: `window.MenuBar`

`window.SetMenuBar(b, appName, menu)` installs the application's menu bar from
the same `tray.Menu` model a tray icon uses (labels, key equivalents, checkmarks,
separators, submenus, handlers); `tray.EditMenu()` is the standard Edit menu, so
copy and paste work in native text fields. Safe from any goroutine, and the menu
is rebuilt only when `Menu.Signature()` changed (handlers are always current).

- macOS: the menu bar at the top of the screen (`NSApp.mainMenu`), with the
  standard application menu (About, Hide, Quit) first, named `appName`.
- Windows: the window's menu bar (`CreateMenu`, `SetMenu`); key equivalents are
  shown as accelerator text (`Ctrl+S`) and handled by the window.
  Edit rows show their key but leave it to the focused field.
- GTK 4 (`GO_WIDGETS_GTK`): a `GtkPopoverMenuBar` over a `GMenu` above the
  window's content. Key equivalents are window-wide shortcuts (`Ctrl+S`) that
  take precedence over the content; a check row is a stateful action that
  follows the host's `Checked`. Edit rows show their key but leave it to the
  focused field. The bar is hidden for a nil or empty menu.
- X11, Wayland, wasmbox, Android: `window.ErrNotSupported`. The sovereign X11
  and Wayland backends have no painted menu bar.

### The system's light/dark mode: `window.AppearanceReader`

`Appearance()` says whether the system is dark, and its accent colour where one
is published. It is cheap enough to poll: compare with the last reading.
`Unknown` means the system expressed no preference or could not be asked
(`Dark` is false then): keep your own theme rather than read it as light.

| back-end | source | live |
|---|---|---|
| X11, Wayland, GTK4 | XDG desktop portal `org.freedesktop.appearance` `color-scheme` (0 and unrecognised values are `Unknown`) | when polled, read at most twice a second |
| browser tab | `matchMedia("(prefers-color-scheme: dark)")`; `light` also means "no active preference" | yes: the `change` event redraws the tab |
| wasmbox client | the compositor: `color_scheme` (`"dark"` or `"light"`) in `welcome`, then `{type:"appearance", color_scheme}` on change | yes: the message redraws the client. A compositor that sends neither reads `Unknown` |
| Android host | the system setting the host announces; one that announces none reads `Unknown` | yes: a switch repaints the window |
| macOS, Windows | the platform's own setting | see those back-ends |

Polling in a widget's `Draw` is enough on the two web back-ends and on Android: a
switch redraws the whole window, an idle `scene.HostRoot` included. (A custom
`DamageRenderer` root without `Invalidate` and `Children` is given no damage:
poll in its `SetBounds` and report it.) X11, Wayland and GTK4 are not told of a
switch, so an idle application draws no frame: poll on a timer, then invalidate
what changes and `Repaint`.

A portal that is slow or does not answer holds the caller for about 200 ms
once, not again on later polls: `Appearance()` returns the last reading, or
`Unknown` without one. The portal's `SettingChanged` signal starts a read at
once, so the next poll has the change; signals cause at most one read per
500 ms, and the last change of a burst is read when that time is up. From a portal slower than 200 ms, a
change shows at the first poll after its read is in: `Appearance()` never
waits for it on the UI thread.

A setting the portal does not have (`NotFound`), or an accent outside the 0..1
range, counts as unset. A setting it fails to reply for keeps its last value.
The settings are read with `ReadOne`, or with `Read` on portals that predate
it, which is remembered for the connection.

Each window has its own session-bus connection, closed with the window. A bus
that is missing or lost is dialled again at most once every 10 s. No bus is
started for it: with no `DBUS_SESSION_BUS_ADDRESS` and no socket in the runtime
directory there is no portal.

The web back-ends and Android have no accent colour and no system font, and
child windows do not implement it. The capability reports the mode; it does not
restyle anything: a back-end's background stays the `Config.Theme` it was opened
with. (On Android, `SetTheme` changes it.)

### Results from other goroutines

Every backend that has a run loop to wake is a `Repainter`: X11, Wayland, GTK,
macOS, Windows and the browser tab. `Repaint` is safe from any goroutine, but
widget state is not, so post the change to an
[`mvvm.Queue`](https://github.com/go-widgets/mvvm) whose wake is `Repaint`
(`Queue` is in go-widgets/mvvm **v0.14.0 or later**; this module itself builds
against an older mvvm, so an application that uses it requires
`github.com/go-widgets/mvvm` at v0.14.0 or above in its own go.mod), and
<!-- docsym:allow mvvm.Queue mvvm.NewQueue -- application code: Queue is in mvvm v0.14.0+, and this module does not import mvvm itself -->
drain it in the root container's `SetBounds`, which every backend calls before it
draws:

```go
w, _ := window.Open(cfg)
var wake func()
if r, ok := w.(window.Repainter); ok {
	wake = r.Repaint
}
q := mvvm.NewQueue(wake)
go func() { v := fetch(); q.Post(func() { vm.Result.Set(v) }) }()

type root struct{ *toolkit.VBox; q *mvvm.Queue }
func (r *root) SetBounds(b toolkit.Rect) { r.q.Drain(); r.VBox.SetBounds(b) }
```

## Design notes

- **Sovereign protocol.** `internal/x11` speaks the wire format byte-for-byte
  and is transport-agnostic (`io.ReadWriteCloser`), so the full
  request/reply/event machine is tested in-process against a scripted fake
  server — **100 % statement coverage** on the codec, Xauthority parser and
  keysym mapping, both byte orders, error branches included.
- **Present.** The toolkit's `painter.PixelPainter` renders into the backing
  RGBA buffer; the backend converts to the screen visual's pixel layout
  (channel masks + image byte order) and tiles `PutImage` under the server's
  maximum request length. A root that implements `DamageRenderer`
  (`toolkit/scene.HostRoot` is the reference) reports the rectangles it
  repainted, and X11 (MIT-SHM `ShmPutImage`), Wayland (`wl_shm` damage),
  Cocoa, Win32, wasmbox and GTK4 present only those. The first frame, a resize
  and an X11 `Expose` still present the whole surface. On GTK4 the damage goes
  to `GdkMemoryTextureBuilder`'s update-texture and update-region (libgtk-4
  4.16 or newer, chosen at run time by `gtk4.TextureUpdateSupported`; older
  runtimes keep the whole upload). The builder needs a GBytes spanning the
  whole frame (the region only tells GTK what it need not re-render), so the
  copy cannot be narrowed to the damage; instead the framebuffer lives in GLib
  memory that the texture shares, and a present copies no byte (it was the whole
  frame, 128000 bytes for 200x160, every time). The GTK4 window follows
  resizes: the picture fills the window, a new allocation reallocates the
  framebuffer, one whole frame is presented at the new size, and damage
  resumes after it.

## Verification

- Unit tests run on `amd64`, `arm64`, and under qemu on `riscv64`, `loong64`,
  `ppc64le`, `s390x` — the big-endian wire path exercised on real big-endian
  (`s390x`) models, all strictly `CGO=0`.
- A **live X11 proof** (`-tags=integration`, `WINDOW_X11_INTEGRATION=1`) runs
  under Xvfb: it opens a window, presents a known four-quadrant pattern,
  captures it with `import`, asserts the sampled pixels, then synthesises a
  click and a key with `xdotool` and asserts the dispatched `toolkit.Event`.
  `TestLiveX11Visibility` hides, shows and raises real windows there and reads
  the result from the server (`xdotool search --onlyvisible`, and the pixel on
  top where two windows overlap); the same assertions are made against
  scripted fakes in-process. The Cocoa lane's `TestLiveShowHideRaise…` asks a
  real `NSWindow` from another goroutine and reads `-isVisible` /
  `-isMiniaturized` back from AppKit. The Wayland request order is proven
  against a fake compositor that enforces xdg-shell's map/unmap rules; the
  Win32 decision table is unit-tested, and its UI-thread calls are
  compile-verified only.
- A **live AT-SPI proof** (`live-atspi` CI job, `WINDOW_ATSPI_LIVE=1`) runs
  under Xvfb with a session D-Bus and `at-spi2-core`: it publishes a tree with
  an enabled and a disabled button, dumps the registry's view of it, asserts
  `push button` roles with their labels and the `ENABLED`/`SENSITIVE` states,
  fires the `click` action and sees one click reach the handler. A disabled
  node is `AXEnabled` false on macOS, `IsEnabled` false in UI Automation and
  drops `ENABLED`/`SENSITIVE` in AT-SPI (a `StateChanged` signal announces the
  change). The UI Automation fragment answers `BoundingRectangle` with each
  element's screen rectangle, on Windows ARM64 too: the Go runtime's callback
  entry does not preserve D8-D15 there, which UI Automation's core relies on,
  so every Windows callback (the window procedure, the native-control
  procedures and the provider's COM vtables) goes through
  [`github.com/go-mswin/win32/wincb`](https://github.com/go-mswin/win32)
  (`win32.NewCallback`), which saves and restores them
  (go-widgets/window#188, golang/go#82503). Callbacks are made once and
  never freed; the process-wide budget is documented in that package.

## License

BSD-3-Clause. Copyright (c) the go-widgets/window authors.
