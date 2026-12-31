// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"thingfabric.dev/go-fabric/store"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/datadir"
	"thingfabric.dev/go-ha2fabric/internal/nodes"
)

// storeCompanions are the files SQLite keeps beside a store: a hot
// journal or a write-ahead log belongs to the file of the same name.
var storeCompanions = []string{"-journal", "-wal", "-shm"}

// storeDir is the data directory as the daemon's stores and their
// snapshots see it. It touches the names the daemon gives its own files and
// no others: a stand-alone daemon's data directory is the working directory
// unless STORE_PATH says otherwise, and holds what else is there.
type storeDir struct {
	dir string
	// configured is the file name of the configured node's store.
	configured string
	log        *slog.Logger
}

func newStoreDir(storePath string, log *slog.Logger) storeDir {
	return storeDir{dir: filepath.Dir(storePath), configured: filepath.Base(storePath), log: log}
}

func (d storeDir) path(name string) string { return filepath.Join(d.dir, name) }

// isStore reports whether name is a store's: the configured node's, the
// one it has by default, or a registry node's, of one a lost nodes.json
// left too.
func (d storeDir) isStore(name string) bool {
	return name == d.configured || name == config.DefaultStoreFile || nodes.IsStoreFile(name)
}

// isSnapshot reports whether name is a store's snapshot.
func (d storeDir) isSnapshot(name string) bool {
	of, ok := strings.CutSuffix(name, nodes.SnapshotSuffix)
	return ok && d.isStore(of)
}

// names are the entries of the directory that is admits, sorted.
func (d storeDir) names(is func(string) bool) ([]string, error) {
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if is(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// stores are the names of the stores that are there, whatever kind of file
// each is: a backup that leaves one out has to say so.
func (d storeDir) stores() ([]string, error) { return d.names(d.isStore) }

// snapshots are the names of the regular files that are snapshots.
func (d storeDir) snapshots() ([]string, error) {
	all, err := d.names(d.isSnapshot)
	return slices.DeleteFunc(all, func(name string) bool {
		st, err := os.Lstat(d.path(name))
		return err != nil || !st.Mode().IsRegular()
	}), err
}

// tighten sets every store, its companions and its snapshot to 0600: they
// hold the nodes' private keys. go-fabric creates a store so and leaves the
// mode of one that is there to the host (go-fabric store/sqlite.go:68-73 at
// v0.51.0), and SQLite gives the companions the store's mode. A mode that
// cannot be changed is logged, and the daemon starts: a paired node keeps
// serving.
func (d storeDir) tighten() {
	names, err := d.names(func(name string) bool { return d.isStore(name) || d.isSnapshot(name) })
	if err != nil {
		return // adopt reports the directory
	}
	for _, name := range names {
		files := []string{name}
		if d.isStore(name) {
			for _, c := range storeCompanions {
				files = append(files, name+c)
			}
		}
		for _, f := range files {
			switch was, err := datadir.Tighten(d.path(f)); {
			case err != nil:
				d.log.Warn("ha2fabric.store_mode_wide", slog.String("file", d.path(f)), slog.String("mode", was.String()), slog.String("error", err.Error()),
					slog.String("hint", "the file holds a node's private keys, and its mode cannot be set to 0600; make it the daemon's user's own"))
			case was != 0:
				d.log.Warn("ha2fabric.store_mode_tightened", slog.String("file", d.path(f)), slog.String("was", was.String()),
					slog.String("hint", "the file holds a node's private keys, which other users of this system could read until now; if one may have, erase the node in the web UI and pair it again"))
			}
		}
	}
}

// adopt runs at the start, before any store opens: a snapshot whose store
// is missing is the state a restore leaves, and becomes the store (the
// stale companions of the missing file go first, so no journal of another
// file is played into it). The temporary files of an interrupted snapshot
// go. A snapshot beside its store stays until settle.
func (d storeDir) adopt() error {
	names, err := d.snapshots()
	if err != nil {
		return err
	}
	var errs []error
	changed := false
	for _, name := range names {
		of := strings.TrimSuffix(name, nodes.SnapshotSuffix)
		live := d.path(of)
		if _, err := os.Lstat(live); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		for _, c := range storeCompanions {
			if err := os.Remove(live + c); err != nil && !errors.Is(err, fs.ErrNotExist) {
				errs = append(errs, err)
			}
		}
		if err := os.Rename(d.path(name), live); err != nil {
			errs = append(errs, err)
			continue
		}
		changed = true
		d.log.Warn("ha2fabric.backup.adopted", slog.String("file", name), slog.String("store", of),
			slog.String("reason", "a snapshot without its live store is a restored backup: the store starts from it"),
			slog.String("hint", "every controller paired when the snapshot was written has its access again (ha2fabric.fabrics counts them once the node starts); to reset a node, erase it in the web UI"))
	}
	errs = append(errs, datadir.RemoveTemps(d.dir, d.isSnapshot))
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("the backup's snapshots: %w", err)
	}
	if changed {
		if err := datadir.Sync(d.dir); err != nil {
			d.log.Warn("ha2fabric.backup", slog.String("error", "the adopted stores' directory is not synced: "+err.Error()))
		}
	}
	return nil
}

// settle runs once the nodes are built: a snapshot beside its store — of
// the last stop, or of a backup whose post-backup hook did not run — is
// dropped when the store is sound. Beside a damaged one it is the only good
// copy on the machine and stays; settle answers the stores it stays for.
// Before the nodes are built none is dropped: a start that fails leaves the
// stopped daemon's backup as it found it.
func (d storeDir) settle(ctx context.Context) (damaged map[string]bool, err error) {
	damaged = map[string]bool{}
	names, err := d.snapshots()
	if err != nil {
		return damaged, err
	}
	var errs []error
	for _, name := range names {
		of := strings.TrimSuffix(name, nodes.SnapshotSuffix)
		if err := d.sound(ctx, of); err != nil {
			damaged[of] = true
			d.log.Error("ha2fabric.store_damaged", slog.String("store", of), slog.String("snapshot", name), slog.String("error", err.Error()),
				slog.String("hint", keptHint))
			continue
		}
		if err := os.Remove(d.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		d.log.Info("ha2fabric.backup.snapshot_dropped", slog.String("file", name),
			slog.String("reason", "the live store is there and sound: a snapshot beside it is not adopted"))
	}
	return damaged, errors.Join(errs...)
}

// keptHint is the way back from a damaged store.
const keptHint = "the snapshot of the last stop or backup is kept beside the store; to start from it, stop the daemon, move the damaged store and its companions (-journal, -wal, -shm) away and start again"

// sound reports what is wrong with a store: SQLite's own check of the file.
// The store may be open in this process, never in another (go-fabric's
// instance lock).
func (d storeDir) sound(ctx context.Context, name string) error {
	db, err := store.OpenSQLite(d.path(name))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	var verdict string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&verdict); err != nil {
		return err
	}
	if verdict != "ok" {
		return errors.New(verdict)
	}
	return nil
}

// copyStore writes the snapshot of a store that no node of the daemon's is
// asked for: a stopped node's, or one no node names. It goes through SQLite
// as a running node's does (go-fabric store.Snapshot): one consistent read,
// which plays back a journal a crash left and holds beside a handle a node
// that did not stop still has. A link is followed; what is no file is an
// error.
func (d storeDir) copyStore(ctx context.Context, name string) error {
	st, err := os.Stat(d.path(name))
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("it has a store's name and is not a file")
	}
	db, err := store.OpenSQLite(d.path(name))
	if err != nil {
		return err
	}
	err = store.Snapshot(ctx, db, d.path(nodes.SnapshotName(name)))
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	return err
}

// copyDamaged stands in for the snapshot of a store SQLite cannot read, so
// one damaged store does not keep the others out of the backup: a snapshot
// that is there stays (kept), since it is from before; without one the
// file goes into the backup as it is. idle is whether no node holds the
// store: opening and closing the file beside a handle of this process would
// drop SQLite's locks on it (POSIX drops a process's locks on a file when
// it closes any descriptor of it).
func (d storeDir) copyDamaged(name string, idle bool, cause error) (kept bool, err error) {
	snapshot := nodes.SnapshotName(name)
	if st, err := os.Lstat(d.path(snapshot)); err == nil && st.Mode().IsRegular() {
		d.log.Error("ha2fabric.store_damaged", slog.String("store", name), slog.String("snapshot", snapshot), slog.String("error", cause.Error()),
			slog.String("hint", keptHint))
		return true, nil
	}
	if !idle {
		return false, cause
	}
	data, err := os.ReadFile(d.path(name))
	if err != nil {
		return false, err
	}
	if err := datadir.WriteFile(d.dir, snapshot, data); err != nil {
		return false, err
	}
	d.log.Error("ha2fabric.store_damaged", slog.String("store", name), slog.String("snapshot", snapshot), slog.String("error", cause.Error()),
		slog.String("hint", "there is no earlier snapshot of it; the backup holds the damaged file as it is"))
	return false, nil
}

// isDamage reports whether err is SQLite's verdict on the file itself —
// SQLITE_CORRUPT (11) or SQLITE_NOTADB (26), the low byte of the result code
// (sqlite.org/rescode.html) — rather than on the moment: a lock, a full
// disk, a context that ended.
func isDamage(err error) bool {
	var coded interface{ Code() int }
	if !errors.As(err, &coded) {
		return false
	}
	code := coded.Code() & 0xff
	return code == 11 || code == 26
}
