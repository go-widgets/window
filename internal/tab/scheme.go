// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package tab

// The two media queries of prefers-color-scheme (Media Queries Level 5). Its
// "light" also stands for "no active preference".
const (
	queryDark  = "(prefers-color-scheme: dark)"
	queryLight = "(prefers-color-scheme: light)"
)

// scheme is what the page's media queries have last said.
type scheme struct{ dark, known bool }

// initialScheme reads the first answers of the two queries. A browser that
// does not know the media feature matches neither, and its mode is unknown
// rather than light.
func initialScheme(dark, light bool) scheme {
	return scheme{dark: dark, known: dark || light}
}

// changedScheme is the mode after the dark query changed: a query that changes
// is a query the browser knows.
func changedScheme(dark bool) scheme { return scheme{dark: dark, known: true} }
