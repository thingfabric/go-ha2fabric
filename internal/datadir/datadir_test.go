// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package datadir_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/datadir"
)

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// TestWriteFile: the file is replaced as a whole with mode 0600 and no
// temporary file stays, also when it cannot be put in place.
func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a")
	if err := os.WriteFile(path, []byte("former"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := datadir.WriteFile(dir, "a", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Fatalf("holds %q", b)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if err := os.MkdirAll(filepath.Join(dir, "d", "full"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := datadir.WriteFile(dir, "d", nil); err == nil || errors.Is(err, datadir.ErrNotDurable) {
		t.Fatalf("over a directory: %v", err)
	}
	if err := datadir.WriteFile(filepath.Join(dir, "gone"), "a", nil); err == nil {
		t.Fatal("into a missing directory")
	}
	if got := names(t, dir); !slices.Equal(got, []string{"a", "d"}) {
		t.Fatalf("left %v", got)
	}
}

// TestWriteFileNotDurable: a directory that cannot be synced is told apart
// from a file that was not written.
func TestWriteFileNotDurable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory its own user cannot read")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := datadir.WriteFile(dir, "a", []byte("new")); !errors.Is(err, datadir.ErrNotDurable) {
		t.Fatalf("%v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "a")); string(b) != "new" {
		t.Fatalf("holds %q, %v", b, err)
	}
}

// TestRemoveTemps: only temporary files of the owned names go.
func TestRemoveTemps(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a", "a.tmp-1", "a.tmp-", "a.tmp-1x", "b.tmp-2", ".tmp-3", "a.tmp-1.tmp-4"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "a.tmp-5"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := datadir.RemoveTemps(dir, func(n string) bool { return n == "a" }); err != nil {
		t.Fatal(err)
	}
	if got, want := names(t, dir), []string{".tmp-3", "a", "a.tmp-", "a.tmp-1.tmp-4", "a.tmp-1x", "a.tmp-5", "b.tmp-2"}; !slices.Equal(got, want) {
		t.Fatalf("left %v, want %v", got, want)
	}
	if err := datadir.RemoveTemps(filepath.Join(dir, "gone"), nil); err == nil {
		t.Fatal("a missing directory")
	}
}

// TestTighten: a mode beyond the owner becomes 0600, a narrower one stays, and
// so does a directory's.
func TestTighten(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no POSIX modes on Windows")
	}
	path := filepath.Join(t.TempDir(), "a")
	if was, err := datadir.Tighten(path); was != 0 || err != nil {
		t.Fatalf("no file: %v %v", was, err)
	}
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o755); err != nil { //nolint:gosec // the mode under test
		t.Fatal(err)
	}
	was, err := datadir.Tighten(dir)
	if st, _ := os.Stat(dir); was != 0 || err != nil || st.Mode().Perm()&0o100 == 0 {
		t.Fatalf("a directory: %v %v, now %v", was, err, st.Mode())
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ mode, was, now os.FileMode }{{0o644, 0o644, 0o600}, {0o660, 0o660, 0o600}, {0o400, 0, 0o400}, {0o600, 0, 0o600}} {
		if err := os.Chmod(path, c.mode); err != nil {
			t.Fatal(err)
		}
		was, err := datadir.Tighten(path)
		st, _ := os.Stat(path)
		if err != nil || was != c.was || st.Mode().Perm() != c.now {
			t.Errorf("%v: was %v, now %v, %v", c.mode, was, st.Mode().Perm(), err)
		}
	}
}
