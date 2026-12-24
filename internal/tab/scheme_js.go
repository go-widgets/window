// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build js && wasm

package tab

import "syscall/js"

// watchScheme reads prefers-color-scheme and follows it, calling changed after
// each change. It returns what stops following: the listener removed and its
// js.Func released. Without matchMedia it does nothing, and the mode stays
// unknown.
func watchScheme(set func(scheme), changed func()) (stop func()) {
	stop = func() {}
	if js.Global().Get("matchMedia").Type() != js.TypeFunction {
		return stop
	}
	dark := js.Global().Call("matchMedia", queryDark)
	light := js.Global().Call("matchMedia", queryLight)
	set(initialScheme(dark.Get("matches").Truthy(), light.Get("matches").Truthy()))
	// An old MediaQueryList is not an EventTarget: the first reading stands.
	if dark.Get("addEventListener").Type() != js.TypeFunction {
		return stop
	}
	listener := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			set(changedScheme(args[0].Get("matches").Truthy()))
			changed()
		}
		return nil
	})
	dark.Call("addEventListener", "change", listener)
	return func() {
		dark.Call("removeEventListener", "change", listener)
		listener.Release()
	}
}
