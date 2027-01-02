// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package nodes_test

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/nodes"
)

const (
	alexa = `{"key":"alexa","label":"Alexa","listen":":5541","discriminator":1,"passcode":34567890}`
	echo  = `{"key":"echo","label":"Echo","listen":":5542","discriminator":2,"passcode":34567891}`
)

func list(of ...string) string { return `{"version":2,"nodes":[` + strings.Join(of, ",") + `]}` }

func leaving(node string) string { return strings.TrimSuffix(node, "}") + `,"state":"deleting"}` }

// put writes files into a directory of its own.
func put(t *testing.T, files map[string]string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func content(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func keys(r *nodes.Registry) []string {
	out := make([]string, 0, r.Len())
	for _, n := range r.Nodes() {
		out = append(out, n.Key)
	}
	return out
}

func logged(t *testing.T, dir string) (r *nodes.Registry, log string) {
	t.Helper()
	var buf bytes.Buffer
	r, err := nodes.Open(dir, slog.New(slog.NewTextHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return r, buf.String()
}

// TestFilesOfReleases: the file each release wrote is read as it is, without a
// finding, and stays byte for byte until a node changes.
func TestFilesOfReleases(t *testing.T) {
	for release, want := range map[string]nodes.Node{
		"v0.6.3":  {Discriminator: 3955, Passcode: 80758783},
		"v0.7.0":  {Discriminator: 591, Passcode: 78411968},
		"v0.12.0": {Discriminator: 1313, Passcode: 42607712},
		"v0.16.0": {Discriminator: 1142, Passcode: 36913187},
		"v0.21.0": {Discriminator: 1136, Passcode: 39353519},
	} {
		t.Run(release, func(t *testing.T) {
			was := content(t, "testdata", release, nodes.File)
			dir := put(t, map[string]string{nodes.File: was, "ha2fabric-alexa.db": ""})
			r, log := logged(t, dir)
			got := r.Nodes()
			if len(got) != 1 || got[0].CreatedAt.IsZero() {
				t.Fatalf("read %+v", got)
			}
			want.Key, want.Label, want.Listen, want.CreatedAt = "alexa", "Alexa", ":5541", got[0].CreatedAt
			if got[0] != want {
				t.Errorf("read %+v, want %+v", got[0], want)
			}
			if rec, ok := r.Recovered(); ok || log != "" || r.Unlisted("ha2fabric.db") != nil {
				t.Errorf("a finding: %+v, unlisted %v, log %s", rec, r.Unlisted("ha2fabric.db"), log)
			}
			if now := content(t, dir, nodes.File); now != was {
				t.Errorf("rewritten: %s", now)
			}
			if kept := content(t, dir, nodes.File+".bak"); kept != was {
				t.Errorf("the last-good copy: %s", kept)
			}
		})
	}
}

// TestDamagedFileReadFromTheCopy: a file that is damaged, emptied or gone comes
// back from its last-good copy, the damaged one stays beside it, and the next
// start has no finding.
func TestDamagedFileReadFromTheCopy(t *testing.T) {
	for name, damage := range map[string]func(path string) error{
		"emptied": func(p string) error { return os.Truncate(p, 0) },
		"cut":     func(p string) error { return os.Truncate(p, 40) },
		"gone":    os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			dir := put(t, map[string]string{nodes.File: list(alexa, echo)})
			open(t, dir) // a start keeps what it read
			if err := damage(filepath.Join(dir, nodes.File)); err != nil {
				t.Fatal(err)
			}
			var damaged string
			if name != "gone" {
				damaged = content(t, dir, nodes.File)
			}
			r, log := logged(t, dir)
			rec, ok := r.Recovered()
			if got := keys(r); !slices.Equal(got, []string{"alexa", "echo"}) || !ok || rec.Restored == "" || !strings.Contains(rec.Message(), "may be missing") || !strings.Contains(log, "level=ERROR") {
				t.Fatalf("nodes %v, recovered %+v %v\n%s", got, rec, ok, log)
			}
			if name != "gone" {
				if aside := content(t, rec.MovedTo); aside != damaged {
					t.Errorf("set aside %q, was %q", aside, damaged)
				}
			}
			r, log = logged(t, dir)
			if _, ok := r.Recovered(); ok || r.Len() != 2 || log != "" {
				t.Errorf("the next start: %v\n%s", keys(r), log)
			}
		})
	}
}

// TestDamagedFileWithoutACopy: nothing to read the nodes from is said at every
// start, and the nodes' stores are named and stay.
func TestDamagedFileWithoutACopy(t *testing.T) {
	dir := put(t, map[string]string{nodes.File: "", "ha2fabric-alexa.db": "x", "ha2fabric-home.db": "x"})
	for _, start := range []string{"first", "second"} {
		r, log := logged(t, dir)
		rec, ok := r.Recovered()
		if !ok || rec.MovedTo == "" || rec.Restored != "" || !strings.Contains(rec.Message(), "are off") || !strings.Contains(log, "level=ERROR") {
			t.Fatalf("%s start: %+v %v\n%s", start, rec, ok, log)
		}
		if got := r.Unlisted("ha2fabric-home.db"); !slices.Equal(got, []string{"ha2fabric-alexa.db"}) {
			t.Fatalf("%s start: unlisted %v", start, got)
		}
	}
}

// TestDamagedFileInAReadOnlyDirectory: the copy is read although nothing can be
// moved or written.
func TestDamagedFileInAReadOnlyDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory its own user cannot write")
	}
	for name, files := range map[string]map[string]string{
		"with a copy": {nodes.File: "", nodes.File + ".bak": list(alexa)},
		"without one": {nodes.File: ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := put(t, files)
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
			r, _ := logged(t, dir)
			rec, ok := r.Recovered()
			if r.Len() != len(files)-1 || !ok || rec.MovedTo != "" || !strings.Contains(rec.Message(), "could not be moved aside") {
				t.Fatalf("nodes %v, %+v %v", keys(r), rec, ok)
			}
		})
	}
}

// TestDamagedFileIsNotOverwritten: a file damaged under a running daemon is set
// aside by the next change, and the last-good copy does not come from it.
func TestDamagedFileIsNotOverwritten(t *testing.T) {
	dir := put(t, map[string]string{nodes.File: list(alexa)})
	r := open(t, dir)
	if err := os.WriteFile(filepath.Join(dir, nodes.File), []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.Rename("alexa", "Echo"); err != nil {
		t.Fatal(err)
	}
	aside, _ := filepath.Glob(filepath.Join(dir, nodes.File+".corrupt-*"))
	if len(aside) != 1 || content(t, aside[0]) != "{damaged" {
		t.Fatalf("set aside %v", aside)
	}
	if got := content(t, dir, nodes.File+".bak"); got != list(alexa) {
		t.Fatalf("the copy holds %s", got)
	}
}

// TestDeleteOnlyTheCopyKnows: the last-good copy can be older than the store
// beside it, so a delete it holds does not remove a store that is there; one
// without a store ends.
func TestDeleteOnlyTheCopyKnows(t *testing.T) {
	dir := put(t, map[string]string{nodes.File: "", nodes.File + ".bak": list(leaving(alexa), leaving(echo)), "ha2fabric-alexa.db": "a newer node's"})
	for _, start := range []string{"first", "second"} {
		r := open(t, dir)
		got := r.Nodes()
		if len(got) != 2 || got[0].State != "" || got[1].State != nodes.Deleting {
			t.Fatalf("%s start: %+v", start, got)
		}
	}

	// The file itself is the word on a delete.
	dir = put(t, map[string]string{nodes.File: list(leaving(alexa)), "ha2fabric-alexa.db": "x"})
	if got := open(t, dir).Nodes(); got[0].State != nodes.Deleting {
		t.Fatalf("read from the file: %+v", got)
	}
}

// TestLaterVersion: a file of a later version is read as far as this one
// understands it, and says so.
func TestLaterVersion(t *testing.T) {
	dir := put(t, map[string]string{nodes.File: `{"version":3,"more":1,"nodes":[` + strings.TrimSuffix(alexa, "}") + `,"state":"resting","colour":"red"}]}`})
	r, log := logged(t, dir)
	rec, ok := r.Recovered()
	if r.Len() != 1 || !ok || rec.Version != 3 || !strings.Contains(rec.Message(), "version 3") || !strings.Contains(log, "nodes.version") {
		t.Fatalf("nodes %v, %+v %v\n%s", keys(r), rec, ok, log)
	}
}

// TestRecordStates: what is under way with a node is in the file at each step.
func TestRecordStates(t *testing.T) {
	dir := t.TempDir()
	r := open(t, dir)
	r.SetSources(nil, func(string, string) bool { return true }, nil)
	n, err := r.Allocate("Alexa", nodes.Configured{Listen: ":5540"})
	if err != nil {
		t.Fatal(err)
	}
	if n.Serial == "" || n.State != nodes.Creating {
		t.Fatalf("allocated %+v", n)
	}
	step := func(what string, err error, want nodes.Node) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		want.Key, want.Listen, want.Discriminator, want.Passcode, want.Serial, want.CreatedAt = n.Key, n.Listen, n.Discriminator, n.Passcode, n.Serial, n.CreatedAt
		mem, _ := r.Node("alexa")
		if disk := open(t, dir).Nodes(); len(disk) != 1 || disk[0] != want || mem != want {
			t.Fatalf("%s: the file %+v, the registry %+v, want %+v", what, disk, mem, want)
		}
	}
	step("added", r.Add(n), nodes.Node{Label: "Alexa", State: nodes.Creating})
	step("created", r.Created("alexa"), nodes.Node{Label: "Alexa"})
	step("renamed", r.Rename("alexa", "Echo"), nodes.Node{Label: "Echo", LabelPending: true})
	step("another label taken", r.Labelled("alexa", "Alexa"), nodes.Node{Label: "Echo", LabelPending: true})
	step("the label taken", r.Labelled("alexa", "Echo"), nodes.Node{Label: "Echo"})
	step("leaving", r.Delete("alexa"), nodes.Node{Label: "Echo", State: nodes.Deleting})
	step("leaving, no store of a create", r.Created("alexa"), nodes.Node{Label: "Echo", State: nodes.Deleting})
	if err := r.Remove("alexa"); err != nil {
		t.Fatal(err)
	}
	if got := open(t, dir).Nodes(); len(got) != 0 {
		t.Fatalf("removed: %+v", got)
	}
	if _, ok := r.Node("alexa"); ok {
		t.Fatal("removed and still there")
	}
}
