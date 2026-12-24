// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package damage

import (
	"testing"

	"github.com/go-widgets/painter"
	"github.com/go-widgets/toolkit"
	"github.com/go-widgets/toolkit/scene"
)

// An idle HostRoot draws nothing; after All it draws the whole surface again,
// and its widgets with it.
func TestAllRedrawsAnIdleHostRoot(t *testing.T) {
	root := scene.NewHostRoot(toolkit.NewLabel("x"))
	full := toolkit.Rect{W: 8, H: 8}
	p := painter.NewPixelPainter(make([]byte, 4*8*8), 8, 8)
	root.SetBounds(full)
	root.RenderDamaged(p, toolkit.DefaultDark())
	if rects := root.RenderDamaged(p, toolkit.DefaultDark()); len(rects) != 0 {
		t.Fatalf("an idle root drew %v", rects)
	}
	All(root)
	rects := root.RenderDamaged(p, toolkit.DefaultDark())
	if len(rects) != 1 || rects[0] != full {
		t.Errorf("after All the root drew %v, want %v", rects, full)
	}
}

func TestAllLeavesOtherRootsAlone(t *testing.T) {
	for name, root := range map[string]toolkit.Widget{"a widget": toolkit.NewLabel("x"), "no root": nil} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("All on %s: %v", name, r)
				}
			}()
			All(root)
		}()
	}
}
