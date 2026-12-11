// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// shortStartWait sets startWait to d for the test.
func shortStartWait(t *testing.T, d time.Duration) {
	t.Helper()
	startWait = d
	t.Cleanup(func() { startWait = defaultStartWait })
}

// TestStartWithoutHomeAssistantStartsAfterTheBound (brief W99 T3, D-A):
// with Home Assistant down the node starts once startWait ran out, logs
// start_unsynced and shows it on the status page; the worker keeps
// running, so the first sync follows Home Assistant's return.
func TestStartWithoutHomeAssistantStartsAfterTheBound(t *testing.T) {
	shortStartWait(t, 2*time.Second)
	srv := hatest.New(t)
	srv.Down()
	web := freePort(t, "tcp")
	env := config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(t.TempDir(), "ha2fabric.db"),
		"LISTEN": freePort(t, "udp"), "WEB_LISTEN": web, "WEB_ADMIN": "true", "NODE_LIMIT": "1", "LOG_LEVEL": "debug",
	})
	began := time.Now()
	d := startDaemon(t, env, web)
	if took := time.Since(began); took < startWait {
		t.Fatalf("the web UI answered after %v, before the bound %v", took, startWait)
	}
	if !strings.Contains(d.logs.String(), "msg=ha2fabric.start_unsynced") {
		t.Fatalf("no start_unsynced line\n%s", d.logs.String())
	}
	if st := d.status("/api/v1/node/status"); !st.warned(warningStartUnsynced, "") {
		t.Fatalf("no %s warning", warningStartUnsynced)
	}
	// A Create with Home Assistant down answers within its own bound.
	began = time.Now()
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	if took := time.Since(began); took > createWait+nodeStart/3 {
		t.Fatalf("the Create took %v with Home Assistant down, bound %v", took, createWait)
	}
	if st := d.status("/api/v1/node/status"); !st.warned(warningStartUnsynced, "node alexa: ") {
		t.Fatalf("no %s warning of the registry node", warningStartUnsynced)
	}
	srv.Up()
	d.eventually("the first sync after Home Assistant's return", func() bool {
		ids, _ := d.endpointIDs("/api/v1/node")
		return strings.Contains(d.logs.String(), "msg=bridge.synced") && len(ids) > 0
	})
	d.stop()
}

// waitedOf is the waited of the start_unsynced line of the node key
// (the configured node's line, key "", carries no node attribute).
func waitedOf(t *testing.T, logs, key string) time.Duration {
	t.Helper()
	for line := range strings.Lines(logs) {
		if !strings.Contains(line, "msg=ha2fabric.start_unsynced") {
			continue
		}
		if (key == "") == strings.Contains(line, " node=") || (key != "" && !strings.Contains(line, " node="+key+" ")) {
			continue
		}
		m := regexp.MustCompile(`waited=(\S+)`).FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("start_unsynced without waited: %s", line)
		}
		d, err := time.ParseDuration(m[1])
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	t.Fatalf("no start_unsynced line of node %q\n%s", key, logs)
	return 0
}

// TestStartWaitIsOneDeadlineForEveryNode (brief W99 §2, T4 as built): the
// daemon start's nodes share one deadline. With Home Assistant down the
// configured node waits the whole bound and the registry node, launched
// after it, finds it spent: the start takes one bound, not one per node.
func TestStartWaitIsOneDeadlineForEveryNode(t *testing.T) {
	srv := hatest.New(t)
	web := freePort(t, "tcp")
	env := config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(t.TempDir(), "ha2fabric.db"),
		"LISTEN": freePort(t, "udp"), "WEB_LISTEN": web, "WEB_ADMIN": "true", "NODE_LIMIT": "1", "LOG_LEVEL": "debug",
	})
	d := startDaemon(t, env, web)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.stop()

	shortStartWait(t, 3*time.Second)
	srv.Down()
	d = startDaemon(t, env, web)
	logs := d.logs.String()
	if w := waitedOf(t, logs, ""); w < startWait-100*time.Millisecond {
		t.Fatalf("the configured node waited %v, want the bound %v", w, startWait)
	}
	if w := waitedOf(t, logs, "alexa"); w > startWait/2 {
		t.Fatalf("the registry node waited %v of its own: the start has one deadline (%v), not one per node", w, startWait)
	}
	d.stop()
}

// TestStopDuringTheStartWait (brief W99 §2): a stop while the node waits
// for Home Assistant is an ordinary stop — exit 0, well before the bound,
// and the unstarted node never starts.
func TestStopDuringTheStartWait(t *testing.T) {
	restoreSeams(t)
	srv := hatest.New(t)
	srv.Down()
	env := config.MapEnv(map[string]string{
		"HA_URL": srv.URL(), "HA_TOKEN": hatest.Token, "STORE_PATH": filepath.Join(t.TempDir(), "ha2fabric.db"),
		"LISTEN": freePort(t, "udp"), "WEB_LISTEN": "",
	})
	started := false
	startNode = func(*node.Node, context.Context) error {
		started = true
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var logs safeBuffer
	began := time.Now()
	if code := run(ctx, nil, env, io.Discard, &logs); code != 0 {
		t.Fatalf("exit %d\n%s", code, logs.String())
	}
	if took := time.Since(began); took > startWait/4 {
		t.Fatalf("the stop during the wait took %v", took)
	}
	if started || !strings.Contains(logs.String(), "during=start") {
		t.Fatalf("started %v; no stop during the start\n%s", started, logs.String())
	}
}
