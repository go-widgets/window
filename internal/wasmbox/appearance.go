// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package wasmbox

import "fmt"

// KindAppearance is the compositor's message saying the system's colour scheme
// changed. The scheme also travels in `welcome`, both times in the optional
// string field `color_scheme`. A compositor that predates them sends neither.
const KindAppearance = "appearance"

// ColorScheme is the light/dark mode the compositor reports.
type ColorScheme uint8

const (
	// SchemeUnknown is the mode before the compositor has said anything, and
	// after it has said something that is neither "dark" nor "light".
	SchemeUnknown ColorScheme = iota
	SchemeDark
	SchemeLight
)

// decodeColorScheme reads a `color_scheme` value: absent, not a string or any
// other string is unknown.
func decodeColorScheme(v any) ColorScheme {
	switch toStr(v) {
	case "dark":
		return SchemeDark
	case "light":
		return SchemeLight
	}
	return SchemeUnknown
}

// DecodeAppearance parses an `appearance` message.
func DecodeAppearance(m map[string]any) (ColorScheme, error) {
	if k := MessageKind(m); k != KindAppearance {
		return SchemeUnknown, fmt.Errorf("wasmbox: want %q message, got %q", KindAppearance, k)
	}
	return decodeColorScheme(m["color_scheme"]), nil
}

// DarkKnown is the scheme as two questions: is it dark, and is it known at all.
func (s ColorScheme) DarkKnown() (dark, known bool) {
	return s == SchemeDark, s == SchemeDark || s == SchemeLight
}
