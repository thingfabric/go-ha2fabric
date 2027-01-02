// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package selection

import (
	"bytes"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/datadir"
)

// v1 is a file as version 1 wrote it: entity ids only.
const v1 = `{
  "version": 1,
  "entities": {
    "light.desk": {"enabled": true, "name": "Desk"},
    "light.gone": {"enabled": true},
    "lock.front": {"enabled": false},
    "lock.gone": {"enabled": false},
    "sensor.yaml": {"enabled": true}
  }
}
`

// home is the registry v1's entities have now: sensor.yaml has no entry,
// light.gone and lock.gone are no entities any more.
var home = Registry{"light.desk": "aa01", "lock.front": "aa02", "switch.other": "aa03"}

func open(t *testing.T, path string) (*Store, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	s, err := Open(path, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s, &log
}

func enabled(s *Store, r Registry) map[string]bool {
	on, _ := s.Choices(r)
	return on
}

func same(t *testing.T, what string, got, want map[string]bool) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
}

// v1Choices are v1's overrides on home.
var v1Choices = map[string]bool{"light.desk": true, "light.gone": true, "lock.front": false, "lock.gone": false, "sensor.yaml": true}

// TestTakeover: a file of version 1 applies at the first start as it did,
// and is written back bound to the registry entries, with the old file as the
// last-good copy; the choices then follow a rename, and an entity that takes
// the old entity id gets none of them.
func TestTakeover(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, v1)
	s, log := open(t, path)
	if _, warned := s.Recovered(); warned {
		t.Fatal("the version before is a finding")
	}
	same(t, "before the takeover", enabled(s, home), v1Choices)
	if b, _ := os.ReadFile(path); string(b) != v1 {
		t.Fatal("reading the choices wrote the file")
	}
	s.Follow(home)
	same(t, "after it", enabled(s, home), v1Choices)
	if l := log.String(); !strings.Contains(l, "selection.taken_over") || !strings.Contains(l, "selection.no_registry_entry") || !strings.Contains(l, "light.gone") || strings.Contains(l, "light.desk") {
		t.Fatalf("log %s", l)
	}
	if b, _ := os.ReadFile(path + datadir.CopySuffix); string(b) != v1 {
		t.Fatalf("the last-good copy %s", b)
	}

	again, _ := open(t, path)
	for name, s := range map[string]*Store{"this start": s, "the next": again} {
		moved := Registry{"light.table": "aa01", "light.desk": "aa03", "lock.back": "aa02", "lock.front": "aa04", "light.gone": "aa05", "lock.gone": "aa06"}
		on, names := s.Choices(moved)
		same(t, name, on, map[string]bool{"light.table": true, "lock.back": false, "lock.gone": false, "sensor.yaml": true})
		if len(names) != 1 || names["light.table"] != "Desk" {
			t.Fatalf("%s: names %v", name, names)
		}
	}
}

// TestTakeoverOfTheBackup: the last-good copy of version 1 is taken over
// as the file is, whether the file did not parse or is missing.
func TestTakeoverOfTheBackup(t *testing.T) {
	for name, body := range map[string]string{"corrupt": `{"version": 1, "ent`, "missing": ""} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), fileName)
			writeFile(t, path+datadir.CopySuffix, v1)
			if body != "" {
				writeFile(t, path, body)
			}
			s, _ := open(t, path)
			if r, ok := s.Recovered(); !ok || r.Restored == "" {
				t.Fatalf("recovered %+v", r)
			}
			s.Follow(home)
			again, _ := open(t, path)
			same(t, "choices", enabled(again, home), v1Choices)
			if again.Entries()["aa02"].Enabled || len(again.Entries()) != 5 {
				t.Fatalf("entries %+v", again.Entries())
			}
		})
	}
}

// TestRestoredFiles: a backup's file of version 1 put in place of a later one
// is taken over again, and one of this version finds its entities under the
// entity ids they have now.
func TestRestoredFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, v1)
	s, _ := open(t, path)
	s.Follow(home)
	kept, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	renamed := Registry{"light.table": "aa01", "lock.front": "aa02"}
	writeFile(t, path, v1)
	s, _ = open(t, path)
	s.Follow(home)
	same(t, "version 1 restored", enabled(s, home), v1Choices)
	writeFile(t, path, string(kept))
	s, _ = open(t, path)
	s.Follow(renamed)
	if on := enabled(s, renamed); !on["light.table"] || on["light.desk"] {
		t.Fatalf("this version restored: %v", on)
	}
}

// TestTakeoverWaitsForTheRegistry: a choice whose registry entry could not be
// read is not bound by its entity id: it keeps its "off", its "on" exposes
// nothing, and the takeover happens once the entry reads, a restart between.
func TestTakeoverWaitsForTheRegistry(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, v1)
	s, _ := open(t, path)
	unread := Registry{"light.desk": "", "lock.front": ""}
	s.Follow(unread)
	if on := enabled(s, unread); on["light.desk"] || on["lock.front"] {
		t.Fatalf("while unread: %v", on)
	}
	s, _ = open(t, path)
	s.Follow(home)
	if on := enabled(s, home); !on["light.desk"] || on["lock.front"] || s.Entries()["aa01"].Name != "Desk" {
		t.Fatalf("once read: %v, %+v", on, s.Entries())
	}
	if err := s.Set(unread, map[string]Entry{"light.desk": {}}, nil); err == nil {
		t.Fatal("a choice for an entity whose entry could not be read")
	}
}

// TestChoicesFollowTheEntry: whose choice holds after entities were renamed,
// deleted or replaced: an "on" stays with its registry entry, an "off" of an
// entity that is gone also holds for the one that has its entity id, until
// that one gets a choice of its own.
func TestChoicesFollowTheEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	s, _ := open(t, path)
	was := Registry{"light.a": "a1", "light.b": "b1", "lock.c": "c1"}
	if err := s.Set(was, map[string]Entry{"light.a": {Enabled: true, Name: "A"}, "light.b": {}, "lock.c": {}, "light.yaml": {Enabled: true}}, nil); err != nil {
		t.Fatal(err)
	}
	// light.a and light.b swapped; lock.c deleted and its id another's;
	// light.yaml now has an entry.
	now := Registry{"light.b": "a1", "light.a": "b1", "lock.c": "d1", "light.yaml": "e1"}
	want := map[string]bool{"light.b": true, "light.a": false, "lock.c": false}
	same(t, "after the changes", enabled(s, now), want)
	s.Follow(now)
	again, _ := open(t, path)
	same(t, "after a restart", enabled(again, now), want)

	// The new lock gets its own choice; the old one's comes back with it.
	if err := again.Set(now, map[string]Entry{"lock.c": {Enabled: true}}, nil); err != nil {
		t.Fatal(err)
	}
	back := Registry{"light.b": "a1", "light.a": "b1", "lock.c": "d1", "lock.c_2": "c1"}
	last, _ := open(t, path)
	if on := enabled(last, back); !on["lock.c"] || on["lock.c_2"] || len(on) != 5 {
		t.Fatalf("the entity back under another id: %v", on)
	}
	// Following the rule again drops whatever held for the entity id.
	if err := last.Set(back, nil, []string{"lock.c", "light.yaml"}); err != nil {
		t.Fatal(err)
	}
	same(t, "after the removal", enabled(last, back), map[string]bool{"light.b": true, "light.a": false, "lock.c_2": false})
}

// TestFileForVersionOne: the file names each entity by the entity id it was
// last seen under, which is what a daemon of version 1 reads.
func TestFileForVersionOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	writeFile(t, path, v1)
	s, _ := open(t, path)
	s.Follow(home)
	s.Follow(Registry{"light.table": "aa01", "lock.front": "aa02"})
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parse(b)
	if err != nil || f.Version != Version {
		t.Fatalf("file %s", b)
	}
	if e := f.Entities["light.table"]; !e.Enabled || e.Name != "Desk" || e.ID != "aa01" {
		t.Fatalf("file %s", b)
	}
	if _, old := f.Entities["light.desk"]; old {
		t.Fatalf("file %s", b)
	}
	was, _ := os.Stat(path)
	s.Follow(Registry{"light.table": "aa01", "lock.front": "aa02"})
	if now, _ := os.Stat(path); !os.SameFile(was, now) {
		t.Fatal("an unchanged registry wrote the file again")
	}
}
