// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

import (
	"math"
	"testing"
)

func TestFitHeightRoundsUpAndClamps(t *testing.T) {
	for _, c := range []struct {
		pref, lo, hi float64
		want         int
	}{
		{212.2, 0, 0, 213},        // rounded up: nothing is clipped
		{212, 0, 0, 212},          // exact stays
		{50, 100, 0, 100},         // lower bound
		{50.5, 100.2, 0, 101},     // a fractional bound is rounded up too
		{900, 0, 800, 800},        // upper bound
		{900, 0, 800.9, 800},      // a fractional cap is rounded down: it must not be exceeded
		{0, 100, 800, 0},          // no opinion
		{-4, 100, 800, 0},         // negative: no opinion
		{math.NaN(), 0, 800, 0},   // not a number: no opinion
		{math.Inf(1), 0, 800, 0},  // infinite: no opinion
		{math.Inf(-1), 0, 800, 0}, // infinite: no opinion
		{300, 100, 800, 300},      // inside the bounds
		{300, 0, 0, 300},          // no bounds
	} {
		if got := FitHeight(c.pref, c.lo, c.hi); got != c.want {
			t.Errorf("FitHeight(%v, %v, %v) = %d, want %d", c.pref, c.lo, c.hi, got, c.want)
		}
	}
}

func TestLogicalWidthDividesByTheScale(t *testing.T) {
	for _, c := range []struct {
		px    int
		scale float64
		want  float64
	}{
		{960, 2, 480}, {480, 1, 480}, {721, 1.5, 721.0 / 1.5}, {480, 0, 0}, {480, -2, 0},
	} {
		if got := LogicalWidth(c.px, c.scale); got != c.want {
			t.Errorf("LogicalWidth(%d, %v) = %v, want %v", c.px, c.scale, got, c.want)
		}
	}
}

func TestWholePointsRoundsToNearest(t *testing.T) {
	for in, want := range map[float64]int{479.6: 480, 480.4: 480, 480.5: 481, 0: 0} {
		if got := WholePoints(in); got != want {
			t.Errorf("WholePoints(%v) = %d, want %d", in, got, want)
		}
	}
}
