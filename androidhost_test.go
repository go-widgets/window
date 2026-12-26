// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build linux

package window

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-widgets/android"
	"github.com/go-widgets/painter"
	"github.com/go-widgets/toolkit"
)

// hostScheme stands in for the Java host: it announces a surface, then every
// scheme sent on the returned channel. With none it says nothing of a scheme.
func hostScheme(t *testing.T, first ...android.ColorScheme) chan<- android.ColorScheme {
	t.Helper()
	name := fmt.Sprintf("gw-window-test-%d-%s", os.Getpid(), t.Name())
	ln, err := net.Listen("unix", "@"+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(android.EnvSocket, name)
	later := make(chan android.ColorScheme)
	surface := filepath.Join(t.TempDir(), "surface.rgba")
	done := make(chan struct{})
	t.Cleanup(func() { close(done); ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		go io.Copy(io.Discard, conn)
		send := func(typ uint8, body []byte) { _ = android.WriteMessage(conn, typ, body) }
		for _, s := range first {
			send(android.MsgColorScheme, []byte{byte(s)})
		}
		send(android.MsgConfig, android.EncodeConfig(android.Config{W: 8, H: 8, Density: 100, BufPath: surface}))
		for {
			select {
			case s := <-later:
				send(android.MsgColorScheme, []byte{byte(s)})
			case <-done:
				return
			}
		}
	}()
	return later
}

func TestAndroidHostReportsTheColorScheme(t *testing.T) {
	host := hostScheme(t, android.ColorSchemeDark)
	b, err := openAndroidHost(Config{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r, ok := b.(AppearanceReader)
	if !ok {
		t.Fatal("the Android back-end is not an AppearanceReader")
	}
	if got := r.Appearance(); got != (Appearance{Dark: true}) {
		t.Fatalf("dark read %+v", got)
	}
	// The client's own capabilities are still there.
	if _, ok := b.(Repainter); !ok {
		t.Error("the wrapper lost Repainter")
	}
	for _, step := range []struct {
		send android.ColorScheme
		want Appearance
	}{
		{android.ColorSchemeLight, Appearance{}},
		{android.ColorSchemeUnknown, Appearance{Unknown: true}},
		{android.ColorSchemeDark, Appearance{Dark: true}},
	} {
		host <- step.send
		for end := time.Now().Add(10 * time.Second); r.Appearance() != step.want; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("after scheme %d: %+v, want %+v", step.send, r.Appearance(), step.want)
			}
		}
	}
	if font, err := r.SystemFontTTF(); font != nil || !errors.Is(err, errNoAndroidFont) {
		t.Errorf("SystemFontTTF = %d bytes, %v", len(font), err)
	}
}

// A host that says nothing of a scheme is not a light one.
func TestAndroidHostWithoutAScheme(t *testing.T) {
	hostScheme(t)
	b, err := openAndroidHost(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if got := b.(AppearanceReader).Appearance(); got != (Appearance{Unknown: true}) {
		t.Errorf("read %+v", got)
	}
}

// repaintingRoot asks for a repaint from Draw, once, when the system reads
// dark: what a root that swaps its theme on a scheme change does.
type repaintingRoot struct {
	toolkit.Base
	system   AppearanceReader
	repaint  Repainter
	asked    bool          // Draw goroutine only
	returned chan struct{} // closed when that Repaint comes back
	after    chan struct{} // a Draw after the one that asked
}

func (r *repaintingRoot) Draw(painter.Painter, *toolkit.Theme) {
	switch {
	case r.asked:
		select {
		case r.after <- struct{}{}:
		default:
		}
	case r.system.Appearance().Dark:
		r.asked = true
		r.repaint.Repaint()
		close(r.returned)
	}
}

// Draw runs under the client's lock, so Repaint must not draw from the caller:
// with go-widgets/android v0.17.0 it did, and the window froze on the first
// scheme change.
func TestAndroidHostRepaintFromDrawReturns(t *testing.T) {
	host := hostScheme(t, android.ColorSchemeLight)
	b, err := openAndroidHost(Config{Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	root := &repaintingRoot{
		system:   b.(AppearanceReader),
		repaint:  b.(Repainter),
		returned: make(chan struct{}),
		after:    make(chan struct{}, 1),
	}
	ran := make(chan error, 1)
	go func() { ran <- b.Run(root) }()
	host <- android.ColorSchemeDark
	// No Close on a failure: it would wait for the same lock and hang.
	select {
	case <-root.returned:
	case <-time.After(10 * time.Second):
		t.Fatal("Repaint from Draw did not return")
	}
	select {
	case <-root.after:
	case <-time.After(10 * time.Second):
		t.Fatal("the repaint asked from Draw drew nothing")
	}
	b.Close()
	select {
	case <-ran:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after Close")
	}
}

// A failed dial is a nil Backend, not one holding a nil client.
func TestOpenAndroidHostWithoutAHost(t *testing.T) {
	t.Setenv(android.EnvSocket, "")
	if b, err := openAndroidHost(Config{}); err == nil || b != nil {
		t.Errorf("no host: %v, %v", b, err)
	}
}

// HideOnClose is refused before the host is dialled: the first connection the
// socket sees is the one the test makes afterwards.
func TestOpenAndroidHostRefusesHideOnCloseWithoutDialling(t *testing.T) {
	name := fmt.Sprintf("gw-window-test-%d-%s", os.Getpid(), t.Name())
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: "@" + name, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv(android.EnvSocket, name)
	first := make(chan string, 1)
	go func() {
		// Closing at once makes a dial that should not happen fail, not hang.
		for {
			conn, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			select {
			case first <- conn.RemoteAddr().String():
			default:
			}
			conn.Close()
		}
	}()

	if b, err := openAndroidHost(Config{HideOnClose: true}); !errors.Is(err, ErrNotSupported) || b != nil {
		t.Errorf("HideOnClose: %v, %v", b, err)
	}

	sentinel := "@" + name + "-sentinel"
	conn, err := net.DialUnix("unix", &net.UnixAddr{Name: sentinel, Net: "unix"}, &net.UnixAddr{Name: "@" + name, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if got := <-first; got != sentinel {
		t.Errorf("the host was dialled: the first connection is %q, want %q", got, sentinel)
	}
}
