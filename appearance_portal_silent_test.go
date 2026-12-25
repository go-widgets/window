// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build !js

package window

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// mutePortal is a portal that can stop answering: a call then lasts as long as
// its context, as a D-Bus call with no reply does.
type mutePortal struct {
	dbus.BusObject
	mute  atomic.Bool
	calls atomic.Int32
}

func (m *mutePortal) CallWithContext(ctx context.Context, method string, _ dbus.Flags, args ...interface{}) *dbus.Call {
	m.calls.Add(1)
	if m.mute.Load() {
		<-ctx.Done()
		return &dbus.Call{Method: method, Err: ctx.Err()}
	}
	f := &fakePortal{values: map[string]interface{}{keyColorScheme: uint32(1)}}
	return f.CallWithContext(ctx, method, 0, args...)
}

// liveBus is a bus connection that stays up and says nothing by itself.
type liveBus struct{}

func (liveBus) Connected() bool            { return true }
func (liveBus) Close() error               { return nil }
func (liveBus) Signal(chan<- *dbus.Signal) {}
func (liveBus) Context() context.Context   { return context.Background() }
func (liveBus) AddMatchSignalContext(context.Context, ...dbus.MatchOption) error {
	return nil
}

// stubBus hands out one portal, once release is closed.
type stubBus struct {
	liveBus
	portal  dbus.BusObject
	release chan struct{}
}

func (b stubBus) Object(string, dbus.ObjectPath) dbus.BusObject {
	if b.release != nil {
		<-b.release
	}
	return b.portal
}

func portalTimes(t *testing.T, wait, giveUp time.Duration) {
	t.Helper()
	oldWait, oldGiveUp := appearanceWait, appearanceGiveUp
	appearanceWait, appearanceGiveUp = wait, giveUp
	t.Cleanup(func() { appearanceWait, appearanceGiveUp = oldWait, oldGiveUp })
}

// expire ages the cached reading, so that the next poll reads again.
func expire(p *portalConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.at.IsZero() {
		p.at = p.at.Add(-2 * appearanceCacheFor)
	}
}

// pollUntil polls as an application does, until the reading is want.
func pollUntil(t *testing.T, p *portalConn, want func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !want(); {
		if time.Now().After(end) {
			t.Fatal("the reading never came")
		}
		expire(p)
		p.appearance()
		time.Sleep(5 * time.Millisecond)
	}
}

// A portal that never answers gives Unknown, and costs the wait once: later
// polls do not stop for it. When it answers again, the answer arrives.
func TestSilentPortalThenAnswering(t *testing.T) {
	portalTimes(t, 20*time.Millisecond, 100*time.Millisecond)
	m := &mutePortal{}
	m.mute.Store(true)
	p := &portalConn{bus: stubBus{portal: m}}

	if got := p.appearance(); got != (Appearance{Unknown: true}) {
		t.Fatalf("a silent portal read %+v", got)
	}
	// Were a later poll to wait, it would now wait this long.
	appearanceWait = time.Hour
	for range 20 {
		expire(p)
		if got := p.appearance(); got != (Appearance{Unknown: true}) {
			t.Fatalf("a silent portal read %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Each read gave up, so another one could be started.
	if n := m.calls.Load(); n < 3 {
		t.Errorf("%d calls: the reads did not give up and start again", n)
	}

	m.mute.Store(false)
	pollUntil(t, p, func() bool { return p.appearance().Dark })
}

// What was last read outlives a portal that falls silent.
func TestSilentPortalKeepsTheLastReading(t *testing.T) {
	portalTimes(t, 5*time.Second, 50*time.Millisecond)
	m := &mutePortal{}
	p := &portalConn{bus: stubBus{portal: m}}
	if got := p.appearance(); got != (Appearance{Dark: true}) {
		t.Fatalf("first reading %+v", got)
	}

	m.mute.Store(true)
	expire(p)
	before := m.calls.Load()
	if got := p.appearance(); got != (Appearance{Dark: true}) {
		t.Errorf("a silent portal turned the reading into %+v", got)
	}
	if m.calls.Load() == before {
		t.Error("the portal was not asked")
	}
}

// A session with no bus reads Unknown, and is not asked to connect again before
// appearanceRedial.
func TestNoSessionBusIsNotRedialledEveryPoll(t *testing.T) {
	portalTimes(t, 5*time.Second, time.Second)
	old := connectSessionBus
	t.Cleanup(func() { connectSessionBus = old })
	var tries atomic.Int32
	connectSessionBus = func(context.Context) (portalBus, error) {
		tries.Add(1)
		return nil, errors.New("no session bus")
	}

	// A failed connection hands out no portal object to call.
	if obj, ok := (&portalConn{}).object(context.Background()); ok || obj != nil {
		t.Fatalf("a failed connection returned %v, %v", obj, ok)
	}
	tries.Store(0)

	p := &portalConn{}
	for range 5 {
		if got := p.appearance(); got != (Appearance{Unknown: true}) {
			t.Fatalf("no bus read %+v", got)
		}
		expire(p)
	}
	if n := tries.Load(); n != 1 {
		t.Errorf("connected %d times", n)
	}
	// Once the interval has passed, one more attempt.
	p.triedAt = p.triedAt.Add(-appearanceRedial)
	for range 5 {
		p.appearance()
		expire(p)
	}
	if n := tries.Load(); n != 2 {
		t.Errorf("connected %d times after the interval", n)
	}
}

// partialPortal answers some settings, refuses or never answers the others.
type partialPortal struct {
	dbus.BusObject
	values map[string]interface{}
	hang   string
}

func (m *partialPortal) CallWithContext(ctx context.Context, method string, _ dbus.Flags, args ...interface{}) *dbus.Call {
	if key, _ := args[1].(string); key == m.hang {
		<-ctx.Done()
		return &dbus.Call{Method: method, Err: ctx.Err()}
	}
	f := &fakePortal{values: m.values}
	return f.CallWithContext(ctx, method, 0, args...)
}

// A setting the portal hangs on or refuses keeps what was last read, and does
// not take the other one with it.
func TestPortalFailureKeepsWhatWasRead(t *testing.T) {
	portalTimes(t, 5*time.Second, 50*time.Millisecond)
	orange := []interface{}{1.0, 0.5, 0.0}
	m := &partialPortal{
		values: map[string]interface{}{keyColorScheme: uint32(1), keyAccentColour: orange},
		hang:   keyAccentColour,
	}
	p := &portalConn{bus: stubBus{portal: m}}
	// read is one whole read: after one that gave up, no caller waits, so the
	// answer is collected once it is in.
	read := func() Appearance {
		expire(p)
		p.appearance()
		for p.pending != nil && len(p.pending) == 0 {
			time.Sleep(time.Millisecond)
		}
		return p.appearance()
	}
	if got := read(); got != (Appearance{Dark: true}) {
		t.Fatalf("a hanging first accent read gave %+v", got)
	}
	m.hang = ""
	want := read()
	if !want.Dark || !want.HasAccent {
		t.Fatalf("both answered, read %+v", want)
	}

	m.hang, m.values[keyColorScheme] = keyAccentColour, uint32(2)
	want.Dark = false
	if got := read(); got != want {
		t.Errorf("a hanging accent read gave %+v, want %+v", got, want)
	}

	m.hang = ""
	delete(m.values, keyColorScheme)
	delete(m.values, keyAccentColour)
	if got := read(); got != want {
		t.Errorf("two refused reads gave %+v, want %+v", got, want)
	}
}

// Once the portal has kept one caller waiting, no other waits for it, even with
// the read still in flight.
func TestSlowPortalHoldsOneCaller(t *testing.T) {
	portalTimes(t, 20*time.Millisecond, time.Minute)
	release := make(chan struct{})
	p := &portalConn{bus: stubBus{portal: &mutePortal{}, release: release}}
	p.appearance()
	appearanceWait = time.Hour
	returned := make(chan Appearance, 1)
	go func() { returned <- p.appearance() }()
	select {
	case got := <-returned:
		if got != (Appearance{Unknown: true}) {
			t.Errorf("before the answer: %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("a second caller waited for the portal")
	}
	close(release)
}

// A portal slower than the wait holds no caller at a refresh either: the caller
// gets the last reading, and the new one at a later poll.
func TestLateAnswerThenNoWaitAtRefresh(t *testing.T) {
	portalTimes(t, 20*time.Millisecond, time.Minute)
	release := make(chan struct{})
	m := &mutePortal{}
	p := &portalConn{bus: stubBus{portal: m, release: release}}
	p.appearance()
	time.Sleep(20 * time.Millisecond)
	close(release)
	for end := time.Now().Add(10 * time.Second); len(p.pending) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the read never finished")
		}
	}

	// Stamped when it was read, not when it is collected.
	time.Sleep(10 * time.Millisecond)
	collected := time.Now()
	if got := p.appearance(); got != (Appearance{Dark: true}) {
		t.Fatalf("the late answer read %+v", got)
	}
	if !p.at.Before(collected) {
		t.Errorf("stamped %v after it was collected", p.at.Sub(collected))
	}

	m.mute.Store(true)
	expire(p)
	appearanceWait = time.Hour
	returned := make(chan Appearance, 1)
	go func() { returned <- p.appearance() }()
	select {
	case got := <-returned:
		if got != (Appearance{Dark: true}) {
			t.Errorf("at the refresh: %+v", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("the refresh waited for a slow portal")
	}
}

// Connecting is bounded like the call: a bus that does not answer holds no
// caller, and is read once it does.
func TestSlowBusHoldsNoCaller(t *testing.T) {
	portalTimes(t, 20*time.Millisecond, 50*time.Millisecond)
	bus := stubBus{portal: &mutePortal{}, release: make(chan struct{})}
	p := &portalConn{bus: bus}
	for range 3 {
		if got := p.appearance(); got != (Appearance{Unknown: true}) {
			t.Fatalf("an unconnected bus read %+v", got)
		}
	}
	close(bus.release)
	pollUntil(t, p, func() bool { return p.appearance().Dark })
}
