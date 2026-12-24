// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

// Package damage asks a retained root to draw again from scratch.
package damage

import "github.com/go-widgets/toolkit"

// retained is a root that redraws only what it was told changed:
// toolkit/scene.HostRoot.
type retained interface {
	Invalidate(toolkit.Widget)
	Children() []toolkit.Widget
}

// All damages the whole of a retained root, so that its next frame draws every
// widget again: a change the tree was not told about, like the system's colour
// scheme, then reaches a widget that reads it while it draws. Any other root is
// left alone.
func All(root toolkit.Widget) {
	r, ok := root.(retained)
	if !ok {
		return
	}
	for _, c := range r.Children() {
		r.Invalidate(c)
	}
}
