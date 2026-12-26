// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

//go:build linux

package window

import (
	"errors"

	"github.com/go-widgets/android"
	"github.com/go-widgets/toolkit"
)

// The Android host back-end, as Open hands it out. It is built on every Linux,
// android included, because the host is reached over a socket: that is what
// lets it be tested where there is no Android.

// androidBackend adds the AppearanceReader capability to the host client, and
// keeps every other capability the client has.
type androidBackend struct{ *android.Client }

var (
	_ Backend          = androidBackend{}
	_ AppearanceReader = androidBackend{}
)

var errNoAndroidFont = errors.New("window: the Android host hands no font file over")

// openAndroidHost dials the host application that spawned the process.
func openAndroidHost(cfg Config) (Backend, error) {
	if err := refuseHideOnClose(cfg, "Android"); err != nil {
		return nil, err
	}
	theme := cfg.Theme
	if theme == nil {
		theme = toolkit.DefaultDark()
	}
	c, err := android.Dial(cfg.Title, theme)
	if err != nil {
		return nil, err
	}
	return androidBackend{c}, nil
}

// Appearance implements [AppearanceReader] from the system setting the host
// last announced. A host that announced none reads Unknown. There is no accent
// colour. A change repaints the whole window, so asking from Draw is enough.
func (b androidBackend) Appearance() Appearance {
	switch b.ColorScheme() {
	case android.ColorSchemeDark:
		return Appearance{Dark: true}
	case android.ColorSchemeLight:
		return Appearance{}
	}
	return Appearance{Unknown: true}
}

// SystemFontTTF implements [AppearanceReader]: the host hands no font file
// over.
func (b androidBackend) SystemFontTTF() ([]byte, error) { return nil, errNoAndroidFont }
