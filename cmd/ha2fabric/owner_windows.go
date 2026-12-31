// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import "io/fs"

// fileOwner is unknown on Windows, which has no uids.
func fileOwner(fs.FileInfo) (uid int, ok bool) { return 0, false }
