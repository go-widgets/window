// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build !android

package window

import (
	"errors"
	"testing"
	"time"

	"github.com/go-widgets/window/internal/gtk"
)

// The GTK4 back-end reads the portal through its own cache, and every copy of
// the backend value shares it. No display is needed to ask.
func TestGTKBackendReadsThePortal(t *testing.T) {
	b := gtkBackend{portal: &portalConn{}}
	b.portal.cached, b.portal.at = Appearance{Dark: true}, time.Now()
	copied := b
	if got := copied.Appearance(); got != (Appearance{Dark: true}) {
		t.Errorf("Appearance = %+v, want the cached dark reading", got)
	}
	b.portal.at = time.Time{}                           // stale
	b.portal.tried, b.portal.triedAt = true, time.Now() // and no bus
	if got := copied.Appearance(); got != (Appearance{Unknown: true}) {
		t.Errorf("Appearance without a bus = %+v, want unknown", got)
	}
	if _, err := b.SystemFontTTF(); !errors.Is(err, errNoSystemFont) {
		t.Errorf("SystemFontTTF error = %v, want the explanation", err)
	}
}

// The GTK4 window's Close closes its portal connection. No display is needed to
// close a window that was never opened.
func TestGTKBackendCloseClosesThePortal(t *testing.T) {
	b := gtkBackend{Window: &gtk.Window{}, portal: &portalConn{}}
	if err := b.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !b.portal.closed {
		t.Error("the portal outlived the window")
	}
}
