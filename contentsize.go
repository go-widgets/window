// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

import "fmt"

// ContentSizer is an optional capability: resize an open window's content area
// after it was opened, so a window can fit its content as the content changes
// (a message appears, a page is swapped for a taller one).
//
// Sizes are LOGICAL points -- the same unit as [Config.Width] and
// [Config.Height] -- not device pixels, so the answer does not depend on the
// display's density. The window's top-left corner stays where it is; only the
// bottom and right edges move. The handler learns the new size through its
// usual Resize, in device pixels.
//
// It is safe from any goroutine and returns once the request is on its way to
// the window's own thread. Implemented by the macOS (Cocoa) back-end, for the
// main window and for windows opened with [Windows]; the other back-ends do not
// implement it and [SetContentSize] answers [ErrNotSupported] for them, so a
// caller falls back to the size the window was opened with.
type ContentSizer interface {
	SetContentSize(width, height int) error
}

// SetContentSize resizes target's content area to width by height logical
// points; see [ContentSizer]. target is a [Backend] or a [Child]. Something
// without the capability answers [ErrNotSupported].
func SetContentSize(target any, width, height int) error {
	if c, ok := target.(ContentSizer); ok {
		return c.SetContentSize(width, height)
	}
	return fmt.Errorf("%w: %v cannot resize its content", ErrNotSupported, target)
}
