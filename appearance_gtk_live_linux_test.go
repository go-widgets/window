// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build integration && linux && !android

package window

import (
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// switchingPortal is a stub portal whose colour scheme can be changed while it
// is being served.
type switchingPortal struct{ scheme *atomic.Uint32 }

func (s switchingPortal) Read(ns, key string) (dbus.Variant, *dbus.Error) {
	return stubPortal{scheme: s.scheme.Load()}.Read(ns, key)
}

// The GTK4 back-end as Open returns it, on a real display and a real session
// bus: dark at start, then light without reopening. The portal is a stub.
// GTK_REQUIRE_APPEARANCE=1 (the CI lane) turns a skip into a failure.
func TestGTKBackendAppearance(t *testing.T) {
	// A skip inside sessionBus is a silent pass where the lane promises a run.
	if os.Getenv("GTK_REQUIRE_APPEARANCE") != "" {
		defer func() {
			if t.Skipped() {
				t.Error("skipped where GTK_REQUIRE_APPEARANCE demands a run")
			}
		}()
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("GO_WIDGETS_GTK", "1")
	conn := sessionBus(t)
	scheme := &atomic.Uint32{}
	scheme.Store(1) // prefer dark
	servePortal(t, conn, 1)
	if err := conn.Export(switchingPortal{scheme}, dbus.ObjectPath(portalPath), portalSettings); err != nil {
		t.Fatalf("export: %v", err)
	}

	b, err := Open(Config{Title: "appearance", Width: 200, Height: 100})
	if err != nil {
		t.Skipf("open: %v", err)
	}
	defer b.Close()
	if _, ok := b.(gtkBackend); !ok {
		t.Skipf("Open returned %T, not the GTK4 back-end", b)
	}
	ar, ok := b.(AppearanceReader)
	if !ok {
		t.Fatal("the GTK4 back-end does not implement AppearanceReader")
	}

	if got := ar.Appearance(); !got.Dark || got.Unknown {
		t.Fatalf("at start: %+v, want dark", got)
	}
	scheme.Store(2) // prefer light
	time.Sleep(2 * appearanceCacheFor)
	if got := ar.Appearance(); got.Dark || got.Unknown {
		t.Errorf("after the switch: %+v, want light", got)
	}
	scheme.Store(0) // no preference
	time.Sleep(2 * appearanceCacheFor)
	if got := ar.Appearance(); got.Dark || !got.Unknown {
		t.Errorf("with no preference: %+v, want unknown", got)
	}
}
