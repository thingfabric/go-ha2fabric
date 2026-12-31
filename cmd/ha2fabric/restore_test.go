// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// backupEnv is a daemon with one registry node allowed, the hot backup's
// socket and the snapshots at the stop, its store at dir/store.
func backupEnv(t *testing.T, dir, store string) (env config.Env, web, sock string) {
	t.Helper()
	srv := hatest.New(t)
	web, sock = freePort(t, "tcp"), backupSocket(t)
	return config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(dir, store),
		"LISTEN": freePort(t, "udp"), "WEB_LISTEN": web, "WEB_ADMIN": "true", "NODE_LIMIT": "1", "LOG_LEVEL": "debug",
		"BACKUP_SOCKET": sock, "SNAPSHOT_ON_STOP": "true",
	}), web, sock
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func write(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// twoNodes runs a daemon once, so dir holds the stores of the configured
// node and of the registry node alexa, with the snapshots of the stop.
func twoNodes(t *testing.T, env config.Env, web string) {
	t.Helper()
	d := startDaemon(t, env, web)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.stop()
}

// TestStoreModes: a store and a snapshot that group or others may read —
// from an older version, a copy or a restore — are 0600 before a node
// opens them, and the log names each.
func TestStoreModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes on Windows")
	}
	dir := t.TempDir()
	env, web, _ := backupEnv(t, dir, "ha2fabric.db")
	twoNodes(t, env, web)
	def, alexa := filepath.Join(dir, "ha2fabric.db"), filepath.Join(dir, "ha2fabric-alexa.db")
	// The configured node's store is there, the registry node's comes from
	// its snapshot.
	if err := os.Remove(alexa); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{def, alexa + ".snapshot"} {
		if err := os.Chmod(f, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := startDaemon(t, env, web)
	for _, f := range []string{def, alexa} {
		if st, err := os.Stat(f); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", filepath.Base(f), st.Mode(), err)
		}
	}
	if n := strings.Count(d.logs.String(), "msg=ha2fabric.store_mode_tightened "); n != 2 {
		t.Errorf("%d mode lines, want 2\n%s", n, d.logs.String())
	}
	d.stop()
}

// TestDamagedStoreKeepsItsSnapshot: a store that does not open keeps the
// good copy beside it, through a start that fails, a hot backup, whose
// files hold that copy, and a stop; with the damaged file out of the way
// the next start brings the node back from it.
func TestDamagedStoreKeepsItsSnapshot(t *testing.T) {
	dir := t.TempDir()
	env, web, sock := backupEnv(t, dir, "ha2fabric.db")
	twoNodes(t, env, web)
	def, alexa := filepath.Join(dir, "ha2fabric.db"), filepath.Join(dir, "ha2fabric-alexa.db")
	goodDef, goodAlexa := read(t, def+".snapshot"), read(t, alexa+".snapshot")
	garbage := strings.Repeat("not a database ", 1000)

	// The configured node's: the daemon ends.
	live := read(t, def)
	write(t, def, garbage, 0o600)
	logs := &safeBuffer{}
	if code := run(context.Background(), nil, env, io.Discard, logs); code != 1 {
		t.Fatalf("exit %d\n%s", code, logs.String())
	}
	if exists(def+".snapshot") && exists(alexa+".snapshot") {
		if read(t, def+".snapshot") != goodDef || read(t, alexa+".snapshot") != goodAlexa {
			t.Fatal("a snapshot changed")
		}
	} else {
		t.Fatal("a start that failed removed a snapshot")
	}
	if !strings.Contains(logs.String(), "ha2fabric.db.snapshot") {
		t.Errorf("the log does not name the snapshot\n%s", logs.String())
	}

	// The registry node's: the daemon runs without it.
	write(t, def, live, 0o600)
	write(t, alexa, garbage, 0o600)
	d := startDaemonPending(t, env, web)
	if exists(def + ".snapshot") {
		t.Error("the snapshot beside a good store is left")
	}
	if !strings.Contains(d.logs.String(), "msg=ha2fabric.store_damaged ") {
		t.Errorf("no store_damaged line\n%s", d.logs.String())
	}
	if code, out, errOut := hook(t, "snapshot", sock); code != 0 || !strings.Contains(out, "ha2fabric-alexa.db.snapshot") {
		t.Fatalf("snapshot hook: exit %d: %s %s", code, out, errOut)
	}
	if read(t, alexa+".snapshot") != goodAlexa {
		t.Fatal("the backup replaced the good copy")
	}
	if code, _, errOut := hook(t, "remove", sock); code != 0 {
		t.Fatalf("remove hook: exit %d: %s", code, errOut)
	}
	if exists(def+".snapshot") || !exists(alexa+".snapshot") {
		t.Fatal("the remove hook took the damaged store's good copy, or left the other")
	}
	d.stop()
	if read(t, alexa+".snapshot") != goodAlexa {
		t.Fatal("the stop replaced the good copy")
	}

	if err := os.Remove(alexa); err != nil {
		t.Fatal(err)
	}
	d = startDaemon(t, env, web)
	if l := d.nodes(); len(l.Nodes) != 2 || !l.Nodes[1].Enabled {
		t.Fatalf("the node did not come back: %+v\n%s", l, d.logs.String())
	}
	d.stop()
}

// TestStopCopiesEveryStore: the stop copies the configured store also under
// a name that is not *.db, and a store that is a link.
func TestStopCopiesEveryStore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege on Windows")
	}
	dir, elsewhere := t.TempDir(), t.TempDir()
	env, web, sock := backupEnv(t, dir, "bridge.sqlite")
	twoNodes(t, env, web)
	link := filepath.Join(dir, "ha2fabric-alexa.db")
	target := filepath.Join(elsewhere, "alexa.db")
	if err := os.Rename(link, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"bridge.sqlite.snapshot", "ha2fabric-alexa.db.snapshot"} {
		_ = os.Remove(filepath.Join(dir, f))
	}
	d := startDaemon(t, env, web)
	code, out, errOut := hook(t, "snapshot", sock)
	if code != 0 || !strings.Contains(out, "bridge.sqlite.snapshot") || !strings.Contains(out, "ha2fabric-alexa.db.snapshot") {
		t.Errorf("snapshot hook: exit %d: %s %s", code, out, errOut)
	}
	if code, _, errOut := hook(t, "remove", sock); code != 0 {
		t.Fatalf("remove hook: exit %d: %s", code, errOut)
	}
	d.stop()
	for _, f := range []string{"bridge.sqlite.snapshot", "ha2fabric-alexa.db.snapshot"} {
		if !exists(filepath.Join(dir, f)) {
			t.Errorf("%s not written at the stop\n%s", f, d.logs.String())
		}
	}
}

// TestForeignFilesStay: only the daemon's own stores, their snapshots and
// the temporary files of these are touched by a start, a backup and a stop.
func TestForeignFilesStay(t *testing.T) {
	dir := t.TempDir()
	env, web, sock := backupEnv(t, dir, "ha2fabric.db")
	foreign := []string{"notes.snapshot", "vm.img", "vm.img.snapshot", "other.db", "other.db.snapshot", "x.snapshot.tmp-1"}
	for _, f := range foreign {
		write(t, filepath.Join(dir, f), f, 0o644)
	}
	own := filepath.Join(dir, "ha2fabric-gone.db.snapshot.tmp-1")
	write(t, own, "partial", 0o600)
	d := startDaemon(t, env, web)
	for _, what := range []string{"snapshot", "remove"} {
		if code, _, errOut := hook(t, what, sock); code != 0 {
			t.Fatalf("%s hook: exit %d: %s", what, code, errOut)
		}
	}
	d.stop()
	if exists(own) {
		t.Error("the temporary file of an interrupted snapshot is left")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var left []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "ha2fabric") && !strings.HasPrefix(e.Name(), "passcode") {
			left = append(left, e.Name())
		}
	}
	slices.Sort(foreign)
	if !slices.Equal(left, foreign) {
		t.Fatalf("left %v, want %v", left, foreign)
	}
	for _, f := range foreign {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil || read(t, filepath.Join(dir, f)) != f || runtime.GOOS != "windows" && st.Mode().Perm() != 0o644 {
			t.Errorf("%s changed: %v %v", f, st, err)
		}
	}
}
