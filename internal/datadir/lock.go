// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package datadir

import (
	"errors"
	"os"
)

// lockSuffix names the lock's file after the store it stands for; go-fabric's
// own instance lock is <store>.lock (go-fabric store/lock.go:37-41 at v0.52.0).
const lockSuffix = ".daemon.lock"

// ErrInUse is a [Lock] another daemon holds.
var ErrInUse = errors.New("another go-ha2fabric daemon uses this store")

// Lock takes the daemon's lock for the store at path, until the returned func
// runs or the process ends, however it ends. go-fabric locks a store when its
// node opens it; the daemon reads, repairs and cleans its files before that,
// and this lock keeps a second daemon from doing so beside a running one. The
// lock's file stays: removing one that another process may be opening would let
// two processes lock two files.
func Lock(path string) (release func(), err error) {
	f, err := os.OpenFile(path+lockSuffix, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // beside the daemon's own store
	if err != nil {
		return nil, err
	}
	held, err := lockFile(f)
	if err == nil && held {
		err = ErrInUse
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}
