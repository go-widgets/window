// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build darwin

package cocoa

import (
	"testing"

	"github.com/ebitengine/purego/objc"
)

func TestPackSizeRoundTrips(t *testing.T) {
	for _, c := range [][2]int{{1, 1}, {480, 212}, {1 << 20, 7}} {
		w, h := unpackSize(packSize(c[0], c[1]))
		if w != c[0] || h != c[1] {
			t.Errorf("round trip of %v gave %dx%d", c, w, h)
		}
		if packSize(c[0], c[1]) == 0 {
			t.Errorf("%v packs to the reserved zero", c)
		}
	}
}

func TestTakeSizeNeedsAPendingSizeAndAWindow(t *testing.T) {
	if w, h, ok := takeSize(packSize(480, 212), 7); !ok || w != 480 || h != 212 {
		t.Errorf("a pending size on a window gave %d,%d,%v", w, h, ok)
	}
	if _, _, ok := takeSize(0, 7); ok {
		t.Error("nothing pending was taken for a size")
	}
	if _, _, ok := takeSize(packSize(480, 212), 0); ok {
		t.Error("a size was taken for a window that does not exist")
	}
}

func TestApplySizeResizesOnlyWhenThereIsSomethingToApply(t *testing.T) {
	old := resizeKeepingTop
	t.Cleanup(func() { resizeKeepingTop = old })
	var got [][3]int
	resizeKeepingTop = func(win objc.ID, w, h int) { got = append(got, [3]int{int(win), w, h}) }

	var w Window
	w.applySize() // nothing pending, no window
	w.win = 7
	w.applySize() // a window, nothing pending
	w.win = 0
	w.wantSize.Store(packSize(480, 212))
	w.applySize() // pending, no window
	if len(got) != 0 {
		t.Fatalf("resized with nothing to apply: %v", got)
	}
	w.win = 7
	w.wantSize.Store(packSize(480, 212))
	w.applySize()
	if len(got) != 1 || got[0] != [3]int{7, 480, 212} {
		t.Fatalf("applied %v, want one resize of window 7 to 480x212", got)
	}
	w.applySize() // the pending size was consumed
	if len(got) != 1 {
		t.Errorf("a consumed size was applied again: %v", got)
	}
}

func TestAnchoredTopLeftKeepsTheTopEdge(t *testing.T) {
	old := nsRect{Origin: nsPoint{X: 100, Y: 200}, Size: nsSize{W: 480, H: 300}}
	got := anchoredTopLeft(old)
	if got.X != 100 || got.Y != 500 {
		t.Fatalf("top-left = %v, want {100 500}", got)
	}
}

func TestSetContentSizeRefusesANonSize(t *testing.T) {
	var w Window
	for _, c := range [][2]int{{0, 10}, {10, 0}, {-1, 5}, {1<<30 + 1, 5}, {5, 1<<30 + 1}} {
		// refused as a size, not as a closed window: the check comes first
		if err := w.SetContentSize(c[0], c[1]); err == nil || err == ErrClosed {
			t.Errorf("%v gave %v, want a refusal of the size itself", c, err)
		}
	}
	if err := w.SetContentSize(1<<30, 1<<30); err != ErrClosed {
		t.Errorf("the largest size was refused as a size: %v", err)
	}
	if err := w.SetContentSize(10, 10); err != ErrClosed {
		t.Errorf("window without a view: err = %v, want ErrClosed", err)
	}
}
