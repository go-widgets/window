// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

import "math"

// The helpers below are the unit conversions of a window that fits its content
// ([ContentSizer]): device pixels to logical points, and a preferred height to
// whole points inside bounds. They are the window layer's arithmetic, not
// layout: where anything goes inside the window stays with the toolkit.

// LogicalWidth is a width in device pixels expressed in logical points at the
// display scale (device pixels per point). A scale that is not positive answers
// zero.
func LogicalWidth(widthPx int, scale float64) float64 {
	if scale <= 0 {
		return 0
	}
	return float64(widthPx) / scale
}

// WholePoints rounds a logical size to the nearest whole point.
func WholePoints(v float64) int {
	return int(math.Round(v))
}

// FitHeight is the window height, in whole logical points, for a preferred
// height pref: rounded up so nothing is clipped, then held to [lo, hi]. A lo or
// hi that is not positive means no bound on that side. A pref that is not a
// number, is infinite or is not positive answers zero: "no opinion".
func FitHeight(pref, lo, hi float64) int {
	if math.IsNaN(pref) || math.IsInf(pref, 0) || pref <= 0 {
		return 0
	}
	h := math.Ceil(pref)
	if lo > 0 && h < lo {
		h = math.Ceil(lo)
	}
	if hi > 0 && h > hi {
		h = math.Floor(hi)
	}
	return int(h)
}
