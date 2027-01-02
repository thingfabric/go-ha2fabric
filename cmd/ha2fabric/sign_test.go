// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/config"
)

// askLive runs --live on sock.
func askLive(t *testing.T, sock string) (code int, line string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code = run(context.Background(), []string{"--live"}, config.MapEnv(map[string]string{"BACKUP_SOCKET": sock}), &stdout, &stderr)
	return code, strings.TrimSpace(stderr.String())
}

// TestLiveWithoutASocket: a daemon whose local socket cannot be opened runs on,
// and --live says so as long as it does: a watchdog does not restart a bridge
// that works.
func TestLiveWithoutASocket(t *testing.T) {
	m, web := startsEnv(t, nil)
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(notADir, "d.sock")
	m["BACKUP_SOCKET"] = sock
	if code, line := askLive(t, sock); code != 1 || line != healthUnreached {
		t.Fatalf("without a daemon: %d %q", code, line)
	}
	d := startDaemon(t, config.MapEnv(m), web)
	d.eventually("a sign of life", func() bool {
		code, line := askLive(t, sock)
		return code == 0 && line == healthNoSocket
	})
	if st := d.status("/api/v1/node/status"); !st.warned(warningListenerFailed, "the local socket ") {
		t.Errorf("no warning: %+v", st)
	}
	d.stop()
	if code, line := askLive(t, sock); code != 1 || line != healthUnreached {
		t.Fatalf("after the stop: %d %q", code, line)
	}
}

// TestSign: an old sign, one of a daemon that hangs or was killed, is none, nor
// is anything but a file.
func TestSign(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	if signed(path) {
		t.Error("signed without a file")
	}
	if err := renewSign(path); err != nil || !signed(path) {
		t.Fatalf("a new sign: %v", err)
	}
	old := time.Now().Add(-2 * signAge)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if signed(path) {
		t.Error("an old sign counts")
	}
	if err := renewSign(path); err != nil || !signed(path) {
		t.Fatalf("a renewed sign: %v", err)
	}
	if runtime.GOOS == "windows" {
		return // a symbolic link needs a privilege there
	}
	link := path + "-link"
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if signed(link) || renewSign(link) == nil {
		t.Error("a symbolic link counts as a sign")
	}
}
