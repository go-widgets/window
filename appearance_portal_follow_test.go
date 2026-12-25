// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build !js

package window

import (
	"context"
	"errors"
	"image/color"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// scriptPortal is a portal whose settings can change under the reader. It
// records the methods it was called with, and holds its calls while held.
type scriptPortal struct {
	dbus.BusObject
	mu      sync.Mutex
	values  map[string]interface{}
	refuse  string // the D-Bus error every call gets, when set
	old     bool   // no ReadOne
	methods []string
	hold    chan struct{}
}

func (s *scriptPortal) set(scheme uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values = map[string]interface{}{keyColorScheme: scheme}
}

func (s *scriptPortal) CallWithContext(ctx context.Context, method string, _ dbus.Flags, args ...interface{}) *dbus.Call {
	s.mu.Lock()
	// The reply is taken now: a held call answers what was true when it came.
	f := &fakePortal{values: s.values}
	if s.refuse != "" {
		f.err = dbus.Error{Name: s.refuse}
	}
	if s.old {
		f.noReadOne = dbus.Error{Name: errUnknownMethod}
	}
	s.methods = append(s.methods, method[strings.LastIndexByte(method, '.')+1:])
	hold := s.hold
	s.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return &dbus.Call{Method: method, Err: ctx.Err()}
		}
	}
	return f.CallWithContext(ctx, method, 0, args...)
}

func (s *scriptPortal) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.methods...)
}

// fakeConn is one connection to a fake session bus. Closing it closes the
// signal channel, as *dbus.Conn does.
type fakeConn struct {
	portal  dbus.BusObject
	dead    atomic.Bool
	closed  atomic.Bool
	once    sync.Once
	signals chan<- *dbus.Signal
	matches atomic.Int32
}

func (c *fakeConn) Object(string, dbus.ObjectPath) dbus.BusObject { return c.portal }
func (c *fakeConn) Connected() bool                               { return !c.dead.Load() && !c.closed.Load() }
func (c *fakeConn) Signal(ch chan<- *dbus.Signal)                 { c.signals = ch }

func (c *fakeConn) AddMatchSignalContext(context.Context, ...dbus.MatchOption) error {
	c.matches.Add(1)
	return nil
}

func (c *fakeConn) Close() error {
	c.once.Do(func() {
		c.closed.Store(true)
		if c.signals != nil {
			close(c.signals)
		}
	})
	return nil
}

// dialFakeBus makes the given connections the ones dialled, in order.
func dialFakeBus(t *testing.T, conns ...*fakeConn) *atomic.Int32 {
	t.Helper()
	old := connectSessionBus
	t.Cleanup(func() { connectSessionBus = old })
	dials := &atomic.Int32{}
	connectSessionBus = func(life context.Context) (portalBus, error) {
		n := int(dials.Add(1))
		if n > len(conns) {
			return nil, errors.New("no more connections")
		}
		c := conns[n-1]
		context.AfterFunc(life, func() { _ = c.Close() })
		return c, nil
	}
	return dials
}

func redialEvery(t *testing.T, d time.Duration) {
	t.Helper()
	old := appearanceRedial
	appearanceRedial = d
	t.Cleanup(func() { appearanceRedial = old })
}

func settingChanged(ns string) *dbus.Signal {
	return &dbus.Signal{
		Name: portalSettings + "." + signalSettingChanged,
		Body: []interface{}{ns, keyColorScheme, dbus.MakeVariant(uint32(2))},
	}
}

// landed waits for the read in flight to finish, without collecting it.
func landed(t *testing.T, p *portalConn) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		p.mu.Lock()
		done := p.pending != nil && len(p.pending) == 1
		p.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(end) {
			t.Fatal("no read finished")
		}
	}
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !cond(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

// A setting the portal says it does not have is unset, not a failed read.
func TestPortalNotFoundIsUnset(t *testing.T) {
	portalTimes(t, 5*time.Second, time.Second)
	for _, old := range []bool{false, true} {
		m := &scriptPortal{old: old, values: map[string]interface{}{
			keyColorScheme:  uint32(1),
			keyAccentColour: []interface{}{1.0, 0.0, 0.0},
		}}
		p := &portalConn{bus: stubBus{portal: m}}
		want := Appearance{Dark: true, HasAccent: true, Accent: color.RGBA{R: 255, A: 255}}
		if got := p.appearance(); got != want {
			t.Fatalf("old=%v: read %+v", old, got)
		}
		m.mu.Lock()
		m.refuse = errNotFound
		m.mu.Unlock()
		expire(p)
		if got := p.appearance(); got != (Appearance{Unknown: true}) {
			t.Errorf("old=%v: two settings not found read %+v", old, got)
		}
	}
}

// A lost connection is closed and dialled again, not more often than
// appearanceRedial, and the new portal is asked for ReadOne again.
func TestPortalRedialsALostBus(t *testing.T) {
	portalTimes(t, 5*time.Second, time.Second)
	redialEvery(t, time.Hour)
	first := &scriptPortal{old: true}
	first.set(1)
	second := &scriptPortal{}
	second.set(2)
	a, b := &fakeConn{portal: first}, &fakeConn{portal: second}
	dials := dialFakeBus(t, a, b)

	p := &portalConn{}
	t.Cleanup(p.close)
	for range 2 {
		if got := p.appearance(); got != (Appearance{Dark: true}) {
			t.Fatalf("first bus read %+v", got)
		}
		expire(p)
	}
	// ReadOne once: after that the old portal is read with Read only.
	if got := strings.Join(first.calls(), " "); got != "ReadOne Read Read Read Read" {
		t.Errorf("an old portal was called %q", got)
	}

	a.dead.Store(true)
	for range 5 {
		expire(p)
		if got := p.appearance(); got != (Appearance{Dark: true}) {
			t.Errorf("a lost bus turned the reading into %+v", got)
		}
	}
	if n := dials.Load(); n != 1 || !a.closed.Load() {
		t.Errorf("within the interval: %d dials, lost connection closed %v", n, a.closed.Load())
	}

	p.triedAt = p.triedAt.Add(-time.Hour)
	expire(p)
	if got := p.appearance(); got != (Appearance{}) {
		t.Errorf("after the redial read %+v", got)
	}
	if n := dials.Load(); n != 2 || b.matches.Load() != 1 {
		t.Errorf("%d dials, %d matches on the new connection", n, b.matches.Load())
	}
	if got := strings.Join(second.calls(), " "); got != "ReadOne ReadOne" {
		t.Errorf("the new portal was called %q", got)
	}
}

// A SettingChanged signal starts a read, so that the first poll after it has
// the change even from a portal too slow to be waited for.
func TestPortalChangeSignalIsReadBeforeThePoll(t *testing.T) {
	portalTimes(t, 5*time.Second, time.Minute)
	m := &scriptPortal{}
	m.set(1)
	c := &fakeConn{portal: m}
	dialFakeBus(t, c)
	p := &portalConn{}
	t.Cleanup(p.close)
	if got := p.appearance(); got != (Appearance{Dark: true}) {
		t.Fatalf("first read %+v", got)
	}
	slow := func() {
		p.mu.Lock()
		p.slow = true
		p.mu.Unlock()
	}

	if c.signals == nil {
		t.Fatal("the signals are not listened to")
	}
	slow()
	m.set(2)
	c.signals <- settingChanged(appearanceNS)
	landed(t, p)
	if got := p.appearance(); got != (Appearance{}) {
		t.Errorf("the first poll after the signal read %+v", got)
	}

	// A change while a read made before it waits to be collected.
	slow()
	m.set(1)
	c.signals <- settingChanged(appearanceNS)
	landed(t, p)
	before := len(m.calls())
	m.set(2)
	c.signals <- settingChanged(appearanceNS)
	until(t, "the second change was not read", func() bool { return len(m.calls()) == before+2 })
	landed(t, p)
	if got := p.appearance(); got != (Appearance{}) {
		t.Errorf("an uncollected older read won: %+v", got)
	}

	// A change while a read is in flight is read after it.
	hold := make(chan struct{})
	m.mu.Lock()
	m.hold = hold
	m.mu.Unlock()
	m.set(2)
	before = len(m.calls())
	slow()
	c.signals <- settingChanged(appearanceNS)
	until(t, "the change was not read", func() bool { return len(m.calls()) > before })
	m.set(1)
	c.signals <- settingChanged(appearanceNS)
	until(t, "the change in flight was not noted", func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.again
	})
	m.mu.Lock()
	m.hold = nil
	m.mu.Unlock()
	close(hold)
	landed(t, p)
	slow()
	p.appearance() // collects the older one, and starts the next
	landed(t, p)
	if got := p.appearance(); got != (Appearance{Dark: true}) {
		t.Errorf("the change made during a read was not read: %+v", got)
	}
}

// Only a change of an appearance setting is worth a read, and none is after the
// window has closed.
func TestPortalIgnoresOtherSignals(t *testing.T) {
	m := &scriptPortal{}
	p := &portalConn{bus: stubBus{portal: m}}
	for _, s := range []*dbus.Signal{
		{Name: "org.freedesktop.DBus.NameAcquired", Body: []interface{}{appearanceNS}},
		{Name: portalSettings + "." + signalSettingChanged},
		settingChanged("org.gnome.desktop.interface"),
	} {
		p.changed(s)
		if p.pending != nil {
			t.Errorf("%v started a read", s)
		}
	}
	p.close()
	p.changed(settingChanged(appearanceNS))
	if p.pending != nil {
		t.Error("a read was started after close")
	}
}

// Closing ends the read in flight, the connection and their goroutines, and
// nothing is dialled or read afterwards.
func TestPortalCloseLeavesNothing(t *testing.T) {
	portalTimes(t, 10*time.Millisecond, time.Hour)
	m := &scriptPortal{hold: make(chan struct{})}
	c := &fakeConn{portal: m}
	dials := dialFakeBus(t, c)
	goroutines := runtime.NumGoroutine()

	p := &portalConn{}
	p.appearance()
	until(t, "nothing was read", func() bool { return len(m.calls()) > 0 })
	inFlight := p.pending
	p.close()
	p.close()

	select {
	case <-inFlight:
	case <-time.After(20 * time.Second):
		t.Fatal("close left a read in flight")
	}
	until(t, "close left the connection open", c.closed.Load)
	until(t, "close left goroutines", func() bool { return runtime.NumGoroutine() <= goroutines })
	calls := len(m.calls())
	expire(p)
	if got := p.appearance(); got != (Appearance{Unknown: true}) || p.pending != nil {
		t.Errorf("after close read %+v", got)
	}
	if dials.Load() != 1 || len(m.calls()) != calls {
		t.Error("the portal was asked again after close")
	}

	// What was read before outlives the window.
	read := &portalConn{cached: Appearance{Dark: true}, at: time.Unix(1, 0)}
	read.close()
	if got := read.appearance(); got != (Appearance{Dark: true}) {
		t.Errorf("after close the last reading was %+v", got)
	}
}

// A bus that cannot be connected to is an error and no connection, not a nil
// *dbus.Conn that passes for one.
func TestPortalDialFailureIsNoBus(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
	if bus, err := dialSessionBus(context.Background()); err == nil || bus != nil {
		t.Errorf("dialling no bus answered %v, %v", bus, err)
	}
}

// The X11 window's Close closes its portal connection.
func TestWindowCloseClosesThePortal(t *testing.T) {
	w, _ := dialFake(t, Config{Title: "close", Width: 32, Height: 32})
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !w.portal.closed {
		t.Error("the portal outlived the window")
	}
}
