// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

//go:build !windows

package main

import "syscall"

// platformErrnos are the codes beside passingErrnos' that only one platform
// has.
var platformErrnos []syscall.Errno
