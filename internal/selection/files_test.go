// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package selection

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/datadir"
)

// readOnly takes mode's missing rights from dir until the test ends.
func readOnly(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory its own user cannot use fully")
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // a directory
}

// TestFollowRetriesTheWrite: a takeover that cannot be written holds in
// memory, and the next sync writes it although the registry did not change.
func TestFollowRetriesTheWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fileName)
	writeFile(t, path, v1)
	s, log := open(t, path)

	// The directory is away, as an unmounted volume.
	if err := os.Rename(dir, dir+".away"); err != nil {
		t.Fatal(err)
	}
	s.Follow(home)
	if !strings.Contains(log.String(), "selection.write_failed") {
		t.Fatalf("log %s", log)
	}
	same(t, "unwritten", enabled(s, home), v1Choices)
	if s.Entries()["aa01"].EntityID != "light.desk" {
		t.Fatalf("not bound: %+v", s.Entries())
	}
	if err := os.Rename(dir+".away", dir); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != v1 {
		t.Fatalf("the file moved: %s", b)
	}

	s.Follow(home)
	again, _ := open(t, path)
	if got, want := again.Entries(), s.Entries(); !maps.Equal(got, want) {
		t.Fatalf("written %+v, want %+v", got, want)
	}
	log.Reset()
	was, _ := os.Stat(path)
	s.Follow(home)
	if now, _ := os.Stat(path); !os.SameFile(was, now) || log.Len() != 0 {
		t.Fatalf("written once more; log %s", log)
	}
}

// TestFollowAfterClose: a sync that ends after the node was deleted writes no
// file.
func TestFollowAfterClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, v1)
	s, _ := open(t, path)
	s.Close()
	s.Follow(home)
	if b, _ := os.ReadFile(path); string(b) != v1 {
		t.Fatalf("a closed store wrote %s", b)
	}
}

// TestTwoChoicesForOneEntity: a file edited by hand, or half taken over, can
// hold two choices for one entity; the "off" stays, whichever is read first.
func TestTwoChoicesForOneEntity(t *testing.T) {
	registry := Registry{"light.new": "x1"}
	for name, body := range map[string]string{
		"by its id, off first":        `{"version": 2, "entities": {"light.new": {"enabled": false, "id": "x1"}, "x1": {"enabled": true, "id": "x1"}}}`,
		"by its id, off last":         `{"version": 2, "entities": {"light.new": {"enabled": true, "id": "x1"}, "x1": {"enabled": false, "id": "x1"}}}`,
		"at the takeover, off first":  `{"version": 1, "entities": {"light.new": {"enabled": false}, "light.old": {"enabled": true, "id": "x1"}}}`,
		"at the takeover, off last":   `{"version": 1, "entities": {"light.new": {"enabled": true}, "light.old": {"enabled": false, "id": "x1"}}}`,
		"at the takeover, both named": `{"version": 1, "entities": {"light.new": {"enabled": false, "name": "a"}, "light.old": {"enabled": false, "id": "x1"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), fileName)
			writeFile(t, path, body)
			s, _ := open(t, path)
			s.Follow(registry)
			for what, s := range map[string]*Store{"this start": s, "the next": first(open(t, path))} {
				same(t, what, enabled(s, registry), map[string]bool{"light.new": false})
				if len(s.Entries()) != 1 {
					t.Fatalf("%s: %+v", what, s.Entries())
				}
			}
		})
	}
}

func first[A, B any](a A, _ B) A { return a }

// TestEntityIDTakenOver: when an entity is renamed to an entity id another
// choice was stored under, the id is its own: the choice of a registered
// entity that is gone is kept by its registry id, for its return, and that of
// an entity without an entry goes.
func TestEntityIDTakenOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	s, _ := open(t, path)
	was := Registry{"light.a": "a1", "light.b": "b1", "light.c": "c1"}
	if err := s.Set(was, map[string]Entry{"light.a": {Enabled: true}, "light.b": {}, "light.c": {}, "light.yaml": {Enabled: true}}, nil); err != nil {
		t.Fatal(err)
	}
	// light.a is gone and light.b has its entity id; light.c has light.yaml's.
	now := Registry{"light.a": "b1", "light.yaml": "c1"}
	s.Follow(now)
	for what, s := range map[string]*Store{"this start": s, "the next": first(open(t, path))} {
		same(t, what, enabled(s, now), map[string]bool{"light.a": false, "light.yaml": false})
		got := s.Entries()
		if ids := slices.Sorted(maps.Keys(got)); !slices.Equal(ids, []string{"a1", "b1", "c1"}) || got["a1"].EntityID != "" || got["b1"].EntityID != "light.a" || got["c1"].EntityID != "light.yaml" {
			t.Fatalf("%s: %+v", what, got)
		}
		back := Registry{"light.a": "b1", "light.yaml": "c1", "light.a_2": "a1"}
		same(t, what+", the entity back", enabled(s, back), map[string]bool{"light.a": false, "light.yaml": false, "light.a_2": true})
	}
}

// TestNameCutOnACharacter: a name cut to MaxName ends with a whole character.
func TestNameCutOnACharacter(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, `{"version": 2, "entities": {"light.a": {"enabled": true, "name": "x`+strings.Repeat("é", MaxName)+`"}}}`)
	s, _ := open(t, path)
	if got, want := s.Entries()["light.a"].Name, "x"+strings.Repeat("é", (MaxName-1)/2); got != want {
		t.Fatalf("name of %d bytes %q", len(got), got)
	}
}

// TestDamagedCopyAlone: a missing file beside a last-good copy that does not
// parse starts empty and says so.
func TestDamagedCopyAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path+datadir.CopySuffix, `{trunc`)
	s, log := open(t, path)
	r, ok := s.Recovered()
	if !ok || !r.Missing || r.Restored != "" || r.Err == "" || len(s.Entries()) != 0 || !strings.Contains(r.Message(), "exposed again") {
		t.Fatalf("recovered %+v %v: %q", r, ok, r.Message())
	}
	if !strings.Contains(log.String(), "selection.missing") {
		t.Fatalf("log %s", log)
	}
}

// TestRecoveryInAReadOnlyDirectory: a last-good copy applies although it
// cannot be written back, also in place of a damaged file that cannot be moved
// aside; a later write moves that one first.
func TestRecoveryInAReadOnlyDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileName)
	writeFile(t, path+datadir.CopySuffix, v1)
	damaged := filepath.Join(dir, "damaged.json")
	writeFile(t, damaged, `{trunc`)
	writeFile(t, damaged+datadir.CopySuffix, v1)
	readOnly(t, dir, 0o500)
	s, log := open(t, path)
	same(t, "from the copy", enabled(s, home), v1Choices)
	if !strings.Contains(log.String(), "selection.restore_failed") {
		t.Fatalf("log %s", log)
	}
	s, log = open(t, damaged)
	same(t, "from the damaged file's copy", enabled(s, home), v1Choices)
	if r, _ := s.Recovered(); r.MovedTo != "" || r.Restored == "" || !strings.Contains(r.Message(), "could not be moved aside") || !strings.Contains(log.String(), "selection.not_moved") {
		t.Fatalf("recovered %+v: %s\n%s", r, r.Message(), log)
	}
	if err := s.Set(home, map[string]Entry{"light.desk": {}}, nil); err == nil {
		t.Fatal("a write into a read-only directory")
	}
	if b, _ := os.ReadFile(damaged); string(b) != `{trunc` {
		t.Fatalf("the damaged file now holds %s", b)
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory
		t.Fatal(err)
	}
	if err := s.Set(home, map[string]Entry{"light.desk": {}}, nil); err != nil {
		t.Fatal(err)
	}
	aside, _ := filepath.Glob(damaged + ".corrupt-*")
	if len(aside) != 1 {
		t.Fatalf("moved aside %v", aside)
	}
	if b, _ := os.ReadFile(aside[0]); string(b) != `{trunc` {
		t.Fatalf("aside holds %s", b)
	}
}

// TestCopyThatCannotBeKept: a last-good copy that cannot be written is logged,
// and the change is stored all the same.
func TestCopyThatCannotBeKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, v1)
	// A directory that is not empty cannot be replaced by a file.
	if err := os.MkdirAll(filepath.Join(path+datadir.CopySuffix, "full"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, log := open(t, path)
	s.Follow(home)
	if !strings.Contains(log.String(), "selection.backup_failed") || strings.Contains(log.String(), "selection.write_failed") {
		t.Fatalf("log %s", log)
	}
	again, _ := open(t, path)
	same(t, "stored", enabled(again, home), v1Choices)
}

// TestDirectoryThatDoesNotSync: the file is in place, so the change is taken
// and only logged as not durable.
func TestDirectoryThatDoesNotSync(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileName)
	s, log := open(t, path)
	readOnly(t, dir, 0o300) // written and entered, not read: not synced
	if err := s.Set(home, map[string]Entry{"light.desk": {Enabled: true}}, nil); err != nil {
		t.Fatal(err)
	}
	if l := log.String(); !strings.Contains(l, "selection.not_synced") {
		t.Fatalf("log %s", l)
	}
	again, _ := open(t, path)
	for what, s := range map[string]*Store{"the store": s, "the file": again} {
		same(t, what, enabled(s, home), map[string]bool{"light.desk": true})
	}
}

// TestTemporaryFiles: what a killed write left stays when the file is only
// read, which another process may do beside the daemon, and goes when the daemon
// opens it; other files stay.
func TestTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileName)
	for _, f := range []string{path + ".tmp-1", path + datadir.CopySuffix + ".tmp-2", filepath.Join(dir, "other.json.tmp-3")} {
		writeFile(t, f, "{")
	}
	left := func() int {
		names, _ := filepath.Glob(filepath.Join(dir, "*.tmp-*"))
		return len(names)
	}
	if _, err := Read(path, quietLog); err != nil || left() != 3 {
		t.Fatalf("%d left by Read, %v", left(), err)
	}
	open(t, path)
	if left() != 1 {
		t.Fatalf("%d left by Open", left())
	}
}

// TestReadChangesNothing: a reader beside a running daemon takes the last-good
// copy for a damaged file and leaves both as they are.
func TestReadChangesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileName)
	writeFile(t, path, `{trunc`)
	writeFile(t, path+datadir.CopySuffix, v1)
	s, err := Read(path, quietLog)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "from the copy", enabled(s, home), v1Choices)
	names, _ := filepath.Glob(filepath.Join(dir, "*"))
	if b, _ := os.ReadFile(path); string(b) != `{trunc` || len(names) != 2 {
		t.Fatalf("the file holds %s beside %v", b, names)
	}
}

// TestFirstWriteIsKept: a file damaged after its first write comes back whole,
// so an entity turned off stays off.
func TestFirstWriteIsKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	s, _ := open(t, path)
	if err := s.Set(nil, map[string]Entry{"lock.front_door": {}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	s, _ = open(t, path)
	same(t, "after the damage", enabled(s, nil), map[string]bool{"lock.front_door": false})
}

// TestDamageWithoutACopyIsNamedAgain: when the overrides are lost, every start
// says so until the selection is saved again.
func TestDamageWithoutACopyIsNamedAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, "")
	for _, start := range []string{"first", "second"} {
		s, _ := open(t, path)
		if r, ok := s.Recovered(); !ok || r.MovedTo == "" || !strings.Contains(r.Message(), "exposed again") {
			t.Fatalf("%s start: %+v %v", start, r, ok)
		}
	}
	s, _ := open(t, path)
	if err := s.Set(nil, map[string]Entry{"light.a": {}}, nil); err != nil {
		t.Fatal(err)
	}
	s, _ = open(t, path)
	if r, ok := s.Recovered(); ok {
		t.Fatalf("after a save: %+v", r)
	}
}

// TestFileModes: a file or last-good copy readable beyond the daemon's user is
// its alone after Open.
func TestFileModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes on Windows")
	}
	path := filepath.Join(t.TempDir(), fileName)
	files := []string{path, path + datadir.CopySuffix}
	for _, f := range files {
		writeFile(t, f, v1)
		if err := os.Chmod(f, 0o644); err != nil { //nolint:gosec // the mode under test
			t.Fatal(err)
		}
	}
	_, log := open(t, path)
	for _, f := range files {
		if fi, err := os.Stat(f); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, fi.Mode(), err)
		}
	}
	if strings.Count(log.String(), "selection.mode_tightened") != 2 {
		t.Errorf("log %s", log)
	}
}
