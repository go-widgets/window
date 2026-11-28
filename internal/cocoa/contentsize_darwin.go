// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build darwin

package cocoa

import (
	"fmt"

	objc "github.com/go-macos/objc"
)

// SetContentSize: the window.ContentSizer capability on AppKit.
//
// Like Show and Hide it is performed on the main thread, because AppKit may be
// touched nowhere else and the caller is typically a handler's frame on a
// goroutine of its own. The size travels in an atomic word (wantSize) and the
// selector carries nothing, so a burst of requests collapses to the last one.

var (
	selSetContentSizeNow = objc.RegisterName("goWidgetsSetContentSizeNow")
	selSetContentSize    = objc.RegisterName("setContentSize:")
)

// packSize packs a content size in logical points, both positive, into one word;
// zero is reserved for "nothing pending".
func packSize(w, h int) uint64 { return uint64(uint32(w))<<32 | uint64(uint32(h)) }

// unpackSize is packSize's inverse.
func unpackSize(v uint64) (w, h int) { return int(uint32(v >> 32)), int(uint32(v)) }

// anchoredTopLeft is where the window's top-left corner must be put back after
// its content changed size: AppKit measures a frame from its BOTTOM-left, so a
// window that grows or shrinks would otherwise slide its title bar up or down
// the screen instead of keeping it where the person put it. old is the frame
// before the change.
func anchoredTopLeft(old nsRect) nsPoint {
	return nsPoint{X: old.Origin.X, Y: old.Origin.Y + old.Size.H}
}

// SetContentSize resizes the window's content to width by height LOGICAL points,
// keeping the window's top-left corner where it is. A size that is not positive
// is refused; a closed window answers ErrClosed.
func (w *Window) SetContentSize(width, height int) error {
	if width <= 0 || height <= 0 || width > 1<<30 || height > 1<<30 {
		return fmt.Errorf("cocoa: content size %dx%d is not a size", width, height)
	}
	if w == nil || w.view == 0 || w.gone.Load() {
		return ErrClosed
	}
	w.wantSize.Store(packSize(width, height))
	w.view.Send(selPerformOnMain, selSetContentSizeNow, objc.ID(0), false)
	return nil
}

// takeSize decides whether there is something to apply: a pending size (v is not
// the reserved zero) and a native window to apply it to.
func takeSize(v uint64, win objc.ID) (w, h int, ok bool) {
	if v == 0 || win == 0 {
		return 0, 0, false
	}
	w, h = unpackSize(v)
	return w, h, true
}

// applySize is the main-thread half: it takes the pending size and resizes.
// setContentSize: delivers -windowDidResize:, which tells the handler.
func (w *Window) applySize() {
	cw, ch, ok := takeSize(w.wantSize.Swap(0), w.win)
	if !ok {
		return
	}
	resizeKeepingTop(w.win, cw, ch)
}

// resizeKeepingTop is the AppKit half, a variable so a test can see whether
// applySize reached it.
var resizeKeepingTop = func(win objc.ID, cw, ch int) {
	old := objc.Send[nsRect](win, selFrame)
	win.Send(selSetContentSize, nsSize{W: float64(cw), H: float64(ch)})
	win.Send(selSetFrameTopLeftPoint, anchoredTopLeft(old))
}

func viewSetContentSizeNow(self objc.ID, _ objc.SEL) {
	if w := target(self); w != nil {
		w.applySize()
	}
}
