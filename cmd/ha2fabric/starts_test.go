// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// shortRetries lets the daemon try again every 20 ms.
func shortRetries(t *testing.T) {
	t.Helper()
	was := retryPause
	retryPause = func(int) time.Duration { return 20 * time.Millisecond }
	t.Cleanup(func() { retryPause = was })
}

// startsEnv is a daemon's environment on a Home Assistant of its own, with
// room for two registry nodes; over replaces or adds settings.
func startsEnv(t *testing.T, over map[string]string) (m map[string]string, web string) {
	t.Helper()
	web = freePort(t, "tcp")
	m = map[string]string{
		"HA_URL": hatest.New(t).URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(t.TempDir(), "ha2fabric.db"),
		"LISTEN": pendingPort(t), "WEB_LISTEN": web, "WEB_ADMIN": "true", "NODE_LIMIT": "2",
	}
	for k, v := range over {
		m[k] = v
	}
	return m, web
}

// launch runs the daemon without waiting for its web UI.
func launch(t *testing.T, env config.Env, web string) *daemon {
	t.Helper()
	d := newDaemon(t, web)
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() { d.done <- run(ctx, nil, env, discard{}, d.logs) }()
	t.Cleanup(d.stop)
	return d
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// logged waits until the daemon's log holds every one of parts in one line.
func (d *daemon) logged(parts ...string) {
	d.t.Helper()
	d.eventually("a log line with "+strings.Join(parts, ", "), func() bool {
		for l := range strings.Lines(d.logs.String()) {
			if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(l, p) }) {
				return true
			}
		}
		return false
	})
}

// state is the state of key in the node list, "" without it.
func (d *daemon) state(key string) string {
	d.t.Helper()
	for _, n := range d.nodes().Nodes {
		if n.Key == key {
			return n.State
		}
	}
	return ""
}

// health is GET /healthz.
func (d *daemon) health() string {
	d.t.Helper()
	_, b := d.call(http.MethodGet, "/healthz", "")
	return string(b)
}

type coded int

func (c coded) Error() string { return fmt.Sprintf("sqlite: %d", int(c)) }
func (c coded) Code() int     { return int(c) }

// TestPassing: which start errors are tried again.
func TestPassing(t *testing.T) {
	bind := func(e syscall.Errno) error {
		return fmt.Errorf("node start: %w", &net.OpError{Op: "listen", Net: "udp", Err: os.NewSyscallError("bind", e)})
	}
	for name, err := range map[string]error{
		"port taken":         bind(syscall.EADDRINUSE),
		"address not there":  bind(syscall.EADDRNOTAVAIL),
		"interface not up":   bind(syscall.ENODEV),
		"disk full":          &fs.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC},
		"read-only disk":     &fs.PathError{Op: "open", Path: "x", Err: syscall.EROFS},
		"name not resolved":  &net.DNSError{Err: "no such host", Name: "ha2fabric"},
		"timeout":            context.DeadlineExceeded,
		"SQLite busy":        fmt.Errorf("store: %w", coded(5)),
		"SQLite full":        coded(13),
		"SQLite I/O, detail": coded(10 | 3<<8),
	} {
		if !passing(err) {
			t.Errorf("%s: %v does not pass", name, err)
		}
	}
	for name, err := range map[string]error{
		"none":            nil,
		"no right":        bind(syscall.EACCES),
		"not ours":        errors.New("a passcode nobody allows"),
		"SQLite damaged":  coded(11),
		"not a database":  coded(26),
		"file is missing": fs.ErrNotExist,
	} {
		if passing(err) {
			t.Errorf("%s: %v passes", name, err)
		}
	}
}

// TestRetryPause: the pause grows from a second to a minute, never beyond and
// never below half.
func TestRetryPause(t *testing.T) {
	for n, most := range map[int]time.Duration{0: time.Second, 1: 2 * time.Second, 5: 32 * time.Second, 6: time.Minute, 1000: time.Minute} {
		for range 50 {
			if d := retryPause(n); d < most/2 || d > most {
				t.Fatalf("retry %d after %v, want between %v and %v", n, d, most/2, most)
			}
		}
	}
}

// TestStartIncompleteRuns: a Start that go-fabric calls incomplete runs its
// node (node.ErrStartIncomplete), so the daemon serves it and says what is
// missing.
func TestStartIncompleteRuns(t *testing.T) {
	restoreSeams(t)
	m, web := startsEnv(t, nil)
	startNode = func(n *node.Node, ctx context.Context) error {
		if err := n.Start(ctx); err != nil {
			return err
		}
		return errors.Join(node.ErrStartIncomplete, errors.New("one of two fabrics did not load"))
	}
	d := startDaemon(t, config.MapEnv(m), web)
	st := d.status("/api/v1/node/status")
	if st.State != "running" || !st.warned(warningNodeStartIncomplete, "the node runs, but its start was incomplete: ") {
		t.Fatalf("%+v\n%s", st, d.logs.String())
	}
	if h := d.health(); h != "ok\n" {
		t.Errorf("health of a daemon whose nodes run: %q", h)
	}
	d.logged("level=WARN", "ha2fabric.node_start_incomplete", "one of two fabrics")
	d.stop()
}

// TestTakenPortIsTriedAgain: an address taken at the start, and free later,
// costs neither the daemon nor the other parts, and the part comes up once it
// is free.
func TestTakenPortIsTriedAgain(t *testing.T) {
	t.Run("web UI", func(t *testing.T) {
		shortRetries(t)
		m, web := startsEnv(t, nil)
		l, err := net.Listen("tcp", web)
		if err != nil {
			t.Fatal(err)
		}
		d := launch(t, config.MapEnv(m), web)
		d.logged("level=WARN", "ha2fabric.listener_retry", "web UI")
		d.logged("ha2fabric.node_started")
		_ = l.Close()
		d.eventually("the web UI answers", func() bool {
			code, _ := d.call(http.MethodGet, "/api/v1/node/status", "")
			return code == http.StatusOK
		})
		if n := strings.Count(d.logs.String(), "ha2fabric.listener_retry"); n != 1 {
			t.Errorf("%d lines for one reason", n)
		}
		d.stop()
	})
	t.Run("configured node", func(t *testing.T) {
		shortRetries(t)
		m, web := startsEnv(t, nil)
		c, err := net.ListenPacket("udp", m["LISTEN"])
		if err != nil {
			t.Fatal(err)
		}
		d := startDaemonPending(t, config.MapEnv(m), web)
		d.eventually("the status names the taken port", func() bool {
			st := d.status("/api/v1/node/status")
			return st.State == "pending" && strings.Contains(st.PendingReason, m["LISTEN"]) &&
				st.warned(warningNodeStartRetrying, "the node does not start: ")
		})
		if h := d.health(); h != "degraded\nnode default: retrying\n" {
			t.Errorf("health: %q", h)
		}
		_ = c.Close()
		d.awaitRunning()
		if st := d.status("/api/v1/node/status"); st.State != "running" || st.warned(warningNodeStartRetrying, "") {
			t.Errorf("once the port was free: %+v", st)
		}
		if h := d.health(); h != "ok\n" {
			t.Errorf("health: %q", h)
		}
		d.stop()
	})
	t.Run("registry node", func(t *testing.T) {
		shortRetries(t)
		m, web := startsEnv(t, nil)
		env := config.MapEnv(m)
		twoNodes(t, env, web)
		c, err := net.ListenPacket("udp", readRegistry(t, filepath.Dir(m["STORE_PATH"]))[0].Listen)
		if err != nil {
			t.Fatal(err)
		}
		d := startDaemonPending(t, env, web)
		d.eventually("alexa waits for its port, the configured node runs", func() bool {
			st := d.status("/api/v1/node/status")
			return st.State == "running" && st.warned(warningNodeStartRetrying, "node alexa: the node does not start: ") && d.state("alexa") == "pending"
		})
		if h := d.health(); h != "degraded\nnode alexa: retrying\n" {
			t.Errorf("health: %q", h)
		}
		_ = c.Close()
		d.awaitRunning()
		if s := d.state("alexa"); s != "running" {
			t.Errorf("alexa is %q once its port was free", s)
		}
		d.stop()
	})
}

// TestAddressNotThereYet: an address the host does not have, as at a boot
// before the network, is waited for.
func TestAddressNotThereYet(t *testing.T) {
	shortRetries(t)
	const nowhere = "192.0.2.1" // TEST-NET-1 (RFC 5737)
	m, web := startsEnv(t, map[string]string{"LISTEN": nowhere + ":15540"})
	d := startDaemonPending(t, config.MapEnv(m), web)
	d.eventually("the node waits for its address", func() bool {
		st := d.status("/api/v1/node/status")
		return st.State == "pending" && st.warned(warningNodeStartRetrying, "")
	})
	d.stop()

	m, web = startsEnv(t, map[string]string{"WEB_LISTEN": nowhere + ":18099", "WEB_ADMIN": "false"})
	d = launch(t, config.MapEnv(m), web)
	d.logged("level=WARN", "ha2fabric.listener_retry", "web UI")
	d.logged("ha2fabric.node_started")
	d.stop()
}

// TestRegistryNodeNotBuilt: a registry node whose store does not open is named
// on the status page. A damaged store leaves it off, with what to do; a reason
// that can pass is tried again.
func TestRegistryNodeNotBuilt(t *testing.T) {
	restoreSeams(t)
	shortRetries(t)
	m, web := startsEnv(t, nil)
	env := config.MapEnv(m)
	twoNodes(t, env, web)
	store := filepath.Join(filepath.Dir(m["STORE_PATH"]), "ha2fabric-alexa.db")
	good, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store, []byte(strings.Repeat("no database ", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startDaemon(t, env, web)
	st := d.status("/api/v1/node/status")
	i := slices.IndexFunc(st.Warnings, func(w struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	},
	) bool {
		return w.Code == warningNodeStartFailed
	})
	if st.State != "running" || i < 0 || !strings.HasPrefix(st.Warnings[i].Message, "node alexa: the node did not start: ") ||
		!strings.Contains(st.Warnings[i].Message, "restore it from a backup") || strings.Contains(st.Warnings[i].Message, "Erase") {
		t.Fatalf("%+v", st)
	}
	if d.state("alexa") != "disabled" || d.health() != "degraded\nnode alexa: failed\n" {
		t.Errorf("alexa %q, health %q", d.state("alexa"), d.health())
	}
	d.stop()

	if err := os.WriteFile(store, good, 0o600); err != nil {
		t.Fatal(err)
	}
	var full atomic.Bool
	full.Store(true)
	newNode = func(ctx context.Context, c node.Config) (*node.Node, error) {
		if sp, ok := c.Store.(node.StorePath); ok && sp.Path == store && full.Load() {
			return nil, fmt.Errorf("store: %w", syscall.ENOSPC)
		}
		return node.New(ctx, c)
	}
	d = startDaemonPending(t, env, web)
	d.eventually("alexa waits for space", func() bool {
		st := d.status("/api/v1/node/status")
		return st.State == "running" && st.warned(warningNodeStartRetrying, "node alexa: ") && d.state("alexa") == "pending"
	})
	full.Store(false)
	d.awaitRunning()
	if s := d.state("alexa"); s != "running" {
		t.Errorf("alexa is %q with space again", s)
	}
	d.stop()
}

// TestRegistrySelectionUnreadable: a registry node whose selection cannot be
// read does not start on an empty one; the status page names it.
func TestRegistrySelectionUnreadable(t *testing.T) {
	m, web := startsEnv(t, nil)
	env := config.MapEnv(m)
	twoNodes(t, env, web)
	rec := readRegistry(t, filepath.Dir(m["STORE_PATH"]))[0]
	sel := filepath.Join(filepath.Dir(m["STORE_PATH"]), rec.SelectionFile())
	_ = os.Remove(sel)
	if err := os.Mkdir(sel, 0o700); err != nil {
		t.Fatal(err)
	}
	d := startDaemon(t, env, web)
	if st := d.status("/api/v1/node/status"); !st.warned(warningNodeStartFailed, "node alexa: the node did not start: ") {
		t.Errorf("%+v\n%s", st, d.logs.String())
	}
	if h := d.health(); h != "degraded\nnode alexa: failed\n" {
		t.Errorf("health %q", h)
	}
	d.stop()
}

// TestComeBackNotBuiltOnce: a come-back after an erase that a full disk kept
// from being built comes up by itself once there is space.
func TestComeBackNotBuiltOnce(t *testing.T) {
	restoreSeams(t)
	shortRetries(t)
	env, web := registryEnv(t, hatest.New(t))
	d := startDaemon(t, env, web)
	var full atomic.Bool
	full.Store(true)
	newNode = func(ctx context.Context, c node.Config) (*node.Node, error) {
		if full.Load() {
			return nil, fmt.Errorf("store: %w", syscall.ENOSPC)
		}
		return node.New(ctx, c)
	}
	d.want(http.MethodPost, "/api/v1/nodes/alexa/maintenance/erase", eraseBody, http.StatusInternalServerError)
	if st := d.status("/api/v1/node/status"); !st.warned(warningNodeStartRetrying, "node alexa: ") || d.state("alexa") != "pending" {
		t.Fatalf("%+v, alexa %q", st, d.state("alexa"))
	}
	full.Store(false)
	d.awaitRunning()
	if s := d.state("alexa"); s != "running" {
		t.Fatalf("alexa is %q with space again", s)
	}
	d.want(http.MethodPost, "/api/v1/nodes/alexa/maintenance/erase", eraseBody, http.StatusNoContent)
	d.awaitRunning()
	d.stop()
}

// TestConfiguredPortMovesOntoARegistryNode: LISTEN set to the address of a
// registry node gives that node another one, which nodes.json keeps, and both
// run. The status page says so for this run.
func TestConfiguredPortMovesOntoARegistryNode(t *testing.T) {
	m, web := startsEnv(t, nil)
	twoNodes(t, config.MapEnv(m), web)
	dir := filepath.Dir(m["STORE_PATH"])
	before := readRegistry(t, dir)[0]
	m["LISTEN"] = before.Listen
	d := startDaemon(t, config.MapEnv(m), web)
	after := readRegistry(t, dir)[0]
	if after.Listen == before.Listen {
		t.Fatalf("alexa keeps %s", after.Listen)
	}
	st := d.status("/api/v1/node/status")
	if st.State != "running" || d.state("alexa") != "running" || !st.warned(warningNodePortMoved, "node alexa listens on "+after.Listen+" now") {
		t.Fatalf("%+v, alexa %q\n%s", st, d.state("alexa"), d.logs.String())
	}
	d.logged("level=WARN", "ha2fabric.node_port_moved", before.Listen, after.Listen)
	d.stop()

	d = startDaemon(t, config.MapEnv(m), web)
	if st := d.status("/api/v1/node/status"); st.warned(warningNodePortMoved, "") || readRegistry(t, dir)[0].Listen != after.Listen {
		t.Errorf("the next start moves it again: %+v", st)
	}
	d.stop()
}

// TestLocalSocketFails: a local socket that cannot be opened for a
// reason that lasts leaves the daemon running, and is named.
func TestLocalSocketFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes on Windows")
	}
	m, web := startsEnv(t, nil)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m["BACKUP_SOCKET"] = filepath.Join(file, "d.sock")
	d := startDaemon(t, config.MapEnv(m), web)
	d.logged("level=ERROR", "ha2fabric.listener ", "local socket")
	if st := d.status("/api/v1/node/status"); !st.warned(warningListenerFailed, "the local socket does not listen: ") {
		t.Errorf("%+v", st)
	}
	if h := d.health(); h != "degraded\nlocal socket: failed\n" {
		t.Errorf("health %q", h)
	}
	d.stop()
}

// TestDeleteDoesNotHoldTheStop: a delete whose node does not stop holds
// neither the status pages nor the other nodes' stop, and the daemon's stop
// ends it inside the budget.
func TestDeleteDoesNotHoldTheStop(t *testing.T) {
	restoreSeams(t)
	stopBudget = 8 * time.Second // the web server waits 5 s for the delete's request
	t.Cleanup(func() { stopBudget = defaultStopBudget })
	m, web := startsEnv(t, nil)
	d := startDaemon(t, config.MapEnv(m), web)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Echo"}`, http.StatusCreated)
	entered := make(chan struct{})
	var mu sync.Mutex
	var held *node.Node
	var gaveUp time.Time
	stopped := map[*node.Node]time.Time{}
	stopNode = func(n *node.Node, ctx context.Context) error {
		mu.Lock()
		first := held == nil
		if first {
			held = n
		}
		mu.Unlock()
		if first { // a stop that uses its context up, as Node.Stop may
			close(entered)
			<-ctx.Done()
			mu.Lock()
			gaveUp = time.Now()
			mu.Unlock()
			return ctx.Err()
		}
		err := n.Stop(ctx)
		mu.Lock()
		stopped[n] = time.Now()
		mu.Unlock()
		return err
	}
	go func() { _, _, _ = d.do(http.MethodDelete, "/api/v1/nodes/alexa", "") }()
	<-entered
	cl := &http.Client{Timeout: 3 * time.Second}
	for _, p := range []string{"/livez", "/healthz", "/api/v1/nodes", "/api/v1/node/status", "/api/v1/nodes/echo/status"} {
		res, err := cl.Get("http://" + web + p) //nolint:noctx // bounded by the client
		if err != nil {
			t.Errorf("GET %s while alexa is deleted: %v", p, err)
			continue
		}
		_ = res.Body.Close()
	}
	began := time.Now()
	d.cancel()
	d.cancel = nil
	code := <-d.done
	took := time.Since(began)
	mu.Lock()
	defer mu.Unlock()
	if code != 0 || took > stopBudget+2*stopMargin {
		t.Errorf("exit %d after %v, budget %v", code, took, stopBudget)
	}
	if len(stopped) != 3 {
		t.Errorf("%d of 3 nodes stopped\n%s", len(stopped), d.logs.String())
	}
	early := 0
	for _, at := range stopped {
		if at.Before(gaveUp) {
			early++
		}
	}
	if early < 2 {
		t.Errorf("%d nodes stopped before the delete ended, want the two it does not work on", early)
	}
}

// TestStopThatOutlastsItsContext: a node's stop that does not end with its
// context is not waited for, so what follows the nodes' stop, the snapshots,
// comes before the add-on's kill.
func TestStopThatOutlastsItsContext(t *testing.T) {
	restoreSeams(t)
	stopBudget = time.Second
	t.Cleanup(func() { stopBudget = defaultStopBudget })
	m, web := startsEnv(t, map[string]string{"SNAPSHOT_ON_STOP": "true"})
	d := startDaemon(t, config.MapEnv(m), web)
	release, ended := make(chan struct{}), make(chan struct{})
	stopNode = func(n *node.Node, _ context.Context) error {
		defer close(ended)
		<-release
		return n.Stop(context.Background())
	}
	t.Cleanup(func() { close(release); <-ended })
	began := time.Now()
	d.cancel()
	d.cancel = nil
	code := <-d.done
	if took := time.Since(began); code != 0 || took > stopBudget+stopMargin+3*time.Second {
		t.Errorf("exit %d after %v, budget %v", code, took, stopBudget)
	}
	if out := d.logs.String(); !strings.Contains(out, "ha2fabric.stop_overrun") || !strings.Contains(out, "stop_snapshot") {
		t.Errorf("no overrun line or no snapshot after it\n%s", out)
	}
}
