// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package datadir_test

import (
	"errors"
	"path/filepath"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/datadir"
)

// TestLock: one holder at a time, and a lock that cannot be taken is told apart
// from one that is held.
func TestLock(t *testing.T) {
	store := filepath.Join(t.TempDir(), "a.db")
	release, err := datadir.Lock(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := datadir.Lock(store); !errors.Is(err, datadir.ErrInUse) {
		t.Fatalf("a second holder: %v", err)
	}
	other, err := datadir.Lock(store + "2")
	if err != nil {
		t.Fatalf("another store beside it: %v", err)
	}
	other()
	release()
	if release, err = datadir.Lock(store); err != nil {
		t.Fatalf("after the release: %v", err)
	}
	release()
	if _, err := datadir.Lock(filepath.Join(store, "no", "a.db")); err == nil || errors.Is(err, datadir.ErrInUse) {
		t.Fatalf("no directory: %v", err)
	}
}
