// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build !js

package window

import (
	"context"
	"errors"
	"image/color"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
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
// signal channels registered by then and cancels its context; a channel
// registered afterwards is dropped and never closed, as by *dbus.Conn.
type fakeConn struct {
	portal  dbus.BusObject
	dead    atomic.Bool
	closed  atomic.Bool
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	signals chan<- *dbus.Signal
	rule    []dbus.MatchOption
	matches atomic.Int32
}

func (c *fakeConn) Object(string, dbus.ObjectPath) dbus.BusObject { return c.portal }
func (c *fakeConn) Connected() bool                               { return !c.dead.Load() && !c.closed.Load() }

func (c *fakeConn) Signal(ch chan<- *dbus.Signal) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed.Load() {
		c.signals = ch
	}
}

func (c *fakeConn) Context() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.context()
}

func (c *fakeConn) context() context.Context {
	if c.ctx == nil {
		c.ctx, c.cancel = context.WithCancel(context.Background())
	}
	return c.ctx
}

func (c *fakeConn) AddMatchSignalContext(_ context.Context, rule ...dbus.MatchOption) error {
	c.rule = rule
	c.matches.Add(1)
	return nil
}

func (c *fakeConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed.Swap(true) {
		return nil
	}
	c.context()
	c.cancel()
	if c.signals != nil {
		close(c.signals)
	}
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
		Path: dbus.ObjectPath(portalPath),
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
	// Each signal is an interval after the one before.
	var clock atomic.Int64
	p := &portalConn{now: func() time.Time { return time.Unix(0, clock.Add(int64(appearanceSignalEvery))) }}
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

	// A change while a read is in flight is read after it, with no poll in
	// between.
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
	// Each read is two calls.
	until(t, "the change made during a read waited for a poll", func() bool { return len(m.calls()) == before+4 })
	landed(t, p)
	slow()
	if got := p.appearance(); got != (Appearance{Dark: true}) {
		t.Errorf("the change made during a read was not read: %+v", got)
	}
}

// A connection that closed before the channel was registered never closes it:
// the listener ends all the same.
func TestPortalWatchEndsOnAClosedBus(t *testing.T) {
	before := runtime.NumGoroutine()
	for range 20 {
		c := &fakeConn{}
		_ = c.Close()
		(&portalConn{}).watch(context.Background(), c)
	}
	until(t, "the listeners outlive their connections", func() bool { return runtime.NumGoroutine() <= before })
}

// The listener returns when either the channel or the connection is closed.
func TestPortalListenerReturns(t *testing.T) {
	for name, end := range map[string]func(*fakeConn){
		"a closed channel":    func(c *fakeConn) { close(c.signals) },
		"a closed connection": func(c *fakeConn) { c.cancel() },
	} {
		var loop func()
		c := &fakeConn{}
		p := &portalConn{run: func(f func()) { loop = f }}
		p.watch(context.Background(), c)
		end(c)
		returned := make(chan any, 1)
		go func() {
			defer func() { returned <- recover() }()
			loop()
		}()
		select {
		case r := <-returned:
			if r != nil {
				t.Errorf("%s crashed the listener: %v", name, r)
			}
		case <-time.After(20 * time.Second):
			t.Errorf("%s did not end the listener", name)
		}
	}
}

// The bus is asked for the portal's appearance changes alone.
func TestPortalMatchRule(t *testing.T) {
	c := &fakeConn{}
	t.Cleanup(func() { _ = c.Close() })
	(&portalConn{}).watch(context.Background(), c)
	want := []dbus.MatchOption{
		dbus.WithMatchSender(portalService),
		dbus.WithMatchObjectPath(dbus.ObjectPath(portalPath)),
		dbus.WithMatchInterface(portalSettings),
		dbus.WithMatchMember(signalSettingChanged),
		dbus.WithMatchArg(0, appearanceNS),
	}
	if !slices.Equal(c.rule, want) {
		t.Errorf("matched %v", c.rule)
	}
}

// Only a change of an appearance setting is worth a read, and none is after the
// window has closed.
func TestPortalIgnoresOtherSignals(t *testing.T) {
	m := &scriptPortal{}
	p := &portalConn{bus: stubBus{portal: m}}
	elsewhere := settingChanged(appearanceNS)
	elsewhere.Path = "/org/example"
	otherName := settingChanged(appearanceNS)
	otherName.Name = "org.freedesktop.DBus.NameAcquired"
	empty := settingChanged(appearanceNS)
	empty.Body = nil
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("a nil signal crashed the listener: %v", r)
			}
		}()
		p.changed(nil)
	}()
	for _, s := range []*dbus.Signal{
		elsewhere,
		otherName,
		empty,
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

// A flood of signals reads once per appearanceSignalEvery, and the last change
// of a burst is read when the interval ends.
func TestPortalSignalReadsAreSpaced(t *testing.T) {
	portalTimes(t, 5*time.Second, time.Minute)
	m := &scriptPortal{}
	m.set(1)
	clock := time.Unix(1000, 0)
	var waits []time.Duration
	var later []func()
	p := &portalConn{
		bus: stubBus{portal: m},
		now: func() time.Time { return clock },
		after: func(d time.Duration, f func()) {
			waits, later = append(waits, d), append(later, f)
		},
	}
	t.Cleanup(p.close)
	signal := func() { p.changed(settingChanged(appearanceNS)) }
	const oneRead = 2 // color-scheme and accent-color
	wantCalls := func(what string, reads int) {
		t.Helper()
		landed(t, p)
		if got := len(m.calls()); got != reads*oneRead {
			t.Fatalf("%s: %d calls, want %d", what, got, reads*oneRead)
		}
	}

	signal()
	wantCalls("the first signal", 1)

	clock = clock.Add(100 * time.Millisecond)
	m.set(2)
	for range 100 {
		signal()
	}
	wantCalls("a flood inside the interval", 1)
	if len(later) != 1 || waits[0] != appearanceSignalEvery-100*time.Millisecond {
		t.Fatalf("deferred reads after %v", waits)
	}

	clock = clock.Add(waits[0])
	later[0]()
	wantCalls("the end of the interval", 2)
	if got := p.appearance(); got != (Appearance{}) {
		t.Errorf("the last change of the flood was lost: %+v", got)
	}

	// The interval runs from the read that follows one in flight, too.
	hold := make(chan struct{})
	m.mu.Lock()
	m.hold = hold
	m.mu.Unlock()
	clock = clock.Add(appearanceSignalEvery)
	signal()
	clock = clock.Add(appearanceSignalEvery)
	signal()
	clock = clock.Add(appearanceSignalEvery)
	close(hold)
	until(t, "the change during a read was not read", func() bool { return len(m.calls()) == 4*oneRead })
	wantCalls("a change during a read", 4)
	signal()
	wantCalls("a signal right after it", 4)
	if len(later) != 2 {
		t.Fatalf("%d deferred reads, want 2", len(later))
	}

	p.close()
	clock = clock.Add(appearanceSignalEvery)
	later[1]()
	if p.pending != nil {
		t.Error("a deferred read started after close")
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
	wantNoBus(t)
}

// wantNoBus dials and expects an error and no connection; a crash is one more
// wrong answer.
func wantNoBus(t *testing.T) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("dialling no bus crashed: %v", r)
		}
	}()
	if bus, err := dialSessionBus(context.Background()); err == nil || bus != nil {
		t.Errorf("dialling no bus answered %v, %v", bus, err)
	}
}

// A bus that hangs up during the handshake is an error too.
func TestPortalHandshakeFailureIsNoBus(t *testing.T) {
	// Not t.TempDir, whose path is too long for a socket on darwin.
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "bus"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+l.Addr().String())
	if bus, err := dialSessionBus(context.Background()); err == nil || bus != nil {
		t.Errorf("a bus that hung up answered %v, %v", bus, err)
	}
}

// With no address and no socket in the runtime directory there is no bus:
// nothing is run to start one.
func TestPortalNeverAutolaunchesABus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script on PATH")
	}
	if u, err := user.Current(); err == nil && runtime.GOOS != "darwin" {
		for _, name := range []string{"bus", "dbus-session"} {
			if _, err := os.Stat("/run/user/" + u.Uid + "/" + name); err == nil {
				t.Skip("this session has a bus in its runtime directory")
			}
		}
	}
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	// godbus autolaunches with dbus-launch, and on darwin asks launchctl.
	for _, name := range []string{"dbus-launch", "launchctl"} {
		script := "#!/bin/sh\necho " + name + " >>'" + ran + "'\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	wantNoBus(t)
	if out, err := os.ReadFile(ran); err == nil {
		t.Errorf("dialling with no address ran %s", out)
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
