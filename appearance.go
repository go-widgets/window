// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

import "image/color"

// Appearance is the host UI's look: what the user has told their system they
// want everything to look like.
//
// A go-widgets app picks its own theme, which is right for an app with a
// designed identity and wrong for one that should feel native. An app that
// wants to belong on the desktop it is running on needs to know that the user
// chose dark mode and picked purple as their accent, and no amount of theming
// inside the toolkit can discover that: it is a platform fact.
type Appearance struct {
	// Dark is the effective dark/light mode. It is meaningful only when Unknown
	// is false, and false when Unknown is set.
	Dark bool
	// Unknown says the system expressed no light/dark preference, or could not
	// be asked: an application should keep its own theme rather than read the
	// false Dark as light. The zero value means the mode is known, which is
	// what macOS and Windows report. It does not concern the accent colour.
	Unknown bool
	// Accent is the user's accent colour, meaningful only when HasAccent is
	// set. A system too old to have the notion, or one where the user made no
	// choice, reports HasAccent false rather than a made-up colour.
	Accent    color.RGBA
	HasAccent bool
}

// AppearanceReader is an optional [Backend] capability: reading the host look.
//
// Appearance is cheap enough to poll, so an app can simply ask and act when the
// answer differs. That keeps the seam a plain question instead of a callback
// with a lifetime. It never waits long for the desktop: see the README for a
// portal that does not answer.
//
// Where to ask depends on who draws. The web back-ends and Android redraw the
// whole window on a switch, a retained scene.HostRoot included, so asking in a
// widget's Draw is enough there. X11, Wayland and GTK4 are not told of a switch and draw no
// frame for it: an idle app asks on a timer, then invalidates and repaints.
//
// SystemFontTTF is separate precisely because it is NOT cheap: the macOS system
// face is tens of megabytes on disk, so it is asked for once at startup, not on
// every poll. It returns the raw sfnt bytes, ready for
// toolkit.NewTrueTypeFont, and an error when the platform has no such file to
// offer.
//
// Implemented by macOS (Cocoa), Windows (the registry's personalisation keys),
// the X11, Wayland and GTK4 back-ends, which read the same XDG desktop portal
// (the desktop look is not a property of the display server carrying the
// pixels), both web back-ends, and the Android host: a browser tab follows the
// prefers-color-scheme media query, a wasmdesk/wasmbox client follows what the
// compositor tells it, an Android application what its host announces. The web
// back-ends and Android have no accent colour and no system font. Secondary
// windows (Child) do not implement it: the look is a property of the session, so
// ask the window that opened them.
type AppearanceReader interface {
	Appearance() Appearance
	SystemFontTTF() ([]byte, error)
}
