// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import "os"

// syncDir only checks that dir is there on Windows: a directory opened
// for reading cannot be flushed there (FlushFileBuffers answers access
// denied), and the add-on ships for Linux only. It keeps the package's
// tests running on Windows.
func syncDir(dir string) error {
	_, err := os.Stat(dir)
	return err
}
