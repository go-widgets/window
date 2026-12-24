// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package wasmbox

// ended reports whether the session whose done channel this is has been shut
// down. A compositor may still have a message in flight then, and acting on one
// would post for a window that is gone.
func ended(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}
