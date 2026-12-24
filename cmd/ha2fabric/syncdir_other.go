// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

//go:build !windows

package main

import "os"

// syncDir makes the directory's entries durable.
func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // the store's directory
	if err != nil {
		return err
	}
	serr := d.Sync()
	if cerr := d.Close(); serr == nil {
		serr = cerr
	}
	return serr
}
