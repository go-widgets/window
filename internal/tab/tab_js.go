// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build js && wasm

package tab

import (
	"fmt"
	"sync"
	"sync/atomic"
	"syscall/js"

	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/webcanvas"
)

// Backend draws into the <canvas> whose id it was opened with.
type Backend struct {
	canvas string
	w, h   int
	theme  *toolkit.Theme
	tree   atomic.Pointer[Tree]
	// scheme is kept by the media query listener; stop removes it, once.
	scheme    atomic.Pointer[scheme]
	stop      func()
	closeOnce sync.Once
}

// Open checks that the page has the canvas, and returns a Backend for it.
func Open(canvas string, w, h int, theme *toolkit.Theme) (*Backend, error) {
	if canvas == "" {
		canvas = "screen"
	}
	el := js.Global().Get("document").Call("getElementById", canvas)
	if el.IsNull() || el.IsUndefined() {
		return nil, fmt.Errorf("window: no <canvas id=%q> in the page", canvas)
	}
	if w <= 0 {
		w = 640
	}
	if h <= 0 {
		h = 480
	}
	b := &Backend{canvas: canvas, w: w, h: h, theme: theme}
	// An idle tab draws nothing: a change of colour scheme draws it again.
	b.stop = watchScheme(func(s scheme) { b.scheme.Store(&s) }, b.refresh)
	return b, nil
}

// refresh redraws the whole tree; before Run the first frame will.
func (b *Backend) refresh() {
	if t := b.tree.Load(); t != nil {
		t.Refresh()
	}
}

// ColorScheme reports whether the page prefers dark, and whether it is known.
func (b *Backend) ColorScheme() (dark, known bool) {
	if s := b.scheme.Load(); s != nil {
		return s.dark, s.known
	}
	return false, false
}

// Run drives root until the page goes away.
func (b *Backend) Run(root toolkit.Widget) error {
	t := NewTree(root, b.w, b.h, b.theme)
	b.tree.Store(t)
	webcanvas.Run(b.canvas, t)
	return nil
}

// Repaint asks for a frame from any goroutine (window.Repainter): the next
// animation frame redraws the tree. Before Run it does nothing.
func (b *Backend) Repaint() {
	if t := b.tree.Load(); t != nil {
		t.Repaint()
	}
}

// Close stops following the colour scheme. The canvas stays: a tab ends when
// the page does.
func (b *Backend) Close() error {
	b.closeOnce.Do(b.stop)
	return nil
}

// Size is the surface in pixels.
func (b *Backend) Size() (int, int) { return b.w, b.h }

func (b *Backend) String() string { return "browser tab (canvas #" + b.canvas + ")" }
