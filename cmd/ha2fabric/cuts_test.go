// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
	"thingfabric.dev/go-ha2fabric/internal/nodes"
)

// filesOf are the files in dir that carry key in their name.
func filesOf(t *testing.T, dir, key string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, "*-"+key+".*"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range m {
		m[i] = filepath.Base(m[i])
	}
	return m
}

// records is nodes.json as it is on disk, read beside a running daemon.
func records(t *testing.T, dir string) []nodes.Node {
	t.Helper()
	var f struct {
		Nodes []nodes.Node `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(dir, nodes.File))), &f); err != nil {
		t.Fatal(err)
	}
	return f.Nodes
}

// TestCreateCutShort: a daemon killed at any step of a create leaves a node the
// next start begins, with its store or without.
func TestCreateCutShort(t *testing.T) {
	for _, cut := range []string{"the record is written", "the store is made"} {
		t.Run(cut, func(t *testing.T) {
			srv := hatest.New(t)
			m, web := startsEnv(t, map[string]string{"HA_URL": srv.URL()})
			dir := filepath.Dir(m["STORE_PATH"])
			srv.Down() // the create waits for the node's start
			d, kill := startProcess(t, m, web)
			go func() { _, _, _ = d.do(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`) }()
			d.eventually("the store is there", func() bool { return slices.Contains(filesOf(t, dir, "alexa"), "ha2fabric-alexa.db") })
			was := records(t, dir)
			kill()
			if len(was) != 1 || was[0].Key != "alexa" {
				t.Fatalf("a store without a record: %+v", was)
			}
			if cut == "the record is written" {
				for _, f := range filesOf(t, dir, "alexa") {
					if err := os.Remove(filepath.Join(dir, f)); err != nil {
						t.Fatal(err)
					}
				}
				was[0].State = nodes.Creating
				b, err := json.Marshal(map[string]any{"version": nodes.Version, "nodes": was})
				if err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(dir, nodes.File), string(b), 0o600)
			}
			srv.Up()
			d = startDaemon(t, config.MapEnv(m), web)
			st := d.status("/api/v1/node/status")
			if d.state("alexa") != "running" || len(st.Warnings) != 0 {
				t.Errorf("alexa is %q, warnings %+v", d.state("alexa"), st.Warnings)
			}
			if now := records(t, dir); len(now) != 1 || now[0].State != "" || now[0].Passcode != was[0].Passcode {
				t.Errorf("the record %+v, was %+v", now, was)
			}
			d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusNoContent)
			if left := filesOf(t, dir, "alexa"); len(left) != 0 {
				t.Errorf("its delete leaves %v", left)
			}
			d.stop()
		})
	}
}

// TestDeleteCutShort: a delete that ends at any of its steps is finished by the
// next start: the node is not served again, and nothing of it stays.
func TestDeleteCutShort(t *testing.T) {
	// A directory that is not empty does not go, so the removal ends at the
	// file of its name.
	for cut, file := range map[string]string{
		"before the snapshot":    "ha2fabric-alexa.db.snapshot",
		"after the store":        "ha2fabric-alexa.db-journal",
		"after the selection":    "selection-alexa.json.bak",
		"before the record goes": nodes.File,
	} {
		t.Run(cut, func(t *testing.T) {
			restoreSeams(t)
			env, web := registryEnv(t, hatest.New(t))
			p, _ := env("STORE_PATH")
			dir := filepath.Dir(p)
			block := filepath.Join(dir, file)
			d := startDaemon(t, env, web)
			var record string
			stopNode = func(n *node.Node, ctx context.Context) error {
				stopNode = (*node.Node).Stop
				err := n.Stop(ctx)
				record = read(t, filepath.Join(dir, nodes.File))
				if rerr := os.Remove(block); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
					t.Error(rerr)
				}
				if merr := os.MkdirAll(filepath.Join(block, "x"), 0o700); merr != nil {
					t.Error(merr)
				}
				return err
			}
			d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusInternalServerError)
			if !strings.Contains(record, `"state": "deleting"`) {
				t.Errorf("the record while the node goes: %s", record)
			}
			if st := d.status("/api/v1/node/status"); d.state("alexa") != "disabled" || !st.warned(warningNodeDeleteUnfinished, "node alexa: ") {
				t.Errorf("alexa is %q, warnings %+v", d.state("alexa"), st.Warnings)
			}
			d.stop()
			if err := os.RemoveAll(block); err != nil {
				t.Fatal(err)
			}
			if file == nodes.File {
				write(t, block, record, 0o600)
			}

			d = startDaemon(t, env, web)
			if l := d.nodes(); len(l.Nodes) != 1 {
				t.Errorf("the node is back: %+v", l.Nodes[1:])
			}
			d.logged("level=WARN", "ha2fabric.node_deleted", "node=alexa")
			if left, rec := filesOf(t, dir, "alexa"), records(t, dir); len(left) != 0 || len(rec) != 0 {
				t.Errorf("left %v, records %+v", left, rec)
			}
			d.stop()
		})
	}
}

// TestDeleteKilledWhileItLeaves: a daemon killed after a delete's first write,
// with the node still whole, ends the delete at its next start; one that cannot
// yet says so and the web UI repeats it.
func TestDeleteKilledWhileItLeaves(t *testing.T) {
	env, web := registryEnv(t, hatest.New(t))
	p, _ := env("STORE_PATH")
	dir := filepath.Dir(p)
	r, err := nodes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Delete("alexa"); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(dir, "ha2fabric-alexa.db-wal")
	if err := os.MkdirAll(filepath.Join(block, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	d := startDaemon(t, env, web)
	if st := d.status("/api/v1/node/status"); d.state("alexa") != "disabled" || !st.warned(warningNodeDeleteUnfinished, "node alexa: ") {
		t.Errorf("alexa is %q, warnings %+v\n%s", d.state("alexa"), st.Warnings, d.logs)
	}
	if err := os.RemoveAll(block); err != nil {
		t.Fatal(err)
	}
	d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusNoContent)
	if left := filesOf(t, dir, "alexa"); len(left) != 0 || len(records(t, dir)) != 0 || len(d.status("/api/v1/node/status").Warnings) != 0 {
		t.Errorf("left %v", left)
	}
	d.stop()
}

// TestDeleteNotRecorded: a delete whose first write fails changes nothing: the
// node runs on, and the delete can be repeated.
func TestDeleteNotRecorded(t *testing.T) {
	env, web := registryEnv(t, hatest.New(t))
	p, _ := env("STORE_PATH")
	file := filepath.Join(filepath.Dir(p), nodes.File)
	d := startDaemon(t, env, web)
	was := read(t, file)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o700); err != nil {
		t.Fatal(err)
	}
	d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusInternalServerError)
	if d.state("alexa") != "running" {
		t.Errorf("alexa is %q", d.state("alexa"))
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	write(t, file, was, 0o600)
	d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusNoContent)
	d.stop()
}

// serves reports whether the node of key serves label as its NodeLabel.
func (d *daemon) serves(key, label string) bool {
	d.t.Helper()
	b := d.want(http.MethodGet, "/api/v1/nodes/"+key+"/endpoints/0", "", http.StatusOK)
	return strings.Contains(string(b), `"`+label+`"`)
}

// TestRenameOfANodeThatIsOff: a node that is off when it is renamed serves the
// new name once it runs, also over a name its store holds.
func TestRenameOfANodeThatIsOff(t *testing.T) {
	restoreSeams(t)
	env, web := registryEnv(t, hatest.New(t))
	p, _ := env("STORE_PATH")
	dir := filepath.Dir(p)
	d := startDaemon(t, env, web)
	d.want(http.MethodPut, "/api/v1/nodes/alexa/label", `{"label":"Echo"}`, http.StatusNoContent)
	if rec := records(t, dir)[0]; rec.LabelPending {
		t.Errorf("the running node took the name: %+v", rec)
	}
	d.stop()

	newNode = func(ctx context.Context, c node.Config) (*node.Node, error) {
		if sp, ok := c.Store.(node.StorePath); ok && strings.HasSuffix(sp.Path, "-alexa.db") {
			return nil, errors.New("the sentinel's store")
		}
		return node.New(ctx, c)
	}
	d = startDaemon(t, env, web)
	if d.state("alexa") != "disabled" {
		t.Fatalf("alexa is %q", d.state("alexa"))
	}
	d.want(http.MethodPut, "/api/v1/nodes/alexa/label", `{"label":"Kitchen"}`, http.StatusNoContent)
	d.logged("level=WARN", "ha2fabric.node_renamed", "node=alexa")
	d.stop()

	newNode = node.New
	d = startDaemon(t, env, web)
	if !d.serves("alexa", "Kitchen") || d.nodes().Nodes[1].Label != "Kitchen" {
		t.Errorf("the node does not serve its name; listed %+v", d.nodes().Nodes[1])
	}
	if rec := records(t, dir)[0]; rec.LabelPending {
		t.Errorf("handed over and still pending: %+v", rec)
	}
	d.stop()
}

// TestRenameCutShort: a daemon killed between the record and the node hands the
// name over at the next start, once: a name a controller wrote after that stays.
func TestRenameCutShort(t *testing.T) {
	restoreSeams(t)
	env, web := registryEnv(t, hatest.New(t))
	p, _ := env("STORE_PATH")
	dir := filepath.Dir(p)
	d := startDaemon(t, env, web)
	d.want(http.MethodPut, "/api/v1/nodes/alexa/label", `{"label":"Echo"}`, http.StatusNoContent)
	d.stop()
	r, err := nodes.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Rename("alexa", "Kitchen"); err != nil {
		t.Fatal(err)
	}
	d = startDaemon(t, env, web)
	if !d.serves("alexa", "Kitchen") {
		t.Error("the name did not reach the node")
	}
	d.stop()

	newNode = func(ctx context.Context, c node.Config) (*node.Node, error) {
		n, err := node.New(ctx, c)
		if err == nil && c.BasicInformation.NodeLabel == "Kitchen" {
			err = n.SetNodeLabel(ctx, "Bedroom") // what a controller's write leaves in the store
		}
		return n, err
	}
	d = startDaemon(t, env, web)
	if !d.serves("alexa", "Bedroom") {
		t.Error("the start took the controller's name back")
	}
	d.stop()
}

// TestRenamedNodeKeepsItsNameOverAnErase: the erased store takes the name of
// the rename, not that of the daemon's start.
func TestRenamedNodeKeepsItsNameOverAnErase(t *testing.T) {
	env, web := registryEnv(t, hatest.New(t))
	d := startDaemon(t, env, web)
	d.want(http.MethodPut, "/api/v1/nodes/alexa/label", `{"label":"Echo"}`, http.StatusNoContent)
	d.want(http.MethodPost, "/api/v1/nodes/alexa/maintenance/erase", eraseBody, http.StatusNoContent)
	d.awaitRunning()
	if !d.serves("alexa", "Echo") {
		t.Error("the erased node has its former name")
	}
	d.stop()
}

// TestNodesOfOneNameAreTwoDevices: every node made has a UniqueID of its own,
// whatever its name; it stays over a restart, and a node from before serial
// numbers keeps the one its store holds.
func TestNodesOfOneNameAreTwoDevices(t *testing.T) {
	restoreSeams(t)
	ids := map[string][]string{}
	newNode = func(ctx context.Context, c node.Config) (*node.Node, error) {
		n, err := node.New(ctx, c)
		if sp, ok := c.Store.(node.StorePath); err == nil && ok {
			ids[filepath.Base(sp.Path)] = append(ids[filepath.Base(sp.Path)], n.UniqueID())
		}
		return n, err
	}
	m, web := startsEnv(t, nil)
	env, dir := config.MapEnv(m), filepath.Dir(m["STORE_PATH"])
	d := startDaemon(t, env, web)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusNoContent)
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.stop()
	first, second := ids["ha2fabric-alexa.db"], ids["ha2fabric-alexa-2.db"]
	if len(first) != 2 || len(second) != 1 || first[0] == first[1] || first[0] == second[0] || first[1] == second[0] {
		t.Fatalf("UniqueIDs %v, %v", first, second)
	}

	// The records without what this version added.
	old := records(t, dir)
	for i := range old {
		old[i].Serial = ""
	}
	b, err := json.Marshal(map[string]any{"nodes": old})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, nodes.File), string(b), 0o600)
	d = startDaemon(t, env, web)
	d.stop()
	if now := ids["ha2fabric-alexa.db"]; now[len(now)-1] != first[1] {
		t.Errorf("another UniqueID after the restart: %v", now)
	}
}

// TestNodeListDamaged: the nodes of a damaged nodes.json run from its last-good
// copy, and the status page says so; without a copy it names their stores at
// every start.
func TestNodeListDamaged(t *testing.T) {
	env, web := registryEnv(t, hatest.New(t))
	p, _ := env("STORE_PATH")
	file := filepath.Join(filepath.Dir(p), nodes.File)
	if err := os.Truncate(file, 0); err != nil {
		t.Fatal(err)
	}
	d := startDaemon(t, env, web)
	if st := d.status("/api/v1/node/status"); d.state("alexa") != "running" || !st.warned(warningNodesCorrupt, nodes.File+" did not parse") {
		t.Errorf("alexa is %q, warnings %+v", d.state("alexa"), st.Warnings)
	}
	d.stop()
	d = startDaemon(t, env, web)
	if st := d.status("/api/v1/node/status"); d.state("alexa") != "running" || len(st.Warnings) != 0 {
		t.Errorf("the next start: alexa is %q, warnings %+v", d.state("alexa"), st.Warnings)
	}
	d.stop()

	for _, f := range []string{file, file + ".bak"} {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		d = startDaemon(t, env, web)
		if st := d.status("/api/v1/node/status"); !st.warned(warningStoreUnlisted, "no node in nodes.json has the store ha2fabric-alexa.db") {
			t.Errorf("warnings %+v", st.Warnings)
		}
		d.logged("level=WARN", "ha2fabric.store_unlisted", "ha2fabric-alexa.db")
		d.stop()
	}
}

// TestPasscodeReplaced: a damaged passcode.json is said on the status page, for
// the codes noted before no longer pair.
func TestPasscodeReplaced(t *testing.T) {
	m, web := startsEnv(t, nil)
	write(t, filepath.Join(filepath.Dir(m["STORE_PATH"]), nodes.PasscodeFile), "", 0o600)
	d := startDaemon(t, config.MapEnv(m), web)
	if st := d.status("/api/v1/node/status"); !st.warned(warningPasscodeReplaced, "") {
		t.Errorf("warnings %+v", st.Warnings)
	}
	d.stop()
}

// TestCreateOnADiskThatFills: a create whose node is not built and whose
// rollback cannot be recorded leaves the node listed, as the record says, and it
// comes up once there is space.
func TestCreateOnADiskThatFills(t *testing.T) {
	restoreSeams(t)
	shortRetries(t)
	m, web := startsEnv(t, nil)
	file := filepath.Join(filepath.Dir(m["STORE_PATH"]), nodes.File)
	d := startDaemon(t, config.MapEnv(m), web)
	var full atomic.Bool
	full.Store(true)
	newNode = func(ctx context.Context, c node.Config) (*node.Node, error) {
		if !full.Load() {
			return node.New(ctx, c)
		}
		if _, err := os.ReadFile(file); err == nil {
			_ = os.Remove(file)
			_ = os.Mkdir(file, 0o700)
		}
		return nil, fmt.Errorf("store: %w", syscall.ENOSPC)
	}
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusInternalServerError)
	if st := d.status("/api/v1/node/status"); d.state("alexa") != "pending" || !st.warned(warningNodeStartRetrying, "node alexa: ") {
		t.Errorf("alexa is %q, warnings %+v", d.state("alexa"), st.Warnings)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	full.Store(false)
	d.awaitRunning()
	d.want(http.MethodDelete, "/api/v1/nodes/alexa", "", http.StatusNoContent)
	d.stop()
}
