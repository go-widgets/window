// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

import "testing"

func TestWebAppearance(t *testing.T) {
	for _, c := range []struct {
		dark, known bool
		want        Appearance
	}{
		{dark: true, known: true, want: Appearance{Dark: true}},
		{dark: false, known: true, want: Appearance{}},
		{dark: false, known: false, want: Appearance{Unknown: true}},
		{dark: true, known: false, want: Appearance{Unknown: true}},
	} {
		if got := webAppearance(c.dark, c.known); got != c.want {
			t.Errorf("webAppearance(%v, %v) = %+v, want %+v", c.dark, c.known, got, c.want)
		}
	}
}
