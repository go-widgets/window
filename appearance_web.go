// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

// webAppearance is the Appearance of a web back-end, from what it knows of the
// colour scheme: a browser or a compositor publishes neither an accent colour
// nor a font file. It is untagged so that it is tested off the browser.
func webAppearance(dark, known bool) Appearance {
	return Appearance{Dark: dark && known, Unknown: !known}
}
