// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// pendingPort is a node's UDP listen address for a test whose node stays
// pending for a while, and so binds its port long after the address was
// chosen. LISTEN takes no port 0 (internal/config/config.go:527), so the
// OS cannot pick the port at the bind; freePort's port lies in the OS's
// ephemeral range, which another socket may draw from meanwhile (this
// host: net.inet.ip.portrange 49152-65535; Linux's
// ip_local_port_range, not read on the CI runner, defaults to
// 32768-60999). This one is free at the call and below both ranges, as
// are the registry nodes' ports allocated above it (nodes.Registry.port),
// so only a test that chose the same port can take it.
func pendingPort(t *testing.T) string {
	t.Helper()
	for range 200 {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(10000+rand.IntN(18000)))
		ok := true
		for i := range 4 {
			_, p, _ := net.SplitHostPort(addr)
			n, _ := strconv.Atoi(p)
			c, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(n+i)))
			if err != nil {
				ok = false
				break
			}
			_ = c.Close()
		}
		if ok {
			return addr
		}
	}
	t.Fatal("no free UDP port below the ephemeral ranges")
	return ""
}

// starts records every call of the startNode seam: the size of the
// Aggregator's set at the call (Aggregator.Endpoints), and starts the
// node.
type starts struct {
	mu sync.Mutex
	at []int
}

// recordStarts swaps startNode for one that records into the returned
// starts; restoreSeams puts it back.
func recordStarts(t *testing.T) *starts {
	t.Helper()
	restoreSeams(t)
	st := &starts{}
	startNode = func(n *node.Node, ctx context.Context) error {
		st.mu.Lock()
		st.at = append(st.at, len(n.Aggregator().Endpoints()))
		st.mu.Unlock()
		return n.Start(ctx)
	}
	return st
}

func (st *starts) calls() []int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.at)
}

// noStart fails the test when the seam recorded a call: a node started
// while Home Assistant had not sent its list.
func (st *starts) noStart(t *testing.T, d *daemon, when string) {
	t.Helper()
	if got := st.calls(); len(got) != 0 {
		t.Fatalf("Start before the first batch (%s): %d calls %v\n%s", when, len(got), got, d.logs.String())
	}
}

// registryEnv is a daemon's environment on srv with room for two registry
// nodes, and a first run that creates the registry node alexa with
// light.kitchen picked, so its set is not empty at its next start.
func registryEnv(t *testing.T, srv *hatest.Server) (env config.Env, web string) {
	t.Helper()
	web = freePort(t, "tcp")
	env = config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(t.TempDir(), "ha2fabric.db"),
		"LISTEN": pendingPort(t), "WEB_LISTEN": web, "WEB_ADMIN": "true", "NODE_LIMIT": "2", "LOG_LEVEL": "debug",
	})
	d := startDaemon(t, env, web)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.eventually("the node's selection lists light.kitchen", func() bool {
		_, b := d.call(http.MethodGet, "/api/v1/nodes/alexa/exposure", "")
		return strings.Contains(string(b), "light.kitchen")
	})
	d.want(http.MethodPut, "/api/v1/nodes/alexa/exposure", `{"items":[{"key":"reg-light-kitchen","enabled":true}]}`, http.StatusOK)
	d.stop()
	return env, web
}

// wantPending fails the test unless every node of d is pending with a
// reason, on GET /api/v1/nodes and on each status.
func wantPending(t *testing.T, d *daemon, keys ...string) {
	t.Helper()
	l := d.nodes()
	if len(l.Nodes) != len(keys)+1 {
		t.Fatalf("nodes %+v, want the configured one and %v", l, keys)
	}
	for _, n := range l.Nodes {
		if n.State != "pending" || n.PendingReason == "" {
			t.Fatalf("GET /nodes lists %+v, want pending with a reason", n)
		}
	}
	paths := make([]string, 0, 1+len(keys))
	paths = append(paths, "/api/v1/node/status")
	for _, k := range keys {
		paths = append(paths, "/api/v1/nodes/"+k+"/status")
	}
	for _, p := range paths {
		if st := d.status(p); st.State != "pending" || st.PendingReason == "" || st.PendingSince == "" {
			t.Fatalf("%s: %+v, want pending with its reason and time", p, st)
		}
	}
}

// TestNoStartBeforeTheFirstBatch (#101): no node starts before its bridge
// applied Home Assistant's first list, however long Home Assistant stays
// away. With Home Assistant down the daemon starts, its web UI answers at
// once and says every node is pending; the startNode seam has no call
// across several reconnect attempts, a Create (answered pending within
// createWait), and a first connection cut before its read. Home
// Assistant's return starts each node once, with its list applied. An
// erase while Home Assistant is down leaves the come-back pending until it
// returns.
func TestNoStartBeforeTheFirstBatch(t *testing.T) {
	srv := hatest.New(t)
	env, web := registryEnv(t, srv)
	st := recordStarts(t)
	srv.Down()
	began := time.Now()
	d := startDaemonPending(t, env, web)
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("the web UI answered after %v with Home Assistant down", took)
	}
	wantPending(t, d, "alexa")
	// Several reconnect attempts (the client's backoff from 1 s): Home
	// Assistant refuses each.
	time.Sleep(3 * time.Second)
	st.noStart(t, d, "Home Assistant down")

	began = time.Now()
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Echo"}`, http.StatusCreated)
	if took := time.Since(began); took > createWait+nodeStart/3 {
		t.Fatalf("the Create took %v with Home Assistant down, bound %v", took, createWait)
	}
	wantPending(t, d, "alexa", "echo")
	st.noStart(t, d, "a Create")

	authed := srv.Authenticated()
	srv.CutReads(1)
	srv.Up()
	d.eventually("a connection authenticates and is cut at its first read", func() bool {
		return srv.Authenticated() > authed && srv.CutsLeft() == 0
	})
	srv.Down()
	st.noStart(t, d, "a connection cut before its read")
	wantPending(t, d, "alexa", "echo")

	srv.Up()
	d.awaitRunning()
	got := st.calls()
	empty := 0
	for _, n := range got {
		if n == 0 {
			empty++
		}
	}
	// echo exposes nothing until its entities are picked, so its set is
	// empty at its Start; the configured node and alexa serve the
	// fixtures.
	if len(got) != 3 || empty > 1 {
		t.Fatalf("starts %v, want one per node, the configured node's and alexa's with their endpoints", got)
	}
	if l := d.nodes(); slices.ContainsFunc(l.Nodes, func(n nodeListEntry) bool { return n.State != "running" }) {
		t.Fatalf("nodes after Home Assistant's return: %+v", l)
	}

	srv.Down()
	d.want(http.MethodPost, "/api/v1/nodes/alexa/maintenance/erase", eraseBody, http.StatusNoContent)
	if s := d.status("/api/v1/nodes/alexa/status"); s.State != "pending" {
		t.Fatalf("the come-back after an erase with Home Assistant down: %+v, want pending", s)
	}
	time.Sleep(2 * time.Second)
	if n := len(st.calls()); n != 3 {
		t.Fatalf("Start before the first batch (an erase's come-back): %d calls\n%s", n, d.logs.String())
	}
	srv.Up()
	d.awaitRunning()
	if got := st.calls(); len(got) != 4 || got[3] == 0 {
		t.Fatalf("starts %v, want the come-back's fourth with alexa's endpoints", got)
	}
	d.stop()
}

// TestWebUIAnswersWhilePending (#101): with Home Assistant down the web UI
// answers at once — the status, the node list, the selection page — and
// /healthz is 503, as it is while Home Assistant is not connected.
func TestWebUIAnswersWhilePending(t *testing.T) {
	srv := hatest.New(t)
	env, web := registryEnv(t, srv)
	srv.Down()
	began := time.Now()
	d := startDaemonPending(t, env, web)
	took := time.Since(began)
	t.Logf("the web UI answered %v after the start", took)
	if took > 5*time.Second {
		t.Fatalf("the web UI answered after %v with Home Assistant down", took)
	}
	wantPending(t, d, "alexa")
	if st := d.status("/api/v1/node/status"); !strings.Contains(st.PendingReason, "not connected") {
		t.Fatalf("the reason does not say Home Assistant is not connected: %+v", st)
	}
	for _, p := range []string{"/api/v1/node/exposure", "/api/v1/nodes/alexa/exposure"} {
		d.want(http.MethodGet, p, "", http.StatusOK)
	}
	d.want(http.MethodGet, "/healthz", "", http.StatusServiceUnavailable)
	if code, b := d.call(http.MethodGet, "/api/v1/node/fabrics", ""); code != http.StatusServiceUnavailable || !strings.Contains(string(b), "node_pending") {
		t.Fatalf("GET /node/fabrics while pending: %d %s, want 503 node_pending", code, b)
	}
	if !regexp.MustCompile(`msg=ha2fabric.node_pending .*reason=`).MatchString(d.logs.String()) {
		t.Fatalf("no node_pending line\n%s", d.logs.String())
	}
	d.stop()
}

// TestPendingNotice: a run still pending after pendingNotice says so
// again, at warn, once; its start is logged as node_started.
func TestPendingNotice(t *testing.T) {
	pendingNotice = 300 * time.Millisecond
	t.Cleanup(func() { pendingNotice = 2 * time.Minute })
	srv := hatest.New(t)
	srv.Down()
	web := freePort(t, "tcp")
	env := config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(t.TempDir(), "ha2fabric.db"),
		"LISTEN": pendingPort(t), "WEB_LISTEN": web,
	})
	d := startDaemonPending(t, env, web)
	d.eventually("the pending notice", func() bool {
		return strings.Contains(d.logs.String(), "level=WARN msg=ha2fabric.node_pending")
	})
	time.Sleep(time.Second)
	if n := strings.Count(d.logs.String(), "level=WARN msg=ha2fabric.node_pending"); n != 1 {
		t.Fatalf("%d pending notices, want one", n)
	}
	srv.Up()
	d.awaitRunning()
	if !strings.Contains(d.logs.String(), "msg=ha2fabric.node_started") {
		t.Fatalf("no node_started line\n%s", d.logs.String())
	}
	d.stop()
}

// TestStopWhilePending: a stop while the node waits for Home Assistant is
// an ordinary stop — exit 0 — the pending node never starts, and it is
// stopped.
func TestStopWhilePending(t *testing.T) {
	restoreSeams(t)
	srv := hatest.New(t)
	srv.Down()
	env := config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(t.TempDir(), "ha2fabric.db"),
		"LISTEN": pendingPort(t), "WEB_LISTEN": "",
	})
	var mu sync.Mutex
	started, stopped := 0, 0
	startNode = func(*node.Node, context.Context) error {
		mu.Lock()
		started++
		mu.Unlock()
		return nil
	}
	stopNode = func(n *node.Node, ctx context.Context) error {
		mu.Lock()
		stopped++
		mu.Unlock()
		return n.Stop(ctx)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var logs safeBuffer
	if code := run(ctx, nil, env, io.Discard, &logs); code != 0 {
		t.Fatalf("exit %d\n%s", code, logs.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if started != 0 || stopped != 1 {
		t.Fatalf("started %d, stopped %d: want the pending node stopped, never started\n%s", started, stopped, logs.String())
	}
}

// configuredManual is the configured node's manual pairing code, from its
// pairing page: no window is open, so the page has the configured codes.
func configuredManual(t *testing.T, d *daemon) string {
	t.Helper()
	var p struct {
		Manual string `json:"manual_code"`
		Open   bool   `json:"window_open"`
	}
	if err := json.Unmarshal(d.want(http.MethodGet, "/api/v1/node/pairing", "", http.StatusOK), &p); err != nil || p.Manual == "" || p.Open {
		t.Fatalf("GET /node/pairing: %+v %v", p, err)
	}
	return p.Manual
}

// TestStartFailsAfterPending: a Start that fails once the first list is
// applied. A registry node's is failed: logged as node_start, listed not
// enabled, node_start_failed on every status page, and the daemon keeps
// running; a Create's rolls back; the configured node's is off as well, and
// its Erase begins it again.
func TestStartFailsAfterPending(t *testing.T) {
	srv := hatest.New(t)
	env, web := registryEnv(t, srv)
	d := startDaemon(t, env, web)
	manual := configuredManual(t, d)
	d.stop()

	restoreSeams(t)
	sentinel := errors.New("the sentinel's start fails")
	startNode = func(n *node.Node, ctx context.Context) error {
		if p, err := n.SetupPayload(); err == nil && p.Manual == manual {
			return n.Start(ctx)
		}
		return sentinel
	}
	d = startDaemon(t, env, web)
	l := d.nodes()
	i := slices.IndexFunc(l.Nodes, func(n nodeListEntry) bool { return n.Key == "alexa" })
	if i < 0 || l.Nodes[i].Enabled || l.Nodes[i].State != "disabled" {
		t.Fatalf("nodes %+v, want alexa listed not enabled", l)
	}
	if st := d.status("/api/v1/node/status"); st.State != "running" || !st.warned(warningNodeStartFailed, "node alexa: the node did not start") {
		t.Fatalf("the configured node's status %+v, want running with alexa's %s", st, warningNodeStartFailed)
	}
	if logs := d.logs.String(); !regexp.MustCompile(`msg=ha2fabric.node_start .*node=alexa`).MatchString(logs) || !strings.Contains(logs, sentinel.Error()) {
		t.Fatalf("no node_start line of alexa\n%s", logs)
	}

	// A Create whose Start fails within createWait rolls back: no record,
	// no files.
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Echo"}`, http.StatusInternalServerError)
	storePath, _ := env("STORE_PATH")
	if m, _ := filepath.Glob(filepath.Join(filepath.Dir(storePath), "*echo*")); len(m) != 0 {
		t.Fatalf("the failed Create left %v", m)
	}
	if l := d.nodes(); len(l.Nodes) != 2 {
		t.Fatalf("nodes after the failed Create: %+v", l)
	}
	d.stop()

	startNode = func(*node.Node, context.Context) error { return sentinel }
	d = startDaemon(t, env, web)
	st := d.status("/api/v1/node/status")
	if !st.warned(warningNodeStartFailed, "the node did not start: node start: "+sentinel.Error()) || !st.Erase {
		t.Fatalf("the configured node's status %+v, want %s and an erase", st, warningNodeStartFailed)
	}
	if h := d.health(); h != "degraded\nnode default: failed\nnode alexa: failed\n" {
		t.Fatalf("health %q", h)
	}
	startNode = (*node.Node).Start
	d.want(http.MethodPost, "/api/v1/node/maintenance/erase", eraseBody, http.StatusNoContent)
	d.awaitRunning()
	if st := d.status("/api/v1/node/status"); st.State != "running" || st.warned(warningNodeStartFailed, "the node did not start") {
		t.Fatalf("after the erase %+v", st)
	}
	d.stop()
}

// TestErasePendingRefusedDeleteWorks: with Home Assistant down an erase of
// a pending node is refused and erases nothing; a pending registry node is
// deleted — stopped, its files and record gone, its port free — without a
// Start.
func TestErasePendingRefusedDeleteWorks(t *testing.T) {
	srv := hatest.New(t)
	env, web := registryEnv(t, srv)
	st := recordStarts(t)
	storePath, _ := env("STORE_PATH")
	dir := filepath.Dir(storePath)
	rec := readRegistry(t, dir)[0]
	srv.Down()
	d := startDaemonPending(t, env, web)
	wantPending(t, d, "alexa")
	for _, p := range []string{"/api/v1/node/maintenance/erase", "/api/v1/nodes/alexa/maintenance/erase"} {
		// go-fabric-ui answers a pending node's routes 503 node_pending
		// before the host's erase (errPending) is reached.
		code, b := d.call(http.MethodPost, p, eraseBody)
		if code != http.StatusServiceUnavailable || !strings.Contains(string(b), "node_pending") {
			t.Fatalf("erase of a pending node %s: %d %s, want refused", p, code, b)
		}
	}
	if strings.Contains(d.logs.String(), "ha2fabric.node_erased") {
		t.Fatalf("a pending node was erased\n%s", d.logs.String())
	}
	d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusNoContent)
	if _, err := os.Stat(filepath.Join(dir, rec.StoreFile())); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the deleted node's store: %v", err)
	}
	if rs := readRegistry(t, dir); len(rs) != 0 {
		t.Fatalf("the record stays: %+v", rs)
	}
	c, err := net.ListenPacket("udp", rec.Listen)
	if err != nil {
		t.Fatalf("alexa's port after its delete: %v", err)
	}
	_ = c.Close()
	st.noStart(t, d, "an erase or a delete while pending")
	d.stop()
}

// TestErasePendingRefusedByTheHost: the host's own refusal behind
// go-fabric-ui's 503 node_pending, for an erase that reaches served while
// its run is pending: errPending, and no reset.
func TestErasePendingRefusedByTheHost(t *testing.T) {
	restoreSeams(t)
	reset := false
	factoryReset = func(*node.Node, context.Context) error { reset = true; return nil }
	newNode = func(context.Context, node.Config) (*node.Node, error) { return nil, errors.New("no come-back here") }
	s := &served{base: context.Background(), log: slog.New(slog.DiscardHandler)}
	s.cur = &nodeRun{phase: phasePending, left: make(chan struct{})}
	if err := s.erase(context.Background()); !errors.Is(err, errPending) || reset {
		t.Fatalf("erase of a pending run: %v, reset %v, want errPending and no reset", err, reset)
	}
}

// TestPendingReasonCarriesNoErrorText: the reason a node is pending states
// that Home Assistant's list could not be read, not the error, whose text is
// Home Assistant's.
func TestPendingReasonCarriesNoErrorText(t *testing.T) {
	got := pendingText(false, true, bridge.View{SyncFailure: &bridge.Warning{Message: "get_states: boom at /config"}})
	if strings.Contains(got, "boom") || !strings.Contains(got, "could not be read") || !strings.Contains(got, "bridge.sync_failed") {
		t.Fatalf("reason %q", got)
	}
}

// TestPendingReasonNamesAHomeAssistantNotReady: a node that waits for a Home
// Assistant that still starts, or runs in recovery mode, says so.
func TestPendingReasonNamesAHomeAssistantNotReady(t *testing.T) {
	w := &bridge.Warning{Code: bridge.WaitRecovery, Message: "Home Assistant is in recovery mode"}
	if got := pendingText(false, true, bridge.View{Waiting: w}); !strings.HasPrefix(got, w.Message+"; the node starts") {
		t.Fatalf("reason %q", got)
	}
}
