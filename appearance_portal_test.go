// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build !js

package window

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakePortal answers Settings.Read the way the portal does, so the unwrapping
// and the range handling can be checked without a desktop.
type fakePortal struct {
	dbus.BusObject
	values map[string]interface{}
	err    error
	calls  int
	// noReadOne is what a ReadOne call is refused with, when set.
	noReadOne dbus.Error
}

func (f *fakePortal) CallWithContext(_ context.Context, method string, _ dbus.Flags, args ...interface{}) *dbus.Call {
	f.calls++
	c := &dbus.Call{Method: method}
	readOne := strings.HasSuffix(method, ".ReadOne")
	if readOne && f.noReadOne.Name != "" {
		c.Err = f.noReadOne
		return c
	}
	if f.err != nil {
		c.Err = f.err
		return c
	}
	key, _ := args[1].(string)
	v, ok := f.values[key]
	if !ok {
		c.Err = errors.New("no such key")
		return c
	}
	// Read wraps the setting's own variant in the method's variant, which is
	// the detail that makes a single unwrap return a variant where a value was
	// expected. ReadOne does not.
	if readOne {
		c.Body = []interface{}{dbus.MakeVariant(v)}
	} else {
		c.Body = []interface{}{dbus.MakeVariant(dbus.MakeVariant(v))}
	}
	return c
}

func TestPortalReadUnwrapsTheDoubleVariant(t *testing.T) {
	obj := &fakePortal{values: map[string]interface{}{keyColorScheme: uint32(1)}}

	ctx := context.Background()
	got, ok := portalRead(ctx, obj, appearanceNS, keyColorScheme, new(bool))
	if !ok {
		t.Fatal("read failed")
	}
	if n, isU32 := got.Value().(uint32); !isU32 || n != 1 {
		t.Errorf("value = %#v, want uint32(1) — one unwrap too few leaves a variant", got.Value())
	}

	if _, ok := portalRead(ctx, obj, appearanceNS, "absent", new(bool)); ok {
		t.Error("a missing key read as present")
	}
	failing := &fakePortal{err: errors.New("no portal")}
	if _, ok := portalRead(ctx, failing, appearanceNS, keyColorScheme, new(bool)); ok {
		t.Error("a failed call read as present")
	}
}

// 1 is dark and 2 is light; 0 is no preference, and so is a value from a newer
// spec than this code, or of another type -- unknown, not light.
func TestReadAppearanceColourScheme(t *testing.T) {
	for _, tc := range []struct {
		scheme        interface{}
		dark, unknown bool
	}{
		{scheme: uint32(0), unknown: true},
		{scheme: uint32(1), dark: true},
		{scheme: uint32(2)},
		{scheme: uint32(99), unknown: true},
		{scheme: "dark", unknown: true},
		{unknown: true}, // no such setting
	} {
		values := map[string]interface{}{}
		if tc.scheme != nil {
			values[keyColorScheme] = tc.scheme
		}
		ap := appearanceFrom(context.Background(), &fakePortal{values: values}, new(bool)).ap
		if ap.Dark != tc.dark || ap.Unknown != tc.unknown {
			t.Errorf("color-scheme %#v gave Dark=%v Unknown=%v, want %v %v",
				tc.scheme, ap.Dark, ap.Unknown, tc.dark, tc.unknown)
		}
	}
}

// An accent the user never chose is reported as absent rather than as black,
// because an application told "no accent" keeps its own and one told "black"
// paints with it.
func TestReadAppearanceAccent(t *testing.T) {
	withAccent := &fakePortal{values: map[string]interface{}{
		keyAccentColour: []interface{}{1.0, 0.5, 0.0},
	}}
	ctx := context.Background()
	ap := appearanceFrom(ctx, withAccent, new(bool)).ap
	if !ap.HasAccent {
		t.Fatal("an accent was reported as absent")
	}
	if ap.Accent.R != 255 || ap.Accent.G != 128 || ap.Accent.B != 0 || ap.Accent.A != 255 {
		t.Errorf("accent = %+v, want opaque 255,128,0", ap.Accent)
	}

	none := &fakePortal{values: map[string]interface{}{}}
	if appearanceFrom(ctx, none, new(bool)).ap.HasAccent {
		t.Error("no accent setting was reported as having one")
	}

	// A malformed value is not an accent either.
	wrong := &fakePortal{values: map[string]interface{}{
		keyAccentColour: []interface{}{1.0, "green", 0.0},
	}}
	if appearanceFrom(ctx, wrong, new(bool)).ap.HasAccent {
		t.Error("a malformed accent was accepted")
	}
	short := &fakePortal{values: map[string]interface{}{
		keyAccentColour: []interface{}{1.0, 0.5},
	}}
	if appearanceFrom(ctx, short, new(bool)).ap.HasAccent {
		t.Error("a two-component accent was accepted")
	}

	// Out of range is unset, as the portal's specification says.
	for _, bad := range []float64{-0.001, 1.004, math.NaN(), math.Inf(1)} {
		for i := range 3 {
			rgb := []interface{}{0.0, 0.5, 1.0}
			rgb[i] = bad
			if c, ok := accentColour(rgb); ok {
				t.Errorf("component %d = %v gave the accent %v", i, bad, c)
			}
		}
	}
	if _, ok := accentColour("orange"); ok {
		t.Error("a string was accepted as an accent")
	}
}

// A portal too old for ReadOne is read with Read, and not asked for ReadOne
// again; any other refusal is final.
func TestPortalReadFallsBackToRead(t *testing.T) {
	ctx := context.Background()
	old := &fakePortal{
		values:    map[string]interface{}{keyColorScheme: uint32(2)},
		noReadOne: dbus.Error{Name: errUnknownMethod},
	}
	var oldRead bool
	got, ok := portalRead(ctx, old, appearanceNS, keyColorScheme, &oldRead)
	if n, _ := got.Value().(uint32); !ok || n != 2 || old.calls != 2 {
		t.Errorf("an old portal gave %#v, %v after %d calls", got.Value(), ok, old.calls)
	}
	got, ok = portalRead(ctx, old, appearanceNS, keyColorScheme, &oldRead)
	if n, _ := got.Value().(uint32); !ok || n != 2 || old.calls != 3 {
		t.Errorf("asked again, an old portal gave %#v, %v after %d calls", got.Value(), ok, old.calls)
	}

	refusing := &fakePortal{
		values:    old.values,
		noReadOne: dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"},
	}
	if _, ok := portalRead(ctx, refusing, appearanceNS, keyColorScheme, new(bool)); ok || refusing.calls != 1 {
		t.Errorf("a refusal was read %v after %d calls", ok, refusing.calls)
	}
}

// The portal is another process on a bus: reading it per frame would be sixty
// round trips a second for something a user changes once an hour.
func TestAppearanceIsCached(t *testing.T) {
	w := &Window{}
	portal := &fakePortal{values: map[string]interface{}{keyColorScheme: uint32(1)}}
	w.portal.bus = stubBus{portal: portal}
	if got := w.Appearance(); !got.Dark {
		t.Fatalf("first reading %+v", got)
	}
	calls := portal.calls
	portal.values[keyColorScheme] = uint32(2)
	if got := w.Appearance(); !got.Dark || portal.calls != calls {
		t.Error("a second read within the window went back to the portal")
	}

	// Past the window, it reads again.
	w.portal.at = time.Now().Add(-2 * appearanceCacheFor)
	if got := w.Appearance(); got.Dark {
		t.Error("a stale reading was served after the cache expired")
	}
}

// A desktop with no portal is not a broken desktop: no preference, no retry
// storm, no crash.
func TestAppearanceWithoutAPortal(t *testing.T) {
	w := &Window{}
	w.portal.tried, w.portal.triedAt = true, time.Now()
	if got := w.Appearance(); got != (Appearance{Unknown: true}) {
		t.Errorf("a desktop with no portal reported %+v", got)
	}
	if _, ok := w.portal.object(context.Background()); ok {
		t.Error("a failed connection was retried")
	}
}

// Both Linux back-ends answer the capability, and they answer it the same way:
// the desktop's look does not depend on which display server carries the pixels.
// A wlWindow that forwarded to its own uninitialised state, or not at all, would
// leave a sway session reading light on a dark desktop.
func TestBothLinuxBackendsReadTheSamePortal(t *testing.T) {
	x, wl := &Window{}, &wlWindow{}
	for _, p := range []*portalConn{&x.portal, &wl.portal} {
		p.tried, p.triedAt = true, time.Now() // no bus on either
	}

	if got := wl.Appearance(); got.Dark || got.HasAccent {
		t.Errorf("wayland with no portal reported %+v", got)
	}
	// The cache is the wlWindow's own, and it is the one Appearance consults --
	// a forward to a different (or missing) portalConn would not see this.
	wl.portal.cached, wl.portal.at = Appearance{Dark: true}, time.Now()
	if got := wl.Appearance(); !got.Dark {
		t.Error("the wayland window does not read its own portal state")
	}
	if got := x.Appearance(); got.Dark {
		t.Error("the two back-ends share one cache")
	}
	if _, err := wl.SystemFontTTF(); !errors.Is(err, errNoSystemFont) {
		t.Errorf("wayland SystemFontTTF error = %v, want the explanation", err)
	}
}

func TestUnitByte(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want uint8
	}{
		{0, 0}, {1, 255}, {0.5, 128}, {0.25, 64},
		{0.999, 255},
	} {
		if got := unitByte(tc.in); got != tc.want {
			t.Errorf("unitByte(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// The platforms differ in what they can offer, and saying so is the answer.
func TestSystemFontTTFSaysThereIsNone(t *testing.T) {
	_, err := (&Window{}).SystemFontTTF()
	if err == nil {
		t.Fatal("X11 reported a system font file")
	}
	if !errors.Is(err, errNoSystemFont) {
		t.Errorf("error = %v, want the explanation", err)
	}
}
