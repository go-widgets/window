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

	signalSettingChanged = "SettingChanged"

	errUnknownMethod = "org.freedesktop.DBus.Error.UnknownMethod"
	errNotFound      = "org.freedesktop.portal.Error.NotFound"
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

// appearanceSignalEvery is the least time between two reads that signals cause:
// a session peer sending them in a flood costs no more than polling does.
const appearanceSignalEvery = 500 * time.Millisecond

// Appearance is read from a UI thread, and the portal is another process that
// may be slow or never answer. So the read runs beside the caller: the caller
// waits appearanceWait for it at most, and not at all once the portal is found
// slower than that, a reading then showing at the first poll after it is in;
// the read itself gives up after appearanceGiveUp, and a later poll starts
// another. A session bus that is missing or lost is dialled again at most once
// per appearanceRedial.
var (
	appearanceWait   = 200 * time.Millisecond
	appearanceGiveUp = 2 * time.Second
	appearanceRedial = 10 * time.Second

	connectSessionBus = dialSessionBus
)

// portalBus is what is asked of the session bus: *dbus.Conn.
type portalBus interface {
	Object(dest string, path dbus.ObjectPath) dbus.BusObject
	Connected() bool
	Close() error
	Signal(ch chan<- *dbus.Signal)
	AddMatchSignalContext(ctx context.Context, options ...dbus.MatchOption) error
	Context() context.Context
}

// dialSessionBus makes a connection of the window's own, closed when life ends:
// the one godbus shares cannot be closed with a window. The handshake has
// appearanceGiveUp to finish.
func dialSessionBus(life context.Context) (portalBus, error) {
	ctx, cancel := context.WithCancel(life)
	bound := time.AfterFunc(appearanceGiveUp, cancel)
	conn, err := handshake(ctx)
	bound.Stop()
	if err != nil {
		cancel()
		return nil, err
	}
	return conn, nil
}

// handshake is dbus.ConnectSessionBus without its autolaunch: with no bus
// address and no socket in the runtime directory it fails, where godbus would
// run dbus-launch, with no context, at every redial.
func handshake(ctx context.Context) (*dbus.Conn, error) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup(dbus.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// appearance reads the desktop's colour scheme and accent colour, cached. A
// setting the portal says it does not have is unset; one it fails to reply for
// keeps what was last read, or is Unknown (no accent) without one.
func (p *portalConn) appearance() Appearance {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		if p.at.IsZero() {
			return Appearance{Unknown: true}
		}
		return p.cached
	}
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
	if p.life == nil {
		p.life, p.stop = context.WithCancel(context.Background())
	}
	life := p.life
	go func() {
		began := time.Now()
		ctx, cancel := context.WithTimeout(life, giveUp)
		defer cancel()
		r := p.read(life, ctx)
		r.at, r.gaveUp = time.Now(), ctx.Err() != nil
		r.took = r.at.Sub(began)
		done <- r
		// A change signalled during this read is read now, not once a poll
		// has collected this one.
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.again && p.pending == done {
			p.settle(<-done)
		}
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
	if p.again {
		p.signalled = p.clock()
		p.again, p.pending = false, p.start()
	}
	return p.cached
}

// watch reads the settings again as soon as the portal says one has changed, so
// that the answer is there for the next poll.
func (p *portalConn) watch(life context.Context, bus portalBus) {
	signals := make(chan *dbus.Signal, 8)
	bus.Signal(signals)
	// godbus closes the channel when the connection closes, unless it closed
	// before the channel was registered, so the context ends the loop too.
	gone := bus.Context().Done()
	run := p.run
	if run == nil {
		run = func(loop func()) { go loop() }
	}
	run(func() {
		for {
			s, ok := p.listen(signals, gone)
			if !ok {
				return
			}
			p.changed(s)
		}
	})
	// A refusal leaves the changes to the polls.
	ctx, cancel := context.WithTimeout(life, appearanceGiveUp)
	defer cancel()
	_ = bus.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(portalService),
		dbus.WithMatchObjectPath(dbus.ObjectPath(portalPath)),
		dbus.WithMatchInterface(portalSettings),
		dbus.WithMatchMember(signalSettingChanged),
		dbus.WithMatchArg(0, appearanceNS))
}

// listen waits for a signal. ok is false once none is to come: the channel or
// the connection is closed.
func (p *portalConn) listen(signals <-chan *dbus.Signal, gone <-chan struct{}) (*dbus.Signal, bool) {
	select {
	case s, ok := <-signals:
		if !ok {
			return nil, false
		}
		return s, true
	case <-gone:
		return nil, false
	}
}

// hold says it is too soon after the last read a signal caused to start one,
// and sees that s is taken in again when it no longer is: the last change of a
// burst is read. p.mu is held.
func (p *portalConn) hold(s *dbus.Signal) bool {
	wait := p.signalled.Add(appearanceSignalEvery).Sub(p.clock())
	if wait <= 0 {
		p.signalled = p.clock()
		return false
	}
	if !p.held {
		p.held = true
		after := p.after
		if after == nil {
			after = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
		}
		after(wait, func() {
			p.mu.Lock()
			p.held = false
			p.mu.Unlock()
			p.changed(s)
		})
	}
	return true
}

func (p *portalConn) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// changed starts a read for a change of an appearance setting. The value the
// signal carries is not used: the read is what says it. The sender is the bus
// daemon's to check (s.Sender is a unique name, not portalService); a signal
// addressed to this connection skips the match rule, so the rest is checked
// here.
func (p *portalConn) changed(s *dbus.Signal) {
	if s == nil {
		return
	}
	if s.Path != dbus.ObjectPath(portalPath) || s.Name != portalSettings+"."+signalSettingChanged ||
		len(s.Body) == 0 || s.Body[0] != appearanceNS {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.hold(s) {
		return
	}
	if p.pending == nil {
		p.pending = p.start()
		return
	}
	select {
	case <-p.pending:
		// Read before the change, and not collected yet.
		p.pending = p.start()
	default:
		p.again = true
	}
}

func (p *portalConn) read(life, ctx context.Context) portalReading {
	obj, ok := p.object(life)
	if !ok {
		return portalReading{}
	}
	return appearanceFrom(ctx, obj, &p.oldRead)
}

// appearanceFrom is the reading itself, separated from the connecting so it can
// be exercised against a portal that is not a desktop.
func appearanceFrom(ctx context.Context, obj dbus.BusObject, oldRead *bool) portalReading {
	r := portalReading{ap: Appearance{Unknown: true}}
	// color-scheme: 0 no preference, 1 prefer dark, 2 prefer light. Anything
	// else is a newer spec than this code, and "no preference" is the honest
	// reading of a value we do not understand.
	v, ok := portalRead(ctx, obj, appearanceNS, keyColorScheme, oldRead)
	if r.scheme = ok; ok {
		if n, ok := v.Value().(uint32); ok && (n == 1 || n == 2) {
			r.ap.Dark, r.ap.Unknown = n == 1, false
		}
	}
	v, ok = portalRead(ctx, obj, appearanceNS, keyAccentColour, oldRead)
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

// object returns the portal, connecting if there is no live connection. A
// failed or lost one is dialled again, but not before appearanceRedial: a
// desktop without a bus must not spend a connection attempt per poll proving it.
func (p *portalConn) object(life context.Context) (dbus.BusObject, bool) {
	bus, _ := p.bus.(portalBus)
	if bus != nil && !bus.Connected() {
		_ = bus.Close()
		bus, p.bus = nil, nil
	}
	if bus == nil {
		if p.tried && time.Since(p.triedAt) >= appearanceRedial {
			p.tried = false
		}
		if p.tried {
			return nil, false
		}
		p.tried, p.triedAt = true, time.Now()
		conn, err := connectSessionBus(life)
		if err != nil {
			return nil, false
		}
		bus, p.bus = conn, conn
		p.oldRead = false
		p.watch(life, conn)
	}
	return bus.Object(portalService, dbus.ObjectPath(portalPath)), true
}

// portalRead reads one setting with Settings.ReadOne, or with the deprecated
// Read on a portal too old to have it, which oldRead remembers. Read wraps the
// setting's variant in the method's one, so that unwrapping only once yields a
// dbus.Variant where a value was expected; ReadOne does not. A setting the
// portal does not have is a reply with no value.
func portalRead(ctx context.Context, obj dbus.BusObject, ns, key string, oldRead *bool) (dbus.Variant, bool) {
	var outer dbus.Variant
	var err error
	if !*oldRead {
		err = obj.CallWithContext(ctx, portalSettings+".ReadOne", 0, ns, key).Store(&outer)
		*oldRead = refusedAs(err, errUnknownMethod)
	}
	if *oldRead {
		err = obj.CallWithContext(ctx, portalSettings+".Read", 0, ns, key).Store(&outer)
	}
	if refusedAs(err, errNotFound) {
		return dbus.Variant{}, true
	}
	if err != nil {
		return dbus.Variant{}, false
	}
	if inner, ok := outer.Value().(dbus.Variant); ok {
		return inner, true
	}
	return outer, true
}

// refusedAs reports whether err is the D-Bus error of that name.
func refusedAs(err error, name string) bool {
	var refused dbus.Error
	return errors.As(err, &refused) && refused.Name == name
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
