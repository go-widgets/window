// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build darwin && integration

package cocoa

import (
	"testing"

	"github.com/go-macos/objc"
	"github.com/go-widgets/toolkit"
)

// SetContentSize must change the content area to the asked logical size and
// leave the window's TOP edge where it was: AppKit grows a frame from its
// bottom-left, so a naive setContentSize: slides the title bar.
func TestSetContentSizeResizesAndKeepsTheTopEdge(t *testing.T) {
	skipUnlessIntegration(t)

	var before, after nsRect
	var content nsRect
	callOnMain(func() {
		main, err := NewWithOptions(Options{Title: "content size", Width: 320, Height: 200, RenderScale: -1})
		if err != nil {
			t.Errorf("open: %v", err)
			return
		}
		defer func() { _ = main.Close() }()
		surf := toolkit.NewSurface(func() ([]byte, int, int) { return make([]byte, 320*200*4), 320, 200 })
		child, err := main.OpenChild(Options{Title: "fit", Width: 320, Height: 200, RenderScale: -1}, surf, nil)
		if err != nil {
			t.Errorf("open child: %v", err)
			return
		}
		before = objc.Send[nsRect](child.win, selFrame)
		if err := child.SetContentSize(320, 120); err != nil {
			t.Errorf("SetContentSize: %v", err)
			return
		}
		// performSelectorOnMainThread from the main thread is queued on the
		// run loop; take the half it would run, as the loop would.
		child.applySize()
		after = objc.Send[nsRect](child.win, selFrame)
		content = objc.Send[nsRect](child.view, selFrame)
	})
	if content.Size.W != 320 || content.Size.H != 120 {
		t.Errorf("content = %vx%v, want 320x120", content.Size.W, content.Size.H)
	}
	if got, want := after.Origin.Y+after.Size.H, before.Origin.Y+before.Size.H; got != want {
		t.Errorf("top edge moved: %v -> %v", want, got)
	}
}
