// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build !js

package window

import (
	"context"
	"errors"
	"image/color"
	"time"

	"github.com/godbus/dbus/v5"
)

// The Linux half of the AppearanceReader capability, shared by both back-ends.
//
// There is nothing to ask X11 or Wayland itself. Dark mode and an accent colour
// are desktop-environment settings, not display-server ones, and neither
// protocol has an opinion about either. The answer lives behind the XDG desktop
// portal, on the session bus, which is also what a sandboxed application can
// reach — so this works the same inside a Flatpak as outside one, and the same
// under sway as under X11. That is why the reading is a method on the portal
// state rather than on a window: the two back-ends share it exactly, and
// duplicating it would be duplicating a D-Bus client for no reason.
//
// A desktop with no portal (a bare window manager, a minimal container) is not
// a broken desktop. It reports no preference, and an application that asked
// should keep its own theme rather than assume light.

const (
	portalService   = "org.freedesktop.portal.Desktop"
	portalPath      = "/org/freedesktop/portal/desktop"
	portalSettings  = "org.freedesktop.portal.Settings"
	appearanceNS    = "org.freedesktop.appearance"
	keyColorScheme  = "color-scheme"
	keyAccentColour = "accent-color"

	errUnknownMethod = "org.freedesktop.DBus.Error.UnknownMethod"
)

// appearanceCacheFor is how long a reading is reused.
//
// The macOS side is a handful of in-process message sends and is documented as
// cheap enough to poll every frame. This is a D-Bus round trip to another
// process: doing that sixty times a second to learn something a user changes
// once an hour would be absurd. Half a second is far below what anyone notices
// when they flip their desktop to dark, and three orders of magnitude above
// what it costs.
const appearanceCacheFor = 500 * time.Millisecond

// Appearance is read from a UI thread, and the portal is another process that
// may be slow or never answer. So the read runs beside the caller: the caller
// waits appearanceWait for it at most, and not at all once the portal is found
// slower than that, a reading then showing one poll later; the read itself
// gives up after appearanceGiveUp, and a later poll starts another.
var (
	appearanceWait   = 200 * time.Millisecond
	appearanceGiveUp = 2 * time.Second

	connectSessionBus = dbus.SessionBus
)

// appearance reads the desktop's colour scheme and accent colour, cached. A
// setting the portal does not reply for keeps what was last read, or is Unknown
// (no accent) without one.
func (p *portalConn) appearance() Appearance {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil {
		if !p.at.IsZero() && time.Since(p.at) < appearanceCacheFor {
			return p.cached
		}
		p.pending = p.start()
	}
	select {
	case r := <-p.pending:
		return p.settle(r)
	default:
	}
	if !p.slow {
		select {
		case r := <-p.pending:
			return p.settle(r)
		case <-time.After(appearanceWait):
			p.slow = true
		}
	}
	if p.at.IsZero() {
		return Appearance{Unknown: true}
	}
	return p.cached
}

// start reads the portal on its own goroutine. Connecting is inside: a bus that
// does not answer the handshake holds that goroutine, not the caller.
func (p *portalConn) start() chan portalReading {
	done := make(chan portalReading, 1)
	giveUp := appearanceGiveUp
	go func() {
		began := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), giveUp)
		defer cancel()
		r := p.read(ctx)
		r.at, r.gaveUp = time.Now(), ctx.Err() != nil
		r.took = r.at.Sub(began)
		done <- r
	}()
	return done
}

// settle takes in a finished read.
func (p *portalConn) settle(r portalReading) Appearance {
	p.pending, p.slow = nil, r.gaveUp || r.took >= appearanceWait
	if p.at.IsZero() {
		p.cached = Appearance{Unknown: true}
	}
	if r.scheme {
		p.cached.Dark, p.cached.Unknown = r.ap.Dark, r.ap.Unknown
	}
	if r.accent {
		p.cached.Accent, p.cached.HasAccent = r.ap.Accent, r.ap.HasAccent
	}
	p.at = r.at
	return p.cached
}

func (p *portalConn) read(ctx context.Context) portalReading {
	obj, ok := p.object()
	if !ok {
		return portalReading{}
	}
	return appearanceFrom(ctx, obj)
}

// appearanceFrom is the reading itself, separated from the connecting so it can
// be exercised against a portal that is not a desktop.
func appearanceFrom(ctx context.Context, obj dbus.BusObject) portalReading {
	r := portalReading{ap: Appearance{Unknown: true}}
	// color-scheme: 0 no preference, 1 prefer dark, 2 prefer light. Anything
	// else is a newer spec than this code, and "no preference" is the honest
	// reading of a value we do not understand.
	v, ok := portalRead(ctx, obj, appearanceNS, keyColorScheme)
	if r.scheme = ok; ok {
		if n, ok := v.Value().(uint32); ok && (n == 1 || n == 2) {
			r.ap.Dark, r.ap.Unknown = n == 1, false
		}
	}
	v, ok = portalRead(ctx, obj, appearanceNS, keyAccentColour)
	if r.accent = ok; ok {
		r.ap.Accent, r.ap.HasAccent = accentColour(v.Value())
	}
	return r
}

// accentColour is the accent-color setting: three doubles in 0..1. The portal's
// specification makes anything out of that range an unset accent.
func accentColour(value any) (color.RGBA, bool) {
	rgb, ok := value.([]interface{})
	if !ok || len(rgb) != 3 {
		return color.RGBA{}, false
	}
	var c [3]uint8
	for i, component := range rgb {
		// The comparison is written so that a NaN fails it.
		f, ok := component.(float64)
		if !ok || !(f >= 0 && f <= 1) {
			return color.RGBA{}, false
		}
		c[i] = unitByte(f)
	}
	return color.RGBA{R: c[0], G: c[1], B: c[2], A: 255}, true
}

// objectBus is what is asked of the session bus: *dbus.Conn.
type objectBus interface {
	Object(dest string, path dbus.ObjectPath) dbus.BusObject
}

// object returns the portal, connecting once. A failure is remembered: a desktop
// without a portal will not grow one while the window is open, and retrying
// every poll would spend a connection attempt per frame proving it.
func (p *portalConn) object() (dbus.BusObject, bool) {
	bus, _ := p.bus.(objectBus)
	if bus == nil {
		if p.tried {
			return nil, false
		}
		p.tried = true
		conn, err := connectSessionBus()
		if err != nil {
			return nil, false
		}
		bus, p.bus = conn, conn
	}
	return bus.Object(portalService, dbus.ObjectPath(portalPath)), true
}

// portalRead reads one setting with Settings.ReadOne, or with the deprecated
// Read on a portal too old to have it. Read wraps the setting's variant in the
// method's one, so that unwrapping only once yields a dbus.Variant where a value
// was expected; ReadOne does not.
func portalRead(ctx context.Context, obj dbus.BusObject, ns, key string) (dbus.Variant, bool) {
	var outer dbus.Variant
	err := obj.CallWithContext(ctx, portalSettings+".ReadOne", 0, ns, key).Store(&outer)
	var refused dbus.Error
	if errors.As(err, &refused) && refused.Name == errUnknownMethod {
		err = obj.CallWithContext(ctx, portalSettings+".Read", 0, ns, key).Store(&outer)
	}
	if err != nil {
		return dbus.Variant{}, false
	}
	if inner, ok := outer.Value().(dbus.Variant); ok {
		return inner, true
	}
	return outer, true
}

// unitByte maps a colour component, already known to be in 0..1, to 0..255.
func unitByte(v float64) uint8 { return uint8(v*255 + 0.5) }

// errNoSystemFont is what SystemFontTTF returns here, and the wording is the
// point: this is not a missing feature, it is a difference in what the
// platforms offer.
//
// macOS has one system face at a known path, so it can be read and used. A
// Linux desktop instead names a family ("Cantarell 11") and leaves finding it
// to fontconfig, which is a font library's job and not a window's. Returning an
// error says so; returning some arbitrary file found on disk would be worse
// than saying nothing.
var errNoSystemFont = errors.New("window: Linux desktops name a font rather than providing one; resolve it with a font library")
