// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package nodes_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/nodes"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// TestSecretFileModesTightened: nodes.json and passcode.json hold
// passcodes; one that is there with a wider mode — a restored backup, a
// copy — is set to 0600 when read, and so is a file moved aside as
// corrupt.
func TestSecretFileModesTightened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes on Windows")
	}
	dir := t.TempDir()
	r := open(t, dir)
	n, err := r.Allocate("Alexa", nodes.Configured{Listen: "127.0.0.1:5540", Discriminator: 3840})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(n); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.ConfiguredPasscode(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{nodes.File, nodes.PasscodeFile} {
		if err := os.Chmod(filepath.Join(dir, f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r = open(t, dir)
	if len(r.Nodes()) != 1 {
		t.Fatal("the registry lost its node")
	}
	if _, created, err := r.ConfiguredPasscode(); err != nil || created {
		t.Fatalf("passcode: created %v, %v", created, err)
	}
	for _, f := range []string{nodes.File, nodes.PasscodeFile} {
		if m := mode(t, filepath.Join(dir, f)); m != 0o600 {
			t.Errorf("%s is %v after a read", f, m)
		}
	}

	// A file moved aside keeps the passcodes it holds: 0600 as well.
	if err := os.WriteFile(filepath.Join(dir, nodes.File), []byte(`{"nodes": [{"key": "x", "passcode": 1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	open(t, dir)
	aside, _ := filepath.Glob(filepath.Join(dir, nodes.File+".corrupt-*"))
	if len(aside) != 1 {
		t.Fatalf("aside %v", aside)
	}
	if m := mode(t, aside[0]); m != 0o600 {
		t.Errorf("the file moved aside is %v", m)
	}
}

// TestTemporaryFilesRemoved: what a write cut short left beside the node
// list and the passcode file holds passcodes and goes at the next start;
// every other file stays.
func TestTemporaryFilesRemoved(t *testing.T) {
	dir := t.TempDir()
	temps := []string{nodes.File + ".tmp-1", nodes.PasscodeFile + ".tmp-22"}
	others := []string{"notes.tmp-3", nodes.File + ".tmp-x", "selection.json"}
	for _, f := range append(others, temps...) {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	open(t, dir)
	for _, f := range temps {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			t.Errorf("%s is left", f)
		}
	}
	for _, f := range others {
		if _, err := os.Lstat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

// TestWriteWithoutDirectorySync: on a file system that does not sync a
// directory the node list is written all the same, and the registry agrees
// with the file.
func TestWriteWithoutDirectorySync(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory its own user cannot read")
	}
	dir := t.TempDir()
	r := open(t, dir)
	n, err := r.Allocate("Alexa", nodes.Configured{Listen: "127.0.0.1:5540", Discriminator: 3840})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	err = r.Add(n)
	if cerr := os.Chmod(dir, 0o700); cerr != nil {
		t.Fatal(cerr)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := open(t, dir).Nodes(); len(got) != 1 || r.Len() != 1 {
		t.Fatalf("the file holds %v, the registry %d", got, r.Len())
	}
}
