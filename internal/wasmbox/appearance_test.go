// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package wasmbox

import "testing"

// schemes are the values of `color_scheme` a compositor, old or new, can send.
var schemes = []struct {
	name  string
	value any
	want  ColorScheme
}{
	{"dark", "dark", SchemeDark},
	{"light", "light", SchemeLight},
	{"absent", nil, SchemeUnknown},
	{"empty", "", SchemeUnknown},
	{"another value", "sepia", SchemeUnknown},
	{"another case", "Dark", SchemeUnknown},
	{"a number", 1, SchemeUnknown},
	{"a boolean", true, SchemeUnknown},
}

func TestDecodeAppearance(t *testing.T) {
	for _, c := range schemes {
		got, err := DecodeAppearance(map[string]any{"type": KindAppearance, "color_scheme": c.value})
		if err != nil || got != c.want {
			t.Errorf("%s: DecodeAppearance = %v, %v, want %v", c.name, got, err, c.want)
		}
	}
	if got, err := DecodeAppearance(map[string]any{"type": KindWelcome, "color_scheme": "dark"}); err == nil || got != SchemeUnknown {
		t.Errorf("another message decoded as %v, %v", got, err)
	}
}

func TestDecodeWelcomeColorScheme(t *testing.T) {
	for _, c := range schemes {
		w, err := DecodeWelcome(map[string]any{"type": KindWelcome, "window_id": 1, "color_scheme": c.value})
		if err != nil || w.ColorScheme != c.want || w.WindowID != 1 {
			t.Errorf("%s: DecodeWelcome = %+v, %v, want scheme %v", c.name, w, err, c.want)
		}
	}
}

func TestColorSchemeDarkKnown(t *testing.T) {
	for _, c := range []struct {
		s           ColorScheme
		dark, known bool
	}{
		{SchemeUnknown, false, false},
		{SchemeDark, true, true},
		{SchemeLight, false, true},
		{ColorScheme(9), false, false},
	} {
		if dark, known := c.s.DarkKnown(); dark != c.dark || known != c.known {
			t.Errorf("%v.DarkKnown() = %v, %v, want %v, %v", c.s, dark, known, c.dark, c.known)
		}
	}
}

// FuzzDecodeAppearance: whatever string arrives, only the two agreed words name
// a mode.
func FuzzDecodeAppearance(f *testing.F) {
	for _, s := range []string{"dark", "light", "", "Dark", "dark\x00", "no-preference"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := DecodeAppearance(map[string]any{"type": KindAppearance, "color_scheme": s})
		if err != nil {
			t.Fatal(err)
		}
		if _, known := got.DarkKnown(); known != (s == "dark" || s == "light") {
			t.Errorf("%q decoded as %v", s, got)
		}
	})
}
