// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"thingfabric.dev/go-fabric/node"
)

// TestCreateRollback: a registry node that does not start, or whose
// record cannot be written, is rolled back — the create answers an error,
// no record and no file of the node stay, and the daemon runs on
// (nodes.go fleet.Create).
func TestCreateRollback(t *testing.T) {
	env, web := eraseEnv(t)
	d := startDaemon(t, env, web)
	dir := filepath.Dir(func() string { v, _ := env("STORE_PATH"); return v }())
	leftovers := func() []string {
		m, _ := filepath.Glob(filepath.Join(dir, "*alexa*"))
		return m
	}

	t.Cleanup(func() { newNode = node.New })
	newNode = func(context.Context, node.Config) (*node.Node, error) {
		return nil, errors.New("the sentinel's start fails")
	}
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusInternalServerError)
	newNode = node.New
	if l := d.nodes(); len(l.Nodes) != 1 || len(leftovers()) != 0 {
		t.Fatalf("after a failed start: nodes %+v, files %v", l, leftovers())
	}

	// nodes.json as a directory: the record cannot be written.
	if err := os.Remove(filepath.Join(dir, "nodes.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "nodes.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusInternalServerError)
	if l := d.nodes(); len(l.Nodes) != 1 || len(leftovers()) != 0 {
		t.Fatalf("after a failed write: nodes %+v, files %v", l, leftovers())
	}
	if err := os.Remove(filepath.Join(dir, "nodes.json")); err != nil {
		t.Fatal(err)
	}
	d.want(http.MethodPost, "/api/v1/nodes", `{"label":"Alexa"}`, http.StatusCreated)
	d.stop()
}
