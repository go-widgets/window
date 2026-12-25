// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

import (
	"context"
	"sync"
	"time"
)

// portalReading is what one read of the portal brought back.
type portalReading struct {
	ap Appearance
	// scheme and accent say the portal replied for that setting; ap says
	// nothing about one it did not reply for.
	scheme, accent bool
	// at is when the read finished and took how long it lasted; gaveUp says
	// it ran out of time.
	at     time.Time
	took   time.Duration
	gaveUp bool
}

// portalConn is where the desktop appearance reading is kept between polls.
//
// It holds the bus as an untyped value and lives in an untagged file on
// purpose: the X11 Window is compiled on every target, including js/wasm, where
// the D-Bus package it would otherwise name does not exist. The typed use is in
// appearance_portal.go, which is built everywhere a session bus can exist.
type portalConn struct {
	// bus, tried, triedAt and oldRead belong to the read in flight, of which
	// there is one at most; mu guards the rest.
	bus any
	// tried says a connection was attempted too recently, at triedAt, for
	// another one.
	tried   bool
	triedAt time.Time
	// oldRead says this connection's portal has no ReadOne.
	oldRead bool
	// run starts a connection's signal loop; nil starts a goroutine.
	run func(loop func())

	mu     sync.Mutex
	cached Appearance
	at     time.Time
	// pending delivers the read in flight, nil when there is none.
	pending chan portalReading
	// slow says the portal last took longer than a caller waits: no caller
	// waits for it again until it is that quick.
	slow bool
	// again says the settings changed while a read was in flight.
	again bool
	// signalled is when a signal last caused a read, and held says another
	// signal waits for appearanceSignalEvery to have passed since.
	signalled time.Time
	held      bool
	// now and after are time.Now and time.AfterFunc when nil.
	now   func() time.Time
	after func(time.Duration, func())
	// life ends with the window: it bounds the reads and the connection.
	life   context.Context
	stop   context.CancelFunc
	closed bool
}

// close ends the connection to the portal and the read in flight, for good.
func (p *portalConn) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed, p.pending = true, nil
	if p.stop != nil {
		p.stop()
	}
}

// The AppearanceReader capability for both Linux back-ends, forwarded to the
// shared portal client. The wrappers are here, untagged, so that the two windows
// answer identically on every target: the desktop's look does not depend on
// which display server is carrying the pixels.

// Appearance reports the desktop's colour scheme and accent colour. Implements
// the AppearanceReader capability.
func (w *Window) Appearance() Appearance { return w.portal.appearance() }

// SystemFontTTF reports that there is no font file to hand over. Implements the
// AppearanceReader capability.
func (w *Window) SystemFontTTF() ([]byte, error) { return nil, errNoSystemFont }

// Appearance reports the desktop's colour scheme and accent colour. Implements
// the AppearanceReader capability.
func (w *wlWindow) Appearance() Appearance { return w.portal.appearance() }

// SystemFontTTF reports that there is no font file to hand over. Implements the
// AppearanceReader capability.
func (w *wlWindow) SystemFontTTF() ([]byte, error) { return nil, errNoSystemFont }
