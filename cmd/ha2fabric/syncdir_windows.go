// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

// syncDir is a no-op on Windows: a directory opened for reading cannot be
// flushed there (FlushFileBuffers answers access denied), and the add-on
// ships for Linux only. It keeps the package's tests running on Windows.
func syncDir(string) error { return nil }
