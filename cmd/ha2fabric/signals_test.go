// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"os"
	"os/signal"
	"runtime"
	"slices"
	"syscall"
	"testing"
)

// TestStopSignals: a closed terminal's SIGHUP is an orderly stop, unless the
// daemon was started with it ignored, as nohup does.
func TestStopSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGHUP on Windows")
	}
	if got := stopSignals(); !slices.Equal(got, []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}) {
		t.Errorf("%v", got)
	}
	signal.Ignore(syscall.SIGHUP)
	defer signal.Reset(syscall.SIGHUP)
	if got := stopSignals(); slices.Contains(got, os.Signal(syscall.SIGHUP)) {
		t.Errorf("with SIGHUP ignored: %v", got)
	}
}
