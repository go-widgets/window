// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build integration && linux

// The live proof for the desktop-appearance path, over a REAL D-Bus session.
//
// The unit tests answer Settings.Read from a hand-made object, which never goes
// near serialisation -- and serialisation is exactly where this can lie. The
// portal returns a variant wrapping a variant; a fake can hand back whatever
// shape the reader happens to expect, while the wire cannot. So this starts a
// session bus, serves a stub portal on it, and reads through the same code an
// application uses.
//
// It is a stub portal rather than GNOME's because CI has no desktop. That is
// enough for what only a real bus can settle: the connection, the call, the
// signature, and the double unwrap.
package window

import (
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

// accentRGB is the (ddd) struct the portal publishes an accent colour as.
type accentRGB struct{ R, G, B float64 }

// stubPortal serves org.freedesktop.portal.Settings.Read.
type stubPortal struct{ scheme uint32 }

func (s stubPortal) Read(ns, key string) (dbus.Variant, *dbus.Error) {
	if ns != appearanceNS {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.portal.Error.NotFound", nil)
	}
	switch key {
	case keyColorScheme:
		// The wrapping the real portal does, and the reason this test exists.
		return dbus.MakeVariant(dbus.MakeVariant(s.scheme)), nil
	case keyAccentColour:
		// A STRUCT of three doubles, (ddd), which is what the portal sends.
		// Handing back []interface{} here would serialise as an array of
		// variants and decode as []dbus.Variant -- a shape the reader is right
		// to reject, and one a hand-made fake happily returns. That divergence
		// is the whole reason this test exists, and it caught it on the first
		// run.
		return dbus.MakeVariant(dbus.MakeVariant(accentRGB{1.0, 0.5, 0.0})), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.portal.Error.NotFound", nil)
}

// sessionBus starts a private dbus-daemon and returns a connection to it.
func sessionBus(t *testing.T) *dbus.Conn {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon to start a session bus with")
	}
	out, err := exec.Command("dbus-daemon", "--session", "--print-address", "--fork",
		"--print-pid").Output()
	if err != nil {
		t.Skipf("dbus-daemon: %v", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 1 {
		t.Skip("dbus-daemon printed no address")
	}
	addr := fields[0]
	conn, err := dbus.Dial(addr)
	if err != nil {
		t.Fatalf("dial %q: %v", addr, err)
	}
	if err := conn.Auth(nil); err != nil {
		t.Fatalf("auth: %v", err)
	}
	if err := conn.Hello(); err != nil {
		t.Fatalf("hello: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// So the code under test finds the same bus.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
	return conn
}

func servePortal(t *testing.T, conn *dbus.Conn, scheme uint32) {
	t.Helper()
	s := stubPortal{scheme: scheme}
	if err := conn.Export(s, dbus.ObjectPath(portalPath), portalSettings); err != nil {
		t.Fatalf("export: %v", err)
	}
	node := &introspect.Node{
		Name: portalPath,
		Interfaces: []introspect.Interface{{
			Name:    portalSettings,
			Methods: introspect.Methods(s),
		}},
	}
	if err := conn.Export(introspect.NewIntrospectable(node), dbus.ObjectPath(portalPath),
		"org.freedesktop.DBus.Introspectable"); err != nil {
		t.Fatalf("export introspection: %v", err)
	}
	reply, err := conn.RequestName(portalService, dbus.NameFlagDoNotQueue)
	if err != nil {
		t.Fatalf("request name: %v", err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("could not own %s", portalService)
	}
}

// The whole path over a real bus: connect, call, and unwrap what actually came
// back rather than what a fake was told to return.
func TestLiveX11PortalAppearanceOverARealBus(t *testing.T) {
	if os.Getenv("WINDOW_X11_INTEGRATION") == "" {
		t.Skip("set WINDOW_X11_INTEGRATION=1 to run the live portal proof")
	}
	conn := sessionBus(t)
	servePortal(t, conn, 1) // 1 = prefer dark

	w := &Window{}
	ap := w.Appearance()

	if !ap.Dark {
		t.Error("the portal said prefer-dark and the reading came back light")
	}
	if !ap.HasAccent {
		t.Fatal("the portal published an accent and the reading found none")
	}
	if ap.Accent.R != 255 || ap.Accent.G != 128 || ap.Accent.B != 0 || ap.Accent.A != 255 {
		t.Errorf("accent = %+v, want opaque 255,128,0", ap.Accent)
	}
	t.Logf("over a real bus: dark=%v accent=#%02X%02X%02X", ap.Dark, ap.Accent.R, ap.Accent.G, ap.Accent.B)
}

// silentPortal takes the call and does not reply until released.
type silentPortal struct{ release chan struct{} }

func (s silentPortal) Read(string, string) (dbus.Variant, *dbus.Error) {
	<-s.release
	return dbus.Variant{}, dbus.NewError("org.freedesktop.portal.Error.NotFound", nil)
}

// A portal that is there and never answers holds no caller.
func TestLiveX11PortalSilent(t *testing.T) {
	if os.Getenv("WINDOW_X11_INTEGRATION") == "" {
		t.Skip("set WINDOW_X11_INTEGRATION=1 to run the live portal proof")
	}
	conn := sessionBus(t)
	s := silentPortal{release: make(chan struct{})}
	t.Cleanup(func() { close(s.release) })
	if err := conn.Export(s, dbus.ObjectPath(portalPath), portalSettings); err != nil {
		t.Fatalf("export: %v", err)
	}
	if _, err := conn.RequestName(portalService, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatalf("request name: %v", err)
	}

	w := &Window{}
	// A connection made beforehand, so that only the call is timed.
	own, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = own.Close() })
	w.portal.bus = own

	start := time.Now()
	if ap := w.Appearance(); ap != (Appearance{Unknown: true}) {
		t.Errorf("a silent portal read %+v", ap)
	}
	if d := time.Since(start); d > appearanceGiveUp {
		t.Errorf("the caller was held %v", d)
	}
	// The call itself gives up on the real connection too.
	select {
	case r := <-w.portal.pending:
		if !r.gaveUp || r.scheme || r.accent {
			t.Errorf("a call with no reply counted as answered: %+v", r)
		}
	case <-time.After(appearanceGiveUp + 10*time.Second):
		t.Error("the call on the bus never gave up")
	}
}

// changingPortal is a portal whose colour scheme is changed under its reader.
type changingPortal struct{ scheme *atomic.Uint32 }

func (s changingPortal) Read(ns, key string) (dbus.Variant, *dbus.Error) {
	if ns == appearanceNS && key == keyColorScheme {
		return dbus.MakeVariant(dbus.MakeVariant(s.scheme.Load())), nil
	}
	return dbus.Variant{}, dbus.NewError(errNotFound, nil)
}

// Over a real bus: a SettingChanged is read without a poll, a lost connection
// is replaced by one that still hears it, and close closes the connection.
func TestLiveX11PortalFollows(t *testing.T) {
	if os.Getenv("WINDOW_X11_INTEGRATION") == "" {
		t.Skip("set WINDOW_X11_INTEGRATION=1 to run the live portal proof")
	}
	conn := sessionBus(t)
	s := changingPortal{scheme: &atomic.Uint32{}}
	s.scheme.Store(1)
	if err := conn.Export(s, dbus.ObjectPath(portalPath), portalSettings); err != nil {
		t.Fatalf("export: %v", err)
	}
	if _, err := conn.RequestName(portalService, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatalf("request name: %v", err)
	}
	redialEvery(t, 0)

	w := &Window{}
	t.Cleanup(w.portal.close)
	if ap := w.Appearance(); ap != (Appearance{Dark: true}) {
		t.Fatalf("first reading %+v", ap)
	}
	change := func(scheme uint32) Appearance {
		s.scheme.Store(scheme)
		if err := conn.Emit(dbus.ObjectPath(portalPath), portalSettings+"."+signalSettingChanged,
			appearanceNS, keyColorScheme, dbus.MakeVariant(scheme)); err != nil {
			t.Fatalf("emit: %v", err)
		}
		landed(t, &w.portal) // a read nothing polled for
		return w.Appearance()
	}
	if ap := change(2); ap != (Appearance{}) {
		t.Errorf("after the signal read %+v", ap)
	}

	// The same broadcast from a connection that does not own the portal's name
	// is not delivered: the daemon matches the sender, so nothing is read.
	impostor, err := dbus.Connect(os.Getenv("DBUS_SESSION_BUS_ADDRESS"))
	if err != nil {
		t.Fatalf("second connection: %v", err)
	}
	t.Cleanup(func() { _ = impostor.Close() })
	lastRead := func() (time.Time, bool) {
		w.portal.mu.Lock()
		defer w.portal.mu.Unlock()
		return w.portal.at, w.portal.pending != nil
	}
	at, _ := lastRead()
	if err := impostor.Emit(dbus.ObjectPath(portalPath), portalSettings+"."+signalSettingChanged,
		appearanceNS, keyColorScheme, dbus.MakeVariant(uint32(1))); err != nil {
		t.Fatalf("emit: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	if now, reading := lastRead(); reading || !now.Equal(at) {
		t.Error("a signal from another sender started a read")
	}

	lost := w.portal.bus.(*dbus.Conn)
	_ = lost.Close()
	expire(&w.portal)
	if ap := w.Appearance(); ap != (Appearance{}) {
		t.Errorf("after the redial read %+v", ap)
	}
	own := w.portal.bus.(*dbus.Conn)
	if own == lost || !own.Connected() {
		t.Fatal("the lost connection was not replaced")
	}
	if ap := change(1); ap != (Appearance{Dark: true}) {
		t.Errorf("the new connection's signal read %+v", ap)
	}

	w.portal.close()
	until(t, "close left the connection open", func() bool { return !own.Connected() })
}

// A bus with nobody serving the portal is the common case on a minimal
// desktop, and must read as no preference rather than as an error or a hang.
func TestLiveX11PortalAbsent(t *testing.T) {
	if os.Getenv("WINDOW_X11_INTEGRATION") == "" {
		t.Skip("set WINDOW_X11_INTEGRATION=1 to run the live portal proof")
	}
	sessionBus(t) // a bus, but nothing serving org.freedesktop.portal.Desktop

	w := &Window{}
	if ap := w.Appearance(); ap != (Appearance{Unknown: true}) {
		t.Errorf("with no portal on the bus the reading was %+v", ap)
	}
}
