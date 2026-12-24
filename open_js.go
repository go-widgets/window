// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build js && wasm

package window

import (
	"syscall/js"

	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/window/internal/tab"
	"github.com/go-widgets/window/internal/wasmbox"
)

// Open returns the wasmbox client backend: on js/wasm the environment IS the
// wasmdesk/wasmbox browser compositor, so there is no X11 server or Wayland
// socket to dial — instead a go-widgets app runs as an external client of the
// compositor, painting into a SharedArrayBuffer surface and speaking wasmbox's
// client protocol over its per-client MessagePort (see internal/wasmbox). This
// makes ONE go-widgets application run unchanged natively (X11/Wayland via
// open_linux.go) AND inside wasmdesk (here): Open picks the backend, Run drives
// the same widget tree.
//
// Dial blocks until the compositor grants the surface (hello → welcome); the Go
// runtime yields to the JS event loop while it waits, so the port handoff and
// welcome callbacks fire. cfg.Width/Height default to 640×480 and cfg.Theme to
// toolkit.DefaultDark, matching the native backends.
func Open(cfg Config) (Backend, error) {
	if err := refuseHideOnClose(cfg, "wasm"); err != nil {
		return nil, err
	}
	theme := cfg.Theme
	if theme == nil {
		theme = toolkit.DefaultDark()
	}
	// A wasmdesk/wasmbox worker installs this hook before the client runs; an
	// ordinary page has a document and no hook, and gets a <canvas> instead.
	if !js.Global().Get("__gowidgetsInstall").Truthy() && js.Global().Get("document").Truthy() {
		b, err := tab.Open(cfg.Canvas, cfg.Width, cfg.Height, theme)
		if err != nil {
			return nil, err
		}
		return tabBackend{b}, nil
	}
	c, err := wasmbox.Dial(cfg.Title, cfg.Width, cfg.Height, theme)
	if err != nil {
		return nil, err
	}
	return wasmboxBackend{c}, nil
}

// The browser tab wakes its loop like every other back-end, and both web
// back-ends report the colour scheme.
var (
	_ Repainter        = tabBackend{}
	_ AppearanceReader = tabBackend{}
	_ AppearanceReader = wasmboxBackend{}
)

// tabBackend and wasmboxBackend add this package's vocabulary to the web
// back-ends, which live in internal packages this one imports.
type (
	tabBackend     struct{ *tab.Backend }
	wasmboxBackend struct{ *wasmbox.Client }
)

// Appearance implements [AppearanceReader] from prefers-color-scheme.
func (b tabBackend) Appearance() Appearance { return webAppearance(b.ColorScheme()) }

// SystemFontTTF implements [AppearanceReader]: a page has no font file to hand
// over.
func (b tabBackend) SystemFontTTF() ([]byte, error) { return nil, errNoSystemFont }

// Appearance implements [AppearanceReader] from what the compositor last said.
func (b wasmboxBackend) Appearance() Appearance { return webAppearance(b.ColorScheme()) }

// SystemFontTTF implements [AppearanceReader]: a compositor client has no font
// file to hand over.
func (b wasmboxBackend) SystemFontTTF() ([]byte, error) { return nil, errNoSystemFont }
