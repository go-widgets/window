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

// A failed dial is a nil Backend, not one holding a nil client.
func TestOpenAndroidHostWithoutAHost(t *testing.T) {
	t.Setenv(android.EnvSocket, "")
	if b, err := openAndroidHost(Config{}); err == nil || b != nil {
		t.Errorf("no host: %v, %v", b, err)
	}
}
