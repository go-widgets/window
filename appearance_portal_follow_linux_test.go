// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build linux

package window

import (
	"testing"

	"github.com/go-widgets/window/internal/wayland"
)

// The Wayland window's Close closes its portal connection.
func TestWaylandCloseClosesThePortal(t *testing.T) {
	cli, srv := socketPairWin(t)
	defer srv.Close()
	closeReq := make(chan struct{})
	defer close(closeReq)
	go quietCompositor(t, &srvConn{c: srv}, closeReq)

	w, err := newWaylandWindow(wayland.New(cli), Config{Title: "close", Width: 96, Height: 64})
	if err != nil {
		t.Fatalf("newWaylandWindow: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !w.portal.closed {
		t.Error("the portal outlived the window")
	}
}
