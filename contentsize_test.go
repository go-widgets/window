// Copyright (c) the go-widgets/window authors. All rights reserved.
//
// SPDX-License-Identifier: BSD-3-Clause

package window

import (
	"errors"
	"testing"
)

type plainTarget struct{}

func (plainTarget) String() string { return "plain" }

type sizerTarget struct{ w, h int }

func (s *sizerTarget) SetContentSize(w, h int) error { s.w, s.h = w, h; return nil }

func TestSetContentSizeWithoutCapabilityIsNotSupported(t *testing.T) {
	err := SetContentSize(plainTarget{}, 100, 50)
	if !errors.Is(err, ErrNotSupported) {
		t.Fatalf("err = %v, want ErrNotSupported", err)
	}
}

func TestSetContentSizeReachesTheCapability(t *testing.T) {
	s := &sizerTarget{}
	if err := SetContentSize(s, 480, 212); err != nil {
		t.Fatal(err)
	}
	if s.w != 480 || s.h != 212 {
		t.Fatalf("got %dx%d, want 480x212", s.w, s.h)
	}
}
