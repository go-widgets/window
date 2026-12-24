// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package wasmbox

import "testing"

func TestEnded(t *testing.T) {
	done := make(chan struct{})
	if ended(done) {
		t.Error("an open session reads as ended")
	}
	close(done)
	if !ended(done) || !ended(done) {
		t.Error("a shut down session reads as open")
	}
}
