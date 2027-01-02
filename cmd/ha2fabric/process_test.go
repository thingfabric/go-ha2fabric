// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/config"
)

// processEnv carries the environment of a daemon in a process of its own.
const processEnv = "HA2FABRIC_TEST_DAEMON"

// TestDaemonProcess is the daemon of startProcess, no test.
func TestDaemonProcess(t *testing.T) {
	b := os.Getenv(processEnv)
	if b == "" {
		t.Skip("the daemon of another test's process")
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(b), &m); err != nil {
		t.Fatal(err)
	}
	os.Exit(run(context.Background(), nil, config.MapEnv(m), io.Discard, os.Stderr))
}

// startProcess runs the daemon in a process of its own until its web UI
// answers. kill ends it as a power failure does: with no step of its own.
func startProcess(t *testing.T, m map[string]string, web string) (d *daemon, kill func()) {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	d = newDaemon(t, web)
	c := exec.Command(os.Args[0], "-test.run=^TestDaemonProcess$") //nolint:gosec // this test's own binary
	c.Env = append(os.Environ(), processEnv+"="+string(b))
	c.Stderr = d.logs
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	kill = func() { _ = c.Process.Kill(); _ = c.Wait() }
	t.Cleanup(kill)
	d.eventually("the process answers", func() bool {
		code, body := d.call(http.MethodGet, "/api/v1/node/status", "")
		var st struct {
			CSRFToken string `json:"csrf_token"`
		}
		if code != http.StatusOK || json.Unmarshal(body, &st) != nil {
			return false
		}
		d.token = st.CSRFToken
		return true
	})
	return d, kill
}

// TestSecondDaemonChangesNothing: a daemon started on the store of a running one
// ends before it touches a file the first may be writing; after a kill the next
// one starts.
func TestSecondDaemonChangesNothing(t *testing.T) {
	m, web := startsEnv(t, nil)
	dir := filepath.Dir(m["STORE_PATH"])
	_, kill := startProcess(t, m, web)
	under := map[string]string{
		"nodes.json.tmp-1": "{", "passcode.json.tmp-2": "{", "selection.json.tmp-3": "{", "ha2fabric.db.snapshot.tmp-4": "{",
		"selection.json": "{damaged", "nodes.json": "{damaged",
	}
	for f, b := range under {
		write(t, filepath.Join(dir, f), b, 0o600)
	}
	second := map[string]string{}
	for k, v := range m {
		second[k] = v
	}
	second["WEB_LISTEN"], second["LISTEN"] = freePort(t, "tcp"), freePort(t, "udp")
	var logs safeBuffer
	if code := run(context.Background(), nil, config.MapEnv(second), io.Discard, &logs); code != 1 || !strings.Contains(logs.String(), "ha2fabric.in_use") {
		t.Errorf("exit %d\n%s", code, logs.String())
	}
	for f, b := range under {
		if now, err := os.ReadFile(filepath.Join(dir, f)); err != nil || string(now) != b {
			t.Errorf("%s: %q, %v", f, now, err)
		}
	}
	kill()
	d := startDaemon(t, config.MapEnv(m), web)
	d.stop()
}
