// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

// Package window is a pure-Go (CGO-free, no Xlib/XCB) X11 windowing
// backend for the go-widgets toolkit. It opens a real window on an X11
// server, blits the toolkit's RGBA framebuffer into it via the core
// protocol's PutImage, and routes X input events into toolkit.Event, so a
// go-widgets widget tree runs on a Linux desktop exactly as it does in the
// browser/wasm host.
//
// The X11 protocol itself is implemented from scratch in the internal/x11
// package over a raw byte stream, mirroring the sovereign transport+codec
// approach of a pure-Go wire library such as github.com/godbus/dbus/v5.
//
// Open dials the server named by $DISPLAY; it is implemented on Linux and
// returns ErrUnsupported elsewhere, so cross-builds stay green. The
// windowing logic (framebuffer, present, event translation, run loop) is
// platform-independent and driven through the transport-agnostic
// internal/x11 connection.
package window

import (
	"errors"
	"fmt"
	"sync"

	"github.com/go-widgets/painter"
	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/window/internal/dnd"
	"github.com/go-widgets/window/internal/gpupath"
	"github.com/go-widgets/window/internal/x11"

	xproto "github.com/go-freedesktop/x11"
)

// ErrUnsupported is returned by Open on platforms with no windowing backend —
// everything that is neither Linux (X11/Wayland) nor macOS (Cocoa/AppKit) nor
// Windows (Win32/GDI) nor the js/wasm wasmbox environment.
var ErrUnsupported = errors.New("window: no native windowing backend for this platform")

// Backend is an open, backend-specific window bound to a go-widgets scene. The
// X11 (*Window), Wayland, macOS Cocoa, Windows Win32 and wasmbox backends all
// satisfy it, so Open can return whichever the environment selects and a
// go-widgets application is backend-agnostic: it just calls Run, Size, String
// and Close.
type Backend interface {
	// Run binds root, performs the initial layout+present, then dispatches
	// server/compositor events into the widget tree until the window closes.
	Run(root toolkit.Widget) error
	// Close releases the window and its connection.
	Close() error
	// Size returns the current client size in pixels.
	Size() (int, int)
	// String identifies the window for debugging.
	String() string
}

// Compile-time assurance that the X11 window satisfies Backend.
var _ Backend = (*Window)(nil)

// Config parametrises a window.
type Config struct {
	// Title is the WM_NAME shown in the title bar.
	Title string
	// Instance and Class populate WM_CLASS (window-manager grouping). When
	// empty they default to Title (Instance) and Title (Class).
	Instance string
	Class    string
	// Width and Height are the initial client size in LOGICAL points (the unit
	// the toolkit lays out and the user reads in — not device pixels). A value ≤ 0
	// asks the backend for a readable default: the macOS (Cocoa) backend derives
	// it from the main screen's visible frame; the X11/Wayland backends use their
	// standard 640×480. A desktop shell should pass its own point size here.
	Width  int
	Height int
	// Display overrides $DISPLAY (e.g. ":0"). Empty uses the environment.
	Display string
	// Theme overrides the toolkit theme used to paint the background and
	// widgets. Nil uses toolkit.DefaultDark.
	Theme *toolkit.Theme
	// RenderScale is how many framebuffer pixels the back-end allocates per
	// logical point.
	//
	// Zero, the default, is one pixel per point. The UI is laid out and painted
	// at a readable size and the compositor up-samples it to a HiDPI display,
	// which is slightly soft but correct for every widget tree: the toolkit lays
	// out in the same units it paints in, so a framebuffer twice as wide would
	// give a window full of widgets at half the size.
	//
	// [NativeScale] follows the display's backing factor, giving a framebuffer at
	// the panel's true resolution. It is CORRECT ONLY FOR A ROOT THAT RENDERS ITS
	// OWN PIXELS at the size it is given -- a [toolkit.Surface] over an
	// application's own scene -- because such a root is told the render-pixel
	// size and composes for it, so nothing is laid out in the wrong unit. Passing
	// it with an ordinary widget tree is not an error the back-end can detect; it
	// simply makes everything half-size on a 2x display.
	//
	// Any other positive value is used as-is.
	//
	// Honoured today by the macOS (Cocoa) back-end.
	RenderScale float64
	// Screen places the window on a particular display, as returned by
	// [Screens]. Nil, the default, lets the platform choose -- which in practice
	// means the display the desktop considers active.
	//
	// The value is re-resolved against the displays attached when Open runs, so a
	// display unplugged in between is reported as an error rather than becoming a
	// window at coordinates that no longer describe anything. That case is
	// ordinary with an external panel, and routine with an XR headset.
	//
	// Honoured today by the macOS (Cocoa) back-end.
	Screen *Screen
	// Canvas is the id of the <canvas> a browser tab draws into, when the page
	// is an ordinary tab rather than a wasmdesk/wasmbox client. Empty means
	// "screen". Ignored by every other back-end.
	Canvas string
	// Fullscreen sizes the window to cover its screen entirely, with no title bar
	// and no frame. With Screen nil it covers the primary display.
	//
	// It is NOT the platform's native full-screen mode: on macOS there is no
	// Space, no animation and no menu bar at the top edge. A borderless window at
	// the panel's exact bounds is what an immersive surface needs -- every pixel
	// of the display, and nothing of the desktop -- and it is what allows one to
	// sit on an external output while the desktop carries on elsewhere.
	//
	// Honoured today by the macOS (Cocoa) back-end.
	Fullscreen bool
	// FixedSize makes the window unresizable: no resize control, no drag on an
	// edge, no zoom button.
	//
	// For a window sized to its own content there is nothing to gain from
	// resizing it and something to lose. Room has to be found for what a smaller
	// window cannot show, and the honest answers are a scrollbar in a dialogue
	// that never needs to scroll, or a reflow into a layout nobody designed. A
	// settings window is the case in point: it is exactly as big as what it has
	// to say.
	//
	// Resizable stays the default, because most windows hold content whose size
	// is the user's business rather than the layout's.
	//
	// Honoured today by the macOS (Cocoa) back-end; elsewhere it is accepted and
	// ignored, so a caller need not ask what platform it is on.
	FixedSize bool
	// Passive makes the window a picture and nothing else: it never takes the
	// keyboard, never takes a click, and the application never activates.
	//
	// It is for a window that SHOWS something rather than one somebody works in --
	// a head-up display, a viewer on a second screen, a surface inside glasses.
	// Such a window taking input is not a missing feature, it is a TRAP: it takes
	// the keyboard from whatever the person was typing into, and the pointer that
	// wanders onto the display it owns is invisible, because the picture is of
	// somewhere else and does not show where the mouse is. That was measured on a
	// pair of glasses, and the way out was unplugging them.
	//
	// A passive window is driven from outside instead -- a global shortcut, a
	// menu-bar item, a socket -- so an application that asks for this must have
	// another way in. Its own loop still runs: it repaints, resizes and closes as
	// before, and nothing about drawing changes.
	//
	// Honoured today by the macOS (Cocoa) back-end; elsewhere it is accepted and
	// ignored.
	Passive bool
	// HideOnClose makes the window's own close control -- the title bar's close
	// button, WM_DELETE_WINDOW, the compositor's close request -- take the window
	// off the screen instead of ending [Backend.Run]. The window and its widget
	// tree stay alive: [Show] or [Raise] bring it back exactly as it was, and
	// only [Backend.Close] ends Run. It is what a tray application needs, whose
	// way out is an explicit Quit rather than the last window.
	//
	// It needs the [Visibility] capability to be useful, so Open answers
	// [ErrNotSupported] where the back-end has none (Android, wasm) rather
	// than accept the flag and quit anyway. Honoured by the macOS (Cocoa),
	// Windows (Win32), GTK4, X11 and Wayland back-ends.
	HideOnClose bool

	// Immersive puts the window above the platform's own furniture -- on macOS
	// the menu bar and the Dock -- instead of underneath it.
	//
	// [Config.Fullscreen] covers the desktop and nothing more: the menu bar and
	// the Dock are drawn at window levels above an ordinary window, so on a
	// display that carries them they appear ON TOP of the picture. For a
	// surface showing captured desktops that reads as two menu bars, one of them
	// belonging to a screen the viewer is not looking at.
	//
	// It is a window level rather than a presentation option deliberately:
	// presentation options apply only while this application is active, and an
	// immersive surface driven by global shortcuts is used precisely while
	// another application has the keyboard.
	//
	// Honoured today by the macOS (Cocoa) back-end; ignored elsewhere.
	Immersive bool

	// GPU draws frames on the GPU. The widgets are recorded through
	// go-widgets/gpupainter into a go-gfx/gpu2d list. On macOS gpu2d's Metal
	// renderer draws it and the frame is presented in a CAMetalLayer, never
	// returning to the CPU. On Linux (X11 and Wayland) gpu2d's Vulkan renderer
	// draws it and the frame is copied from the renderer into the window's
	// framebuffer, which is presented through the path the window always had
	// (wl_shm, MIT-SHM or PutImage): the frame crosses the CPU once, and nothing
	// is shared with the display server by dma-buf yet. The pixels are those of
	// the CPU path, byte for byte (gpu2d and gpupainter hold that by test).
	//
	// It pays where pixels dominate: large and HiDPI windows, images,
	// animation. A small window at 1x is already cheap on the CPU.
	//
	// A window with a translucent material (macOS) stays on the CPU path,
	// because the effect views behind it show through holes punched in the CPU
	// framebuffer; so does a machine where Metal or Vulkan will not start. On
	// Linux a frame the device refuses (gpu2d.ErrTooLarge, a lost device) stops
	// the GPU path for good and is drawn on the CPU, like every frame after it.
	// None of this is an error: the window works as without the option, and its
	// GPU and GPUError methods say which happened.
	//
	// On Windows (opt-in, like the others) gpu2d's Direct3D 11 renderer draws the
	// frame and a flip-model swap chain on the window's HWND presents it, the
	// frame never returning to the CPU; a device that cannot make one, or a frame
	// it refuses, leaves the window on the GDI path. The Direct3D 11 back-end is
	// proven on WARP (the software device) in CI and on no GPU.
	//
	// Honoured today by the macOS (Cocoa), X11, Wayland and Windows back-ends;
	// ignored elsewhere.
	GPU bool
}

// Repainter is an optional [Backend] capability: ask for a repaint from ANY
// goroutine.
//
// This package repaints when something happens — an event, a resize, a
// [scene.HostRoot] invalidation — which covers an interface that only changes
// because the user did something. It does not cover an application whose
// content arrives on its own: a feed reader with a fetch in flight, a log
// viewer, a clock. Such an application draws its first frame and, with the
// window idle, would show it for as long as it runs.
//
// Repaint is safe to call from any goroutine and returns immediately; the
// back-end marshals the work to whatever thread its platform demands. Calling it
// more often than the display refreshes is not an error, just wasted frames.
//
// Implemented by every back-end that has a run loop to wake: X11 (a
// SendEvent to its own window), Wayland, GTK, macOS (Cocoa), Windows (Win32),
// and the browser tab (the next animation frame).
//
// An application whose results arrive on other goroutines posts them to an
// mvvm.Queue whose wake is Repaint, and drains the queue at the start of a
// frame -- in its root container's SetBounds, which every back-end calls before
// drawing. Repaint wakes the loop; the queue is what makes the change safe.
type Repainter interface {
	Repaint()
}

// Numbered is an optional [Backend] capability: the window's system-wide
// identifier.
//
// On macOS that is -[NSWindow windowNumber], which IS the CGWindowID that
// CoreGraphics and ScreenCaptureKit use. It exists so a program can tell a
// CAPTURE about its own window: capturing a display this window sits on
// otherwise feeds the window back into itself -- an overlay filming the screen
// it covers -- and the capture API takes a list of window ids to leave out.
//
// Zero means the back-end has no such number, or has not got one yet.
//
// Implemented today by the macOS (Cocoa) back-end.
type Numbered interface {
	Number() uint32
}

// Scaler is an optional [Backend] capability: how many framebuffer pixels the
// back-end is allocating per logical point.
//
// It is the answer to [Config.RenderScale], which may have been NativeScale --
// "whatever the panel is" -- and so is not something the caller can compute
// from what it passed in. A self-rendering root needs it to tell its own
// renderer what a point is worth: [Backend.Size] reports FRAMEBUFFER pixels, and
// dividing by this gives the logical size the user actually sees.
//
// A back-end that does not implement it renders one pixel per point.
type Scaler interface {
	RenderScale() float64
}

// Placement is an optional [Backend] capability: where the window actually is.
//
// Asking for a display is not the same as getting one. A back-end resolves
// [Config.Screen] against the displays attached at that moment, the platform
// may have its own opinion about where a window may sit, and a desktop that is
// rearranged while an application is starting can move the panel out from under
// the rectangle it was about to be placed at. Bounds is how an application that
// must own a particular display -- an XR headset, a kiosk, a presentation --
// can check rather than assume, and it is how this package's own live tests
// assert placement from metadata instead of from pixels.
//
// The rectangle is in the same global top-left coordinates [Screen] reports, so
// a caller compares it against the Screen it asked for directly. ok is false on
// a back-end that can open a window but cannot say where it went.
//
// Implemented today by the macOS (Cocoa) back-end.
type Placement interface {
	Bounds() (x, y, width, height int, ok bool)
}

// NativeScale asks for a framebuffer at the display's own resolution rather
// than one pixel per logical point. See [Config.RenderScale] for when that is
// the right thing to ask for -- it is a narrower case than it sounds.
const NativeScale = -1.0

// Window is an open X11 window bound to a go-widgets scene. It owns the
// backing RGBA framebuffer, presents it to the server and drives the
// toolkit widget tree from X input events.
type Window struct {
	conn *x11.Conn
	pres *x11.Presenter

	win   uint32
	gc    uint32
	depth uint8

	// MIT-SHM present path (nil when the server lacks the extension or
	// fd-passing): shm is the queried extension, seg the shared segment that
	// mirrors the framebuffer as a ZPixmap image. present falls back to plain
	// PutImage whenever seg is nil.
	shm *x11.Shm
	seg *xproto.Segment

	w, h  int
	buf   []byte // RGBA framebuffer, 4*w*h bytes
	theme *toolkit.Theme

	// gpu is the Config.GPU path: it draws the frame on a Vulkan device and
	// copies it into buf, which is presented as ever. Inert without the option.
	gpu gpupath.Path

	keymap *x11.Keymap

	// fbmu guards the MIT-SHM segment and everything that writes into it.
	//
	// Close may be called from any goroutine and it UNMAPS the segment; a run
	// loop mirroring a damaged rect into that mapping at the same time takes a
	// segmentation fault rather than an error. Uncontended in the ordinary case,
	// since only the run loop paints.
	fbmu sync.Mutex

	// scale is framebuffer pixels per logical point: 1 unless the caller asked
	// for NativeScale and the desktop published an Xft.dpi. X11 events are in
	// pixels already, so nothing but the initial size depends on it.
	scale int

	wmProtocols    uint32
	wmDeleteWindow uint32
	// hideOnClose: WM_DELETE_WINDOW withdraws the window instead of ending Run.
	hideOnClose bool

	// The Repainter capability: the atom our own wakeup ClientMessage carries,
	// and the flag that keeps at most one of them in flight. See repaint_x11.go.
	repaintAtom uint32
	repaint     repaintState

	// netActiveAtom is _NET_ACTIVE_WINDOW, the EWMH request Raise sends; 0 when
	// the server would not intern it. See visibility_x11.go.
	netActiveAtom uint32

	root   toolkit.Widget
	dmg    DamageRenderer // non-nil when root opts into incremental present
	dnd    *dnd.Controller
	closed bool

	// portal is the session-bus connection the desktop appearance is read
	// through, opened on first use. See appearance_x11.go.
	portal portalConn

	// Clipboard state: the atoms (interned on first use), the text we are
	// handing out, and whether we currently own the selection. See
	// clipboard_linux.go.
	clip      clipboardAtoms
	clipText  string
	clipOwned bool

	// originX/originY are the window's position, kept for the accessibility
	// bridge (see the ConfigureNotify branch in events.go).
	originX, originY int
	title            string
}

// newWindow builds a Window over an already-handshaken connection: it
// selects the screen's TrueColor visual, creates and maps the window,
// installs the WM properties and delete-protocol, creates a GC and fetches
// the keyboard mapping. It is transport-agnostic (the connection may be a
// real socket or an in-process pipe), which is what makes the whole
// windowing path testable without an X server.
func newWindow(conn *x11.Conn, cfg Config) (*Window, error) {
	if cfg.Width <= 0 {
		cfg.Width = 640
	}
	if cfg.Height <= 0 {
		cfg.Height = 480
	}
	theme := cfg.Theme
	if theme == nil {
		theme = toolkit.DefaultDark()
	}

	setup := conn.Setup()
	screen := &setup.Screens[0]
	vis := screen.RootVisualType()
	depth := screen.RootDepth
	pres, err := x11.NewPresenter(setup, vis, depth)
	if err != nil {
		return nil, err
	}

	// NativeScale asks for the screen's own resolution rather than one pixel per
	// point. It is opt-in because it changes what Size reports and what a point
	// is worth to the widget tree; a caller that does not ask keeps exactly the
	// window it had. See scale_x11.go.
	scale := 1
	if cfg.RenderScale == NativeScale {
		scale = desktopScale(conn, screen.Root)
	}
	// The widget tree lays out in framebuffer pixels; this is what tells it how
	// many of them a point is worth. See metricscale.go.
	applyMetricScale(cfg.RenderScale, float64(scale))
	pxW, pxH := cfg.Width*scale, cfg.Height*scale

	w := &Window{
		conn:  conn,
		pres:  pres,
		depth: depth,
		scale: scale,
		w:     pxW,
		h:     pxH,
		theme: theme,
		buf:   make([]byte, 4*pxW*pxH),
		// The accessibility bus names the application object; the window title
		// is what the user already knows it by.
		title: cfg.Title,
	}
	w.gpu.Ask(cfg.GPU)
	w.win = conn.NewID()
	w.gc = conn.NewID()

	// The window is created in PIXELS, which at scale 2 is twice the points the
	// caller asked for -- and the same physical size on the panel that reported
	// the scale.
	if err := conn.CreateWindow(w.win, screen.Root, 0, 0,
		uint16(pxW), uint16(pxH),
		screen.BlackPixel, screen.BlackPixel, x11.DefaultEventMask); err != nil {
		return nil, err
	}
	if err := conn.SetWMName(w.win, cfg.Title); err != nil {
		return nil, err
	}
	inst, class := cfg.Instance, cfg.Class
	if inst == "" {
		inst = cfg.Title
	}
	if class == "" {
		class = cfg.Title
	}
	if err := conn.SetWMClass(w.win, inst, class); err != nil {
		return nil, err
	}

	// Register for graceful close via WM_DELETE_WINDOW.
	if w.wmProtocols, err = conn.InternAtom("WM_PROTOCOLS", false); err != nil {
		return nil, err
	}
	if w.wmDeleteWindow, err = conn.InternAtom("WM_DELETE_WINDOW", false); err != nil {
		return nil, err
	}
	if err := conn.SetWMProtocols(w.win, w.wmProtocols, w.wmDeleteWindow); err != nil {
		return nil, err
	}
	// The Repainter capability's own message type. A server that will not intern
	// it is not a reason to refuse the window -- the application simply repaints
	// on input, as it did before the capability existed -- so the error is kept
	// rather than returned, and Repaint answers by doing nothing.
	w.repaintAtom, _ = conn.InternAtom(repaintAtomName, false)
	// The same reasoning for the atom Raise asks the window manager with: a
	// window that cannot be activated through EWMH can still be stacked on top.
	w.netActiveAtom, _ = conn.InternAtom(x11.NetActiveWindowAtom, false)

	if err := conn.CreateGC(w.gc, w.win); err != nil {
		return nil, err
	}
	if err := conn.MapWindow(w.win); err != nil {
		return nil, err
	}
	if w.keymap, err = conn.FetchKeymap(); err != nil {
		return nil, err
	}
	// Best-effort MIT-SHM: a failure to set it up is never fatal — the window
	// simply keeps the plain PutImage path.
	w.setupSHM()
	return w, nil
}

// setupSHM queries MIT-SHM and, when the server supports the 1.2 fd-passing
// path, allocates and attaches a shared segment sized to the framebuffer. Any
// failure leaves seg nil so present() falls back to PutImage.
func (w *Window) setupSHM() {
	shm, err := w.conn.QueryShm()
	if err != nil || shm == nil || !shm.FDCapable {
		return
	}
	w.shm = shm
	w.ensureSegment()
}

// ensureSegment (re)allocates the shared segment to match the current
// framebuffer size, detaching any previous one. On any failure it disables the
// SHM path (seg stays/reverts to nil) rather than erroring.
func (w *Window) ensureSegment() {
	w.fbmu.Lock()
	defer w.fbmu.Unlock()
	if w.shm == nil || w.closed {
		return
	}
	if w.seg != nil {
		_ = w.shm.Detach(w.seg.Seg)
		_ = w.seg.Close()
		w.seg = nil
	}
	size := w.pres.SegmentSize(w.w, w.h)
	seg, err := xproto.NewSegment(w.conn.NewID(), size)
	if err != nil {
		w.shm = nil // give up on SHM for this window
		return
	}
	if err := w.shm.AttachFd(seg.Seg, seg.FD, false); err != nil {
		_ = seg.Close()
		w.shm = nil
		return
	}
	w.seg = seg
}

// Size returns the current client size in pixels.
func (w *Window) Size() (int, int) { return w.w, w.h }

// GPU reports whether frames are being drawn on the GPU ([Config.GPU]).
func (w *Window) GPU() bool { return w.gpu.Active() }

// GPUError is why a window that asked for the GPU is not using it: nil when it
// is, or when it never asked. The GPU path starts when Run does.
func (w *Window) GPUError() error { return w.gpu.Err() }

// Close closes the window's connection to the server.
//
// Safe from any goroutine: the shared segment is detached under fbmu, so a run
// loop mirroring pixels into it finishes its frame first and finds the window
// closed on the next one.
func (w *Window) Close() error {
	w.gpu.Close() // waits for a frame the run loop is drawing
	w.fbmu.Lock()
	if w.closed {
		w.fbmu.Unlock()
		return nil
	}
	w.closed = true
	if w.seg != nil {
		_ = w.shm.Detach(w.seg.Seg)
		_ = w.seg.Close()
		w.seg = nil
	}
	w.fbmu.Unlock()
	w.portal.close()
	return w.conn.Close()
}

// draw repaints the whole framebuffer: background fill then the root widget
// laid out to fill the client area.
func (w *Window) draw() {
	if w.gpu.Render(w.buf, w.w, w.h, w.root, w.theme) {
		return
	}
	p := painter.NewPixelPainter(w.buf, w.w, w.h)
	full := toolkit.Rect{X: 0, Y: 0, W: w.w, H: w.h}
	p.FillRect(full, w.theme.Background)
	if w.root != nil {
		w.root.SetBounds(full)
		w.root.Draw(p, w.theme)
	}
}

// drawIncremental lays the root out to the full client area and repaints ONLY
// the damage the root reports, returning the repainted rectangles for the
// caller to present. It is used exclusively when the root opts into incremental
// present (w.dmg != nil). The framebuffer persists across frames, so the pixels
// outside the damage are already correct from the previous frame.
func (w *Window) drawIncremental() []toolkit.Rect {
	p := painter.NewPixelPainter(w.buf, w.w, w.h)
	w.root.SetBounds(toolkit.Rect{X: 0, Y: 0, W: w.w, H: w.h})
	return w.dmg.RenderDamaged(p, w.theme)
}

// present blits the whole framebuffer to the server.
func (w *Window) present() error {
	return w.presentRect(0, 0, w.w, w.h)
}

// presentRect blits only the given rectangle of the framebuffer — the
// damage-region path: Expose events, and the rectangles a root reports through
// window.DamageRenderer (RenderDamaged), which drawIncremental feeds into it.
// A root that does not implement DamageRenderer is presented whole-surface.
func (w *Window) presentRect(x, y, rw, rh int) error {
	if x < 0 {
		rw += x
		x = 0
	}
	if y < 0 {
		rh += y
		y = 0
	}
	if x+rw > w.w {
		rw = w.w - x
	}
	if y+rh > w.h {
		rh = w.h - y
	}
	if rw <= 0 || rh <= 0 {
		return nil
	}
	w.fbmu.Lock()
	defer w.fbmu.Unlock()
	if w.closed {
		return nil // the segment is gone; so is the window
	}
	if w.seg != nil {
		// SHM path: mirror the damaged rect into the shared segment, then blit
		// it from shared memory with one tiny request (no pixels on the wire).
		if err := w.pres.EncodeRectInto(w.seg.Data, w.w, w.buf, w.w*4, x, y, rw, rh); err != nil {
			return err
		}
		return w.shm.PutImage(w.pres, w.win, w.gc, w.seg.Seg, 0, w.w, w.h, x, y, rw, rh, x, y)
	}
	return w.conn.PutImage(w.pres, w.win, w.gc, w.buf, w.w*4, x, y, rw, rh, x, y)
}

// resize grows/shrinks the framebuffer to the new client size.
func (w *Window) resize(nw, nh int) {
	if nw <= 0 || nh <= 0 || (nw == w.w && nh == w.h) {
		return
	}
	w.w, w.h = nw, nh
	w.buf = make([]byte, 4*nw*nh)
	w.gpu.Resize(nw, nh)
	// Grow the shared segment to match, if the SHM path is active.
	w.ensureSegment()
}

// Run binds root to the window, performs the initial layout+draw+present,
// then dispatches server events into the toolkit until the window is
// closed (WM_DELETE_WINDOW) or the connection ends. It is the real-window
// analogue of the wasm compositor host loop.
func (w *Window) Run(root toolkit.Widget) error {
	w.root = root
	w.dmg, _ = root.(DamageRenderer)
	if w.dnd == nil {
		w.dnd = dnd.New()
	}
	w.dnd.Bind(root)
	// Initial frame: paint the whole framebuffer, then present the full surface
	// for the window's first map. When the root is incremental, draw through it
	// so its full-surface seed damage is consumed here — the first interaction
	// is then already a purely incremental frame.
	//
	// A window that asked for the GPU takes it over here, once the root is
	// known; it then redraws whole frames (the damage that saves work is the
	// CPU's, and the CPU is not drawing).
	w.gpu.Start(w.w, w.h)
	if w.dmg != nil && !w.gpu.Active() {
		w.drawIncremental()
	} else {
		w.draw()
	}
	if err := w.present(); err != nil {
		return err
	}
	for {
		xe, err := w.conn.NextEvent()
		if err != nil {
			return err
		}
		// Selection events are the clipboard talking, not the user: another
		// application asking for the text we copied, or telling us it has been
		// replaced. They never reach the widget tree.
		if w.handleSelectionEvent(xe) {
			continue
		}
		out := w.mapEvent(xe)
		if out.quit {
			return nil
		}
		if out.resize {
			w.resize(out.rw, out.rh)
		}
		for _, ev := range out.events {
			if w.root != nil {
				for _, dev := range w.dnd.Process(ev) {
					w.root.OnEvent(dev)
				}
			}
		}
		if out.repaint || out.resize || len(out.events) > 0 {
			if err := w.paintFrame(out.resize, out.expose); err != nil {
				return err
			}
		}
	}
}

// paintFrame renders and presents one frame. With a plain root it repaints and
// blits the whole surface. With an incremental root it presents only the damaged
// rectangles — except after a resize (the framebuffer was reallocated, so the
// root reports whole-surface damage, which drawIncremental repaints, then the
// full surface is blitted) or an Expose (the framebuffer is intact, so the whole
// surface is re-blitted with no redraw).
func (w *Window) paintFrame(resize, expose bool) error {
	// The frame about to be shown and the tree a screen reader reads are
	// refreshed from the same place, so the description never lags the pixels.
	// The window knows its own position, so extents are reported in real screen
	// coordinates. Shared with the Wayland back-end — see refreshA11y.
	refreshA11y(w.root, w.title, w.originX, w.originY)
	// A whole frame when the GPU draws, and for the first one after it stopped:
	// the framebuffer was not kept up to date meanwhile, so no damage list can
	// be trusted to cover it.
	if w.dmg == nil || w.gpu.Active() || w.gpu.TakeDropped() {
		w.draw()
		return w.present()
	}
	if expose {
		return w.present() // contents intact; re-blit whole surface
	}
	rects := w.drawIncremental()
	if resize {
		return w.present() // reallocated framebuffer: blit the whole surface
	}
	for _, r := range rects {
		if err := w.presentRect(r.X, r.Y, r.W, r.H); err != nil {
			return err
		}
	}
	return nil
}

// String identifies the window for debugging.
func (w *Window) String() string {
	return fmt.Sprintf("window(%dx%d id=%#x)", w.w, w.h, w.win)
}
