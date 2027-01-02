// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import "syscall"

// platformErrnos are Winsock's own codes of a bind that can pass,
// WSAEADDRINUSE and WSAEADDRNOTAVAIL
// (learn.microsoft.com/windows/win32/winsock/windows-sockets-error-codes-2):
// package syscall's EADDRINUSE and EADDRNOTAVAIL are numbers of its own on
// Windows, which no call returns.
var platformErrnos = []syscall.Errno{10048, 10049}
