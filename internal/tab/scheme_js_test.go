// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build js && wasm

package tab

import (
	"syscall/js"
	"testing"

	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/toolkit/scene"
)

// fakePage gives the runtime the document and the two media queries of a page
// that prefers light, and remembers the dark query's listener.
func fakePage(t *testing.T) (listener *js.Value) {
	t.Helper()
	listener = new(js.Value)
	*listener = js.Null()
	object := func() js.Value { return js.Global().Get("Object").New() }
	var funcs []js.Func
	fn := func(f func(args []js.Value) any) js.Func {
		v := js.FuncOf(func(_ js.Value, args []js.Value) any { return f(args) })
		funcs = append(funcs, v)
		return v
	}
	query := func(matches bool, remember bool) js.Value {
		q := object()
		q.Set("matches", matches)
		q.Set("addEventListener", fn(func(args []js.Value) any {
			if remember && args[0].String() == "change" {
				*listener = args[1]
			}
			return nil
		}))
		q.Set("removeEventListener", fn(func(args []js.Value) any {
			if remember && args[0].String() == "change" && args[1].Equal(*listener) {
				*listener = js.Null()
			}
			return nil
		}))
		return q
	}
	dark, light := query(false, true), query(true, false)
	document := object()
	document.Set("getElementById", fn(func([]js.Value) any { return object() }))
	oldDocument, oldMatch := js.Global().Get("document"), js.Global().Get("matchMedia")
	js.Global().Set("document", document)
	js.Global().Set("matchMedia", fn(func(args []js.Value) any {
		if args[0].String() == queryDark {
			return dark
		}
		return light
	}))
	t.Cleanup(func() {
		js.Global().Set("document", oldDocument)
		js.Global().Set("matchMedia", oldMatch)
		for _, f := range funcs {
			f.Release()
		}
	})
	return listener
}

// The tab reads the scheme at Open, follows it, redraws an idle HostRoot on a
// switch, and removes its listener at Close.
func TestColorSchemeFollowedUntilClose(t *testing.T) {
	listener := fakePage(t)
	b, err := Open("", 8, 8, toolkit.DefaultDark())
	if err != nil {
		t.Fatal(err)
	}
	if dark, known := b.ColorScheme(); dark || !known {
		t.Fatalf("at Open: dark %v known %v, want a known light", dark, known)
	}
	if !listener.Truthy() {
		t.Fatal("no change listener")
	}
	change := func(dark bool) { listener.Invoke(map[string]any{"matches": dark}) }
	change(false) // before Run there is no tree to redraw

	root := scene.NewHostRoot(toolkit.NewLabel("x"))
	tree := NewTree(root, 8, 8, toolkit.DefaultDark())
	frames := 0
	tree.RepaintWith(func() { frames++ })
	b.tree.Store(tree)
	buf := make([]byte, 4*8*8)
	tree.Draw(buf)
	clear(buf)
	tree.Draw(buf)
	if buf[3] != 0 {
		t.Fatal("an idle HostRoot drew")
	}

	change(true)
	if dark, known := b.ColorScheme(); !dark || !known {
		t.Errorf("after the switch: dark %v known %v", dark, known)
	}
	if frames != 1 {
		t.Errorf("%d frames asked for, want 1", frames)
	}
	tree.Draw(buf)
	if buf[3] == 0 {
		t.Error("the switch left the idle HostRoot undrawn")
	}

	b.Close()
	b.Close()
	if listener.Truthy() {
		t.Error("Close left the listener on the media query")
	}
}
