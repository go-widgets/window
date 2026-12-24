// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build js && wasm

package wasmbox

import (
	"syscall/js"
	"testing"

	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/toolkit/scene"
)

// testClient is a welcomed-size client on a port that counts its posts.
func testClient(t *testing.T, posted *int) (*Client, js.Value) {
	t.Helper()
	post := js.FuncOf(func(js.Value, []js.Value) any { *posted++; return nil })
	t.Cleanup(post.Release)
	port := js.Global().Get("Object").New()
	port.Set("postMessage", post)
	c := &Client{
		w: 4, h: 4, theme: toolkit.DefaultDark(), buf: make([]byte, 64),
		welcomeCh: make(chan Welcome, 1), done: make(chan struct{}),
	}
	c.sab = js.Global().Get("SharedArrayBuffer").New(64)
	c.sabU8 = js.Global().Get("Uint8Array").New(c.sab)
	c.swapPort(port)
	return c, port
}

// The mode the compositor states in `welcome` is the client's from the start.
func TestWelcomeColorScheme(t *testing.T) {
	posted := 0
	c, _ := testClient(t, &posted)
	defer c.Close()
	c.dispatch(js.ValueOf(map[string]any{
		"type": KindWelcome, "window_id": 1, "color_scheme": "dark",
	}))
	if dark, known := c.ColorScheme(); !dark || !known {
		t.Errorf("after welcome: dark %v known %v", dark, known)
	}
}

// A switch draws an idle retained root again and commits the frame.
func TestAppearanceRedrawsIdleHostRoot(t *testing.T) {
	posted := 0
	c, _ := testClient(t, &posted)
	defer c.Close()
	c.windowID = 1
	c.root = scene.NewHostRoot(toolkit.NewLabel("x"))
	c.dmg = c.root.(damageRenderer)
	c.frame()
	before := posted
	c.frame()
	if posted != before {
		t.Fatalf("an idle HostRoot committed %d frames", posted-before)
	}
	c.dispatch(js.ValueOf(map[string]any{"type": KindAppearance, "color_scheme": "dark"}))
	if posted != before+1 {
		t.Errorf("the switch committed %d frames, want 1", posted-before)
	}
	// So does a later welcome stating another mode, and only another one.
	for range 2 {
		c.dispatch(js.ValueOf(map[string]any{
			"type": KindWelcome, "window_id": 1, "color_scheme": "light",
		}))
	}
	if posted != before+2 {
		t.Errorf("two welcomes committed %d frames, want 1", posted-before-1)
	}
}

// A compositor can still send after `closed` or after Close: through the port,
// whose callback has been released by then, or through `self` into dispatch.
// Neither may post anything or change what the client knows.
func TestLateMessageAfterClose(t *testing.T) {
	for _, end := range []string{"Close", "closed"} {
		posted := 0
		post := js.FuncOf(func(js.Value, []js.Value) any { posted++; return nil })
		defer post.Release()
		port := js.Global().Get("Object").New()
		port.Set("postMessage", post)

		c := &Client{
			w: 4, h: 4, theme: toolkit.DefaultDark(), buf: make([]byte, 64),
			welcomeCh: make(chan Welcome, 1), done: make(chan struct{}),
		}
		c.sab = js.Global().Get("SharedArrayBuffer").New(64)
		c.sabU8 = js.Global().Get("Uint8Array").New(c.sab)
		c.swapPort(port)
		c.windowID = 1
		c.root = toolkit.NewLabel("x")

		message := func(fields map[string]any) js.Value {
			return js.ValueOf(map[string]any{"data": fields})
		}
		dark := map[string]any{"type": KindAppearance, "color_scheme": "dark"}
		light := map[string]any{"type": KindAppearance, "color_scheme": "light"}
		port.Get("onmessage").Invoke(message(dark))
		if c.scheme != SchemeDark || posted != 2 { // hello, then the frame
			t.Fatalf("%s: before the end: scheme %v, %d posts", end, c.scheme, posted)
		}

		// The reference a queued event would hold.
		queued := port.Get("onmessage")
		if end == "Close" {
			c.Close()
		} else {
			c.dispatch(js.ValueOf(map[string]any{"type": KindClosed}))
		}
		if port.Get("onmessage").Truthy() {
			t.Errorf("%s: the port still calls the released callback", end)
		}
		before := posted
		queued.Invoke(message(light)) // released: syscall/js logs and returns
		c.dispatch(js.ValueOf(light))
		c.dispatch(js.ValueOf(map[string]any{"type": KindWelcome, "window_id": 1}))
		c.dispatch(js.ValueOf(map[string]any{"type": KindInput, "window_id": 1,
			"event": map[string]any{"kind": "mousedown", "x": 1, "y": 1}}))
		c.dispatch(js.ValueOf(map[string]any{"type": KindClosed}))
		if posted != before || c.scheme != SchemeDark || len(c.welcomeCh) != 0 {
			t.Errorf("%s: after the end: %d more posts, scheme %v, %d welcomes",
				end, posted-before, c.scheme, len(c.welcomeCh))
		}
	}
}
