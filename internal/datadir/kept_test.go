// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package datadir_test

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/datadir"
)

// kept is a file whose content is usable when it starts with "ok".
func kept(t *testing.T, files map[string]string) (k *datadir.Kept, dir string, log *bytes.Buffer) {
	t.Helper()
	dir, log = t.TempDir(), &bytes.Buffer{}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(b []byte) error {
		if !bytes.HasPrefix(b, []byte("ok")) {
			return errors.New("no ok")
		}
		return nil
	}
	return datadir.NewKept(filepath.Join(dir, "a"), "test", check, slog.New(slog.NewTextHandler(log, nil))), dir, log
}

// holds compares the files of dir; one set aside is named "aside".
func holds(t *testing.T, what, dir string, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	for _, n := range names(t, dir) {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(n, "a.corrupt-") {
			n = "aside"
		}
		got[n] = string(b)
	}
	if len(got) != len(want) {
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
	for n, b := range want {
		if strings.HasPrefix(n, "a.corrupt-") {
			n = "aside"
		}
		if got[n] != b {
			t.Fatalf("%s: %q, want %q", what, got, want)
		}
	}
}

// TestKeptStates: what a start reads and leaves for each state of the file and
// its copy, a write cut short after its first step included.
func TestKeptStates(t *testing.T) {
	for name, c := range map[string]struct {
		files, after map[string]string
		read         string
		restored     bool
		finding      string // part of What's text, "" for none
	}{
		"neither":             {},
		"the file alone":      {files: map[string]string{"a": "ok 1"}, read: "ok 1", after: map[string]string{"a": "ok 1", "a.bak": "ok 1"}},
		"an older copy":       {files: map[string]string{"a": "ok 2", "a.bak": "ok 1"}, read: "ok 2", after: map[string]string{"a": "ok 2", "a.bak": "ok 2"}},
		"a killed write":      {files: map[string]string{"a": "ok 1", "a.bak": "ok 1", "a.tmp-1": "ok", "a.bak.tmp-2": "o", "b.tmp-3": ""}, read: "ok 1", after: map[string]string{"a": "ok 1", "a.bak": "ok 1", "b.tmp-3": ""}},
		"a damaged file":      {files: map[string]string{"a": "x", "a.bak": "ok 1"}, read: "ok 1", restored: true, finding: "did not parse (no ok) and was moved to", after: map[string]string{"a": "ok 1", "a.bak": "ok 1", "aside": "x"}},
		"a damaged file only": {files: map[string]string{"a": "x"}, finding: "no last-good copy could be read", after: map[string]string{"aside": "x"}},
		"both damaged":        {files: map[string]string{"a": "x", "a.bak": "y"}, finding: "no last-good copy could be read", after: map[string]string{"a.bak": "y", "aside": "x"}},
		"a damaged copy":      {files: map[string]string{"a": "ok 1", "a.bak": "y"}, read: "ok 1", after: map[string]string{"a": "ok 1", "a.bak": "ok 1", "aside": "y"}},
		"a missing file":      {files: map[string]string{"a.bak": "ok 1"}, read: "ok 1", restored: true, finding: "was missing; the last-good copy", after: map[string]string{"a": "ok 1", "a.bak": "ok 1"}},
		"a damaged copy only": {files: map[string]string{"a.bak": "y"}, finding: "was missing and its last-good copy could not be read (no ok)", after: map[string]string{"a.bak": "y"}},
		"one set aside":       {files: map[string]string{"a.corrupt-1": "x"}, finding: "is missing since a damaged one was moved to", after: map[string]string{"aside": "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			k, dir, log := kept(t, c.files)
			for _, how := range []struct {
				name  string
				read  func() ([]byte, *datadir.Recovery, error)
				after map[string]string
			}{{"Read", k.Read, c.files}, {"Open", k.Open, c.after}} {
				b, rec, err := how.read()
				if err != nil || string(b) != c.read || (rec != nil) != (c.finding != "") {
					t.Fatalf("%s: %q, %+v, %v\n%s", how.name, b, rec, err, log)
				}
				if rec != nil {
					text := rec.What("the file")
					if how.name == "Open" && !strings.Contains(text, c.finding) || (rec.Restored != "") != c.restored || rec.At.IsZero() {
						t.Errorf("%s: %s (%+v)", how.name, text, rec)
					}
				}
				holds(t, how.name, dir, how.after)
			}
		})
	}
}

// TestKeptWrite: each write leaves the former content as the copy, the first
// one its own; a damaged file is set aside and never the copy.
func TestKeptWrite(t *testing.T) {
	k, dir, _ := kept(t, nil)
	write := func(b string) {
		t.Helper()
		if err := k.Write([]byte(b)); err != nil {
			t.Fatal(err)
		}
	}
	write("ok 1")
	holds(t, "the first write", dir, map[string]string{"a": "ok 1", "a.bak": "ok 1"})
	write("ok 2")
	holds(t, "the second", dir, map[string]string{"a": "ok 2", "a.bak": "ok 1"})
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	write("ok 3")
	holds(t, "over a damaged file", dir, map[string]string{"a": "ok 3", "a.bak": "ok 1", "aside": "x"})
}

// TestKeptAmend: a content from the copy is amended before it is the file, one
// from the file is not.
func TestKeptAmend(t *testing.T) {
	k, dir, _ := kept(t, map[string]string{"a": "x", "a.bak": "ok old"})
	k.Amend = func(b []byte) []byte { return append(b, '!') }
	for range 2 {
		if b, _, err := k.Open(); err != nil || string(b) != "ok old!" {
			t.Fatalf("%q, %v", b, err)
		}
	}
	holds(t, "after the next start", dir, map[string]string{"a": "ok old!", "a.bak": "ok old!", "aside": "x"})
}

// TestSetAside: one set aside earlier in the same second stays.
func TestSetAside(t *testing.T) {
	dir := t.TempDir()
	seen := map[string]bool{}
	for _, b := range []string{"1", "2", "3"} {
		if err := os.WriteFile(filepath.Join(dir, "a"), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
		to, err := datadir.SetAside(dir, "a", "a")
		if err != nil || seen[to] {
			t.Fatalf("%s, %v", to, err)
		}
		seen[to] = true
		if got, _ := os.ReadFile(to); string(got) != b {
			t.Fatalf("%s holds %q", to, got)
		}
	}
	if _, err := datadir.SetAside(dir, "gone", "a"); err == nil || len(names(t, dir)) != 3 {
		t.Fatalf("%v, left %v", err, names(t, dir))
	}
}
