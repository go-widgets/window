// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package tab

import "testing"

func TestInitialScheme(t *testing.T) {
	for _, c := range []struct {
		dark, light bool
		want        scheme
	}{
		{dark: true, want: scheme{dark: true, known: true}},
		{light: true, want: scheme{known: true}},
		{want: scheme{}},
	} {
		if got := initialScheme(c.dark, c.light); got != c.want {
			t.Errorf("initialScheme(%v, %v) = %+v, want %+v", c.dark, c.light, got, c.want)
		}
	}
}

func TestChangedScheme(t *testing.T) {
	if got, want := changedScheme(true), (scheme{dark: true, known: true}); got != want {
		t.Errorf("changedScheme(true) = %+v, want %+v", got, want)
	}
	if got, want := changedScheme(false), (scheme{known: true}); got != want {
		t.Errorf("changedScheme(false) = %+v, want %+v", got, want)
	}
}
