// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// backupSocket is a socket path short enough for a Unix socket (104
// bytes on darwin), which t.TempDir's is not everywhere.
func backupSocket(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// Windows answers a Unix socket's refusals with its own codes
		// (WSAECONNREFUSED, WSAENETDOWN); the add-on runs on Linux.
		t.Skip("Unix-socket hook on Windows")
	}
	dir, err := os.MkdirTemp("", "h2f")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "b", "backup.sock")
}

// hook runs ha2fabric --backup <what> against sock.
func hook(t *testing.T, what, sock string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = run(context.Background(), []string{"--backup", what, "--backup-socket", sock}, config.MapEnv(nil), &o, &e)
	return code, o.String(), e.String()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// TestHotBackup runs the daemon with BACKUP_SOCKET and SNAPSHOT_ON_STOP
// and drives #104's cycle: the pre-backup hook writes a snapshot of the
// configured node's store and of a registry node's, the post-backup hook
// removes them, the stop writes them again, and a start on a directory
// whose live stores are gone — a restore — adopts them, with the
// endpoint numbers of the backup moment.
func TestHotBackup(t *testing.T) {
	srv := hatest.New(t)
	dir := t.TempDir()
	web := freePort(t, "tcp")
	sock := backupSocket(t)
	env := config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(dir, "ha2fabric.db"),
		"LISTEN": freePort(t, "udp"), "WEB_LISTEN": web, "WEB_ADMIN": "true", "NODE_LIMIT": "1", "LOG_LEVEL": "debug",
		"BACKUP_SOCKET": sock, "SNAPSHOT_ON_STOP": "true",
	})
	d := startDaemon(t, env, web)
	var before []int
	d.eventually("the configured node serves the fixtures", func() bool {
		before, _ = d.endpointIDs("/api/v1/node")
		return len(before) > 0
	})
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)

	snapshots := []string{"ha2fabric-alexa.db.snapshot", "ha2fabric.db.snapshot"}
	code, out, errOut := hook(t, "snapshot", sock)
	if code != 0 {
		t.Fatalf("snapshot hook: exit %d: %s\n%s", code, errOut, d.logs.String())
	}
	var reply backupReply
	if err := json.Unmarshal([]byte(out), &reply); err != nil || !slices.Equal(reply.Files, snapshots) {
		t.Fatalf("snapshot hook answered %q (%v), want %v", out, err, snapshots)
	}
	for _, name := range snapshots {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil || st.Size() == 0 || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v, %v", name, st, err)
		}
	}
	if code, _, errOut := hook(t, "remove", sock); code != 0 {
		t.Fatalf("remove hook: exit %d: %s", code, errOut)
	}
	for _, name := range snapshots {
		if exists(filepath.Join(dir, name)) {
			t.Fatalf("%s left after the remove hook", name)
		}
	}
	logs := d.logs.String()
	for _, line := range []string{"msg=ha2fabric.backup.snapshot ", "msg=ha2fabric.backup.removed "} {
		if !strings.Contains(logs, line) {
			t.Fatalf("no %s line\n%s", line, logs)
		}
	}

	// The stop: the snapshots are written again, and the socket is gone.
	d.stop()
	for _, name := range snapshots {
		if !exists(filepath.Join(dir, name)) {
			t.Fatalf("%s not written at the stop\n%s", name, d.logs.String())
		}
	}
	if exists(sock) {
		t.Fatal("the socket outlived the daemon")
	}
	// A post-backup hook after the daemon stopped leaves them.
	if code, _, errOut := hook(t, "remove", sock); code != 0 || !strings.Contains(errOut, hookLeft) {
		t.Fatalf("remove hook without a daemon: exit %d: %s", code, errOut)
	}

	// A restore: the backup holds the snapshots, not the live stores.
	for _, name := range []string{"ha2fabric.db", "ha2fabric-alexa.db"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	d = startDaemon(t, env, web)
	logs = d.logs.String()
	if strings.Count(logs, "msg=ha2fabric.backup.adopted ") != 2 {
		t.Fatalf("not two adopted lines\n%s", logs)
	}
	if l := d.nodes(); len(l.Nodes) != 2 {
		t.Fatalf("nodes after the restore: %+v", l)
	}
	var after []int
	d.eventually("the fixtures' endpoints come back", func() bool {
		after, _ = d.endpointIDs("/api/v1/node")
		return len(after) == len(before)
	})
	slices.Sort(before)
	slices.Sort(after)
	if !slices.Equal(before, after) {
		t.Fatalf("endpoint numbers after the restore %v, want %v", after, before)
	}
	for _, name := range snapshots {
		if exists(filepath.Join(dir, name)) {
			t.Fatalf("%s left after its adoption", name)
		}
	}
	// A delete takes the node's snapshot with its store.
	if code, _, errOut := hook(t, "snapshot", sock); code != 0 {
		t.Fatalf("snapshot hook: exit %d: %s", code, errOut)
	}
	d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusNoContent)
	if exists(filepath.Join(dir, "ha2fabric-alexa.db.snapshot")) {
		t.Fatal("the deleted node's snapshot is left")
	}
	// An erase takes the node's snapshot with its store.
	d.want(http.MethodPost, "/api/v1/node/maintenance/erase", eraseBody, http.StatusNoContent)
	if exists(filepath.Join(dir, "ha2fabric.db.snapshot")) {
		t.Fatal("the erased node's snapshot is left")
	}
	d.stop()
}

// TestBackupHookWithoutDaemon: the pre-backup hook fails when no daemon
// answers within its wait, so the Supervisor does not store the add-on's
// data without its stores; the post-backup hook does not.
func TestBackupHookWithoutDaemon(t *testing.T) {
	old := backupWait
	backupWait = 1500 * time.Millisecond
	t.Cleanup(func() { backupWait = old })
	sock := backupSocket(t)
	began := time.Now()
	code, _, errOut := hook(t, "snapshot", sock)
	if code != 1 || !strings.Contains(errOut, hookUnreached) {
		t.Fatalf("snapshot hook without a daemon: exit %d: %s", code, errOut)
	}
	if time.Since(began) < time.Second {
		t.Fatal("the snapshot hook did not wait for the socket")
	}
	if code, _, errOut := hook(t, "remove", sock); code != 0 || !strings.Contains(errOut, hookLeft) {
		t.Fatalf("remove hook without a daemon: exit %d: %s", code, errOut)
	}
}

// TestAdoptSnapshots: a snapshot without its store becomes the store and
// takes the place of the stale companions; one beside its store is
// dropped; a temporary file of an interrupted snapshot goes.
func TestAdoptSnapshots(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.db.snapshot", "snap-a")
	write("a.db-journal", "stale")
	write("b.db", "live-b")
	write("b.db.snapshot", "snap-b")
	write("c.db.snapshot.tmp-123", "partial")
	write("selection.json", "{}")
	if err := adoptSnapshots(dir, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"a.db", "b.db", "selection.json"}; !slices.Equal(names, want) {
		t.Fatalf("after the adoption %v, want %v", names, want)
	}
	for name, want := range map[string]string{"a.db": "snap-a", "b.db": "live-b"} {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != want {
			t.Fatalf("%s holds %q, want %q", name, b, want)
		}
	}
}

// TestCopyClosedStoreRefusesAJournal: a closed store with a journal
// beside it is not consistent on its own.
func TestCopyClosedStoreRefusesAJournal(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.db", "a.db-wal"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyClosedStore(dir, "a.db"); err == nil {
		t.Fatal("copied a store with its write-ahead log beside it")
	}
	if exists(filepath.Join(dir, "a.db.snapshot")) {
		t.Fatal("a snapshot was written")
	}
	var buf bytes.Buffer
	snapshotAtStop(dir, slog.New(slog.NewTextHandler(&buf, nil)))
	if !strings.Contains(buf.String(), "ha2fabric.backup.stop_snapshot_failed") {
		t.Fatalf("no stop_snapshot_failed line: %s", buf.String())
	}
}

// TestListenBackupRefusesAFile: a file at the socket's path that is not
// a socket is not removed.
func TestListenBackupRefusesAFile(t *testing.T) {
	sock := backupSocket(t)
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenBackup(context.Background(), sock); err == nil {
		t.Fatal("listened over a regular file")
	}
	if !exists(sock) {
		t.Fatal("the file was removed")
	}
}

// TestHotBackupRefusals: the route's answers when a snapshot cannot be
// taken — the daemon stopping, a node that did not stop, an operation
// that holds its lock — are errors, and a failed request leaves none of
// the snapshots it wrote; another method is 405.
func TestHotBackupRefusals(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("store "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.db")
	write("ha2fabric.db")
	def := &served{store: filepath.Join(dir, "ha2fabric.db")}
	fl := &fleet{}
	b := &hotBackup{dir: dir, def: def, fl: fl, log: slog.New(slog.DiscardHandler)}
	srv := httptest.NewServer(b.handler())
	t.Cleanup(srv.Close)
	call := func(method string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(context.Background(), method, srv.URL+backupPath, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}

	if code, _ := call(http.MethodPut); code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT: %d", code)
	}
	// A node that did not stop holds the configured store: a.db's
	// snapshot, written first, is removed again.
	def.closed, def.unstopped = true, true
	if code, body := call(http.MethodPost); code != http.StatusInternalServerError || !strings.Contains(body, "did not stop") {
		t.Fatalf("POST with an unstopped node: %d %s", code, body)
	}
	def.closed, def.unstopped = false, false
	def.stale = &node.Node{}
	if code, _ := call(http.MethodPost); code != http.StatusInternalServerError {
		t.Fatalf("POST with a stale node: %d", code)
	}
	if exists(filepath.Join(dir, "a.db.snapshot")) {
		t.Fatal("a failed request left a snapshot")
	}
	// No run and nothing stale: the configured store is copied closed,
	// and a STORE_PATH not named *.db is copied too.
	def.stale = nil
	write("other.sqlite")
	def.store = filepath.Join(dir, "other.sqlite")
	code, body := call(http.MethodPost)
	if code != http.StatusOK {
		t.Fatalf("POST: %d %s", code, body)
	}
	var reply backupReply
	if err := json.Unmarshal([]byte(body), &reply); err != nil ||
		!slices.Equal(reply.Files, []string{"a.db.snapshot", "ha2fabric.db.snapshot", "other.sqlite.snapshot"}) {
		t.Fatalf("POST answered %s (%v)", body, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.db.snapshot")); string(b) != "store a.db" {
		t.Fatalf("a.db.snapshot holds %q", b)
	}
	if code, body := call(http.MethodDelete); code != http.StatusOK || strings.Count(body, ".snapshot") != 3 {
		t.Fatalf("DELETE: %d %s", code, body)
	}
	if code, body := call(http.MethodDelete); code != http.StatusOK || !strings.Contains(body, `"files":[]`) {
		t.Fatalf("DELETE of none: %d %s", code, body)
	}

	// An operation that holds a lock past the request's bound.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	def.op.Lock()
	if _, err := b.snapshot(ctx); err == nil {
		t.Fatal("snapshot while an erase holds the node")
	}
	def.op.Unlock()
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	fl.op.Lock()
	if _, err := b.snapshot(ctx); err == nil {
		t.Fatal("snapshot while a create holds the fleet")
	}
	fl.op.Unlock()
	// The daemon stopping.
	fl.closed = true
	if code, _ := call(http.MethodPost); code != http.StatusInternalServerError {
		t.Fatalf("POST while stopping: %d", code)
	}
}

// TestBackupHookAnswers: the hooks against a daemon that answers an
// error — the snapshot hook exits 1, the remove hook 0 — and the file
// helpers on a directory that is not there.
func TestBackupHookAnswers(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	b := &hotBackup{dir: gone, def: &served{}, fl: &fleet{}, log: slog.New(slog.DiscardHandler)}
	sock := backupSocket(t)
	ctx, cancel := context.WithCancel(context.Background())
	l, err := listenBackup(ctx, sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- serveBackup(ctx, l, sock, b) }()
	if code, _, errOut := hook(t, "snapshot", sock); code != 1 || !strings.Contains(errOut, "ha2fabric: backup: ") {
		t.Fatalf("snapshot hook on an error: exit %d: %s", code, errOut)
	}
	if code, _, errOut := hook(t, "remove", sock); code != 0 || !strings.Contains(errOut, "ha2fabric: backup: ") {
		t.Fatalf("remove hook on an error: exit %d: %s", code, errOut)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if exists(sock) {
		t.Fatal("the socket outlived the server")
	}

	log := slog.New(slog.DiscardHandler)
	if err := adoptSnapshots(gone, log); err == nil {
		t.Error("adoptSnapshots on a missing directory")
	}
	if err := copyClosedStore(gone, "a.db"); err == nil {
		t.Error("copyClosedStore of a missing store")
	}
	if err := writeFileAtomic(gone, "a", nil); err == nil {
		t.Error("writeFileAtomic into a missing directory")
	}
	if err := syncDir(gone); err == nil {
		t.Error("syncDir of a missing directory")
	}
	var buf bytes.Buffer
	snapshotAtStop(gone, slog.New(slog.NewTextHandler(&buf, nil)))
	if !strings.Contains(buf.String(), "stop_snapshot_failed") {
		t.Errorf("snapshotAtStop on a missing directory: %s", buf.String())
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenBackup(context.Background(), filepath.Join(file, "backup.sock")); err == nil {
		t.Error("listenBackup below a regular file")
	}
}
