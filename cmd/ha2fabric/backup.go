// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Structure: parallel to internal/daemon/backup.go (go-fabric-server) — both daemons follow go-fabric's recipe of a hot backup.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/nodes"
)

// The hot backup (#104): a consistent copy of every node store in the
// store's directory, written while the daemon runs, so the Supervisor
// backs the add-on up without stopping it. The recipe is go-fabric's
// (docs/guides/persistence.md, "Hot backup of a running node", at
// v0.47.0): the pre-backup hook asks the daemon for the snapshots
// (ha2fabric --backup snapshot), the backup leaves the live store files
// out (*.db and SQLite's companions) and keeps the snapshots, the
// post-backup hook deletes them (ha2fabric --backup remove), and a start
// adopts a snapshot only where its live store is missing — the state a
// restore leaves. The hooks reach the daemon over a Unix socket inside the
// container (BACKUP_SOCKET): the web UI serves the Ingress proxy only. The
// snapshots, their adoption and their removal follow go-fabric-server's
// internal/daemon/backup.go at dfad23d (its branch go-fabric-0-38); its socket and its hook's client
// (84d3457) follow listenBackup, serveBackup and backupCall here.

// storeSuffix is a store file's suffix: every *.db in the store's
// directory is a store (the configured node's ha2fabric.db, a registry
// node's ha2fabric-<key>.db, or one a lost nodes.json left).
const storeSuffix = ".db"

// storeCompanions are the files SQLite keeps beside a store: a hot
// journal or a write-ahead log belongs to the file of the same name.
var storeCompanions = []string{"-journal", "-wal", "-shm"}

// snapshotTimeout bounds one backup's snapshots: each waits for an
// erase or a create in progress, and the Supervisor's hook must not hang.
const snapshotTimeout = 2 * time.Minute

// backupPath is the hot backup's route on the socket: POST writes the
// snapshots, DELETE removes them.
const backupPath = "/backup/snapshot"

// hotBackup writes and removes the snapshots of the stores in dir; def
// is the configured node, fl the registry's.
type hotBackup struct {
	dir string
	def *served
	fl  *fleet
	log *slog.Logger
	// mu serialises the backups: one snapshot per store and backup
	// (go-fabric's guide: in the rollback-journal mode, snapshots back to
	// back can keep a writer past the busy timeout).
	mu sync.Mutex
}

// snapshot writes the snapshot of every store in dir: a pending or
// running node's through node.Node.SnapshotStore under its owner's lock
// (no erase, no stop meanwhile; it waits for a Start under way), any
// other — a node whose Start failed or that did not come back from an
// erase, a store no node names — copied as the closed file it is. The fleet's lock is held throughout, so no node is created or
// deleted meanwhile. It is all or nothing: on a failure the snapshots
// written are removed again, since the Supervisor runs no post-backup
// hook after a failed pre-backup hook (supervisor apps/app.py:1782-1796 and
// 1915-1946 at 2026.12.1). It answers the snapshot names written.
func (b *hotBackup) snapshot(ctx context.Context) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !lockBy(ctx, &b.fl.op) {
		return nil, fmt.Errorf("a create, rename, erase or delete still runs: %w", ctx.Err())
	}
	defer b.fl.op.Unlock()
	if b.fl.closed {
		return nil, errStopping
	}
	owners := map[string]*served{filepath.Base(b.def.store): b.def}
	b.fl.mu.RLock()
	for _, m := range b.fl.members {
		owners[m.rec.StoreFile()] = m.s
	}
	b.fl.mu.RUnlock()
	stores, err := storeFiles(b.dir)
	if err != nil {
		return nil, err
	}
	if base := filepath.Base(b.def.store); !slices.Contains(stores, base) {
		// A STORE_PATH not named *.db.
		if _, err := os.Lstat(b.def.store); err == nil {
			stores = append(stores, base)
		}
	}
	var written []string
	for _, store := range stores {
		if err := b.snapshotOne(ctx, owners[store], store); err != nil {
			for _, name := range written {
				_ = os.Remove(filepath.Join(b.dir, name))
			}
			return nil, fmt.Errorf("%s: %w", store, err)
		}
		written = append(written, nodes.SnapshotName(store))
	}
	return written, nil
}

// snapshotOne writes the snapshot of store, whose owner is s (nil: no
// node of the daemon's holds it).
func (b *hotBackup) snapshotOne(ctx context.Context, s *served, store string) error {
	path := filepath.Join(b.dir, nodes.SnapshotName(store))
	if s != nil {
		if !lockBy(ctx, &s.op) {
			return fmt.Errorf("an erase still runs: %w", ctx.Err())
		}
		defer s.op.Unlock()
		s.mu.RLock()
		stale := s.stale
		s.mu.RUnlock()
		n := s.snapshotNode()
		switch {
		case s.closed && s.unstopped, stale != nil:
			return errors.New("a node that did not stop still holds it")
		case n != nil && !s.closed:
			return n.SnapshotStore(ctx, path)
		}
	}
	return copyClosedStore(b.dir, store)
}

// copyClosedStore copies a store no running node holds, atomically. One
// with a journal or a write-ahead log beside it is not consistent on its
// own and is refused: the backup fails rather than leave that store out.
func copyClosedStore(dir, store string) error {
	for _, c := range storeCompanions {
		if _, err := os.Lstat(filepath.Join(dir, store+c)); err == nil {
			return fmt.Errorf("no running node holds it and %s%s lies beside it", store, c)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, store)) //nolint:gosec // a store file of the store's directory
	if err != nil {
		return err
	}
	return writeFileAtomic(dir, nodes.SnapshotName(store), data)
}

// writeFileAtomic replaces dir/name with data, mode 0600: a temporary
// file beside it (<name>.tmp-*), synced, renamed, the directory synced.
func writeFileAtomic(dir, name string, data []byte) error {
	tmp, err := os.CreateTemp(dir, name+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmpName, filepath.Join(dir, name))
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return werr
	}
	return syncDir(dir)
}

// remove deletes every snapshot in dir, and the temporary files of one
// a killed snapshot left: the post-backup hook's step, so no copy of the
// keys stays beside the live stores. It answers the names removed.
func (b *hotBackup) remove() ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return removeSnapshots(b.dir)
}

// storeFiles are the store files (*.db) directly in dir, sorted.
func storeFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), storeSuffix) && e.Name() != storeSuffix {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

// isSnapshotFile reports whether name is a snapshot or a temporary file
// of one (go-fabric's <name>.tmp-<digits>, writeFileAtomic's
// <name>.tmp-*).
func isSnapshotFile(name string) bool {
	return strings.HasSuffix(name, nodes.SnapshotSuffix) || strings.Contains(name, nodes.SnapshotSuffix+".tmp-")
}

func removeSnapshots(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	var errs []error
	for _, e := range entries {
		if !e.Type().IsRegular() || !isSnapshotFile(e.Name()) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, e.Name())
	}
	return removed, errors.Join(errs...)
}

// snapshotAtStop copies every store in dir to its snapshot once the
// nodes stopped (SNAPSHOT_ON_STOP): the Supervisor runs no pre-backup
// hook for a stopped add-on and its backup still leaves the live stores
// out (supervisor apps/app.py:1787-1788 and
// 1818-1835, 1883-1890 at 2026.12.1). A store
// that does not copy is logged; the others are copied. The next start
// removes them (adoptSnapshots).
func snapshotAtStop(dir string, log *slog.Logger) {
	stores, err := storeFiles(dir)
	if err != nil {
		log.Warn("ha2fabric.backup.stop_snapshot_failed", slog.String("error", err.Error()))
		return
	}
	var written []string
	for _, store := range stores {
		if err := copyClosedStore(dir, store); err != nil {
			log.Warn("ha2fabric.backup.stop_snapshot_failed", slog.String("store", store), slog.String("error", err.Error()))
			continue
		}
		written = append(written, nodes.SnapshotName(store))
	}
	log.Info("ha2fabric.backup.stop_snapshot", slog.Any("files", written))
}

// adoptSnapshots runs at the start, before any store opens: a snapshot
// whose store file is missing is the state a restore leaves, and becomes
// the store (the stale companions of the missing file go first, so no
// journal of another file is played into it); a snapshot beside its live
// store — written at the last stop, or left by a backup whose
// post-backup hook did not run — is deleted, as are the temporary files
// of an interrupted snapshot.
func adoptSnapshots(dir string, log *slog.Logger) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	changed := false
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !isSnapshotFile(name) {
			continue
		}
		path := filepath.Join(dir, name)
		store := strings.TrimSuffix(name, nodes.SnapshotSuffix)
		if !strings.HasSuffix(name, nodes.SnapshotSuffix) || store == "" {
			if err := os.Remove(path); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		live := filepath.Join(dir, store)
		switch _, err := os.Lstat(live); {
		case err == nil:
			if err := os.Remove(path); err != nil {
				errs = append(errs, err)
				continue
			}
			log.Info("ha2fabric.backup.snapshot_dropped", slog.String("file", name),
				slog.String("reason", "the live store is there: a snapshot beside it is not adopted"))
		case errors.Is(err, fs.ErrNotExist):
			for _, c := range storeCompanions {
				if err := os.Remove(live + c); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
				}
			}
			if err := os.Rename(path, live); err != nil {
				errs = append(errs, err)
				continue
			}
			changed = true
			log.Info("ha2fabric.backup.adopted", slog.String("file", name), slog.String("store", store),
				slog.String("reason", "a snapshot without its live store is a restored backup: the store starts from it"))
		default:
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("the backup's snapshots: %w", err)
	}
	if changed {
		return syncDir(dir)
	}
	return nil
}

// handler is POST and DELETE on backupPath.
func (b *hotBackup) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(backupPath, func(w http.ResponseWriter, r *http.Request) {
		var (
			names []string
			err   error
			event string
		)
		switch r.Method {
		case http.MethodPost:
			ctx, cancel := context.WithTimeout(r.Context(), snapshotTimeout)
			defer cancel()
			names, err = b.snapshot(ctx)
			event = "ha2fabric.backup.snapshot"
		case http.MethodDelete:
			names, err = b.remove()
			event = "ha2fabric.backup.removed"
		default:
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			b.log.Error(event+"_failed", slog.String("error", err.Error()))
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if names == nil {
			names = []string{}
		}
		b.log.Info(event, slog.Any("files", names))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(backupReply{Files: names})
	})
	return mux
}

// backupReply is the route's answer.
type backupReply struct {
	Files []string `json:"files"`
}

// listenBackup binds the hot backup's socket at path: its directory made
// 0700, a socket a former run left removed (any other file there is an
// error), the socket 0600. Only a process inside the container reaches
// it; the add-on's host networking does not apply to a file socket.
func listenBackup(ctx context.Context, path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&fs.ModeSocket == 0 {
			return nil, fmt.Errorf("%s is there and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	var lc net.ListenConfig
	l, err := lc.Listen(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// serveBackup serves b on l until ctx ends, then removes the socket.
func serveBackup(ctx context.Context, l net.Listener, path string, b *hotBackup) error {
	srv := &http.Server{
		Handler:           b.handler(),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stop := context.AfterFunc(ctx, func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	})
	defer stop()
	err := srv.Serve(l)
	_ = os.Remove(path) //nolint:gosec // G703: BACKUP_SOCKET, the operator's own configuration
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// backupWait is how long --backup snapshot waits for the daemon's
// socket: a backup during the start, whose socket opens once every node
// is built — no node waits for Home Assistant before it. The test
// shortens it.
var backupWait = time.Minute

// The hook's lines on stderr.
const (
	hookUnreached = "ha2fabric: backup: the daemon does not answer on BACKUP_SOCKET"
	hookLeft      = "ha2fabric: backup: the daemon does not answer; the snapshots stay for its next start, which removes them"
)

// backupHook is --backup snapshot and --backup remove, the add-on's
// backup_pre and backup_post (addon/config.yaml): it asks the running
// daemon on cfg.BackupSocket and exits 0 when it answered. snapshot
// waits up to backupWait for the socket and exits 1 on any failure, so
// the Supervisor fails the add-on's part of the backup rather than store
// one without its stores. remove exits 0 also when the daemon does not
// answer or could not remove a snapshot: the backup is complete, and the
// next start removes what is left.
func backupHook(ctx context.Context, cfg *config.Config, stdout, stderr io.Writer) int {
	method := http.MethodDelete
	wait := time.Duration(0)
	if cfg.Backup == config.BackupSnapshot {
		method, wait = http.MethodPost, backupWait
	}
	ctx, cancel := context.WithTimeout(ctx, wait+snapshotTimeout+10*time.Second)
	defer cancel()
	cl := &http.Client{Transport: &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", cfg.BackupSocket)
		},
	}}
	deadline := time.Now().Add(wait)
	for {
		code, body, err := backupCall(ctx, cl, method)
		switch {
		case err == nil && code == http.StatusOK:
			_, _ = fmt.Fprintln(stdout, strings.TrimSpace(body))
			return 0
		case err == nil:
			_, _ = fmt.Fprintf(stderr, "ha2fabric: backup: %s\n", strings.TrimSpace(body))
			if method == http.MethodDelete {
				return 0
			}
			return 1
		case !unreached(err):
			_, _ = fmt.Fprintf(stderr, "ha2fabric: backup: %v\n", err)
			if method == http.MethodDelete {
				return 0
			}
			return 1
		case method == http.MethodDelete:
			_, _ = fmt.Fprintln(stderr, hookLeft)
			return 0
		case time.Now().After(deadline):
			_, _ = fmt.Fprintln(stderr, hookUnreached)
			return 1
		}
		select {
		case <-ctx.Done():
			_, _ = fmt.Fprintln(stderr, hookUnreached)
			return 1
		case <-time.After(time.Second):
		}
	}
}

// backupCall sends one request on the socket.
func backupCall(ctx context.Context, cl *http.Client, method string) (code int, body string, err error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://ha2fabric"+backupPath, http.NoBody)
	if err != nil {
		return 0, "", err
	}
	res, err := cl.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return 0, "", err
	}
	return res.StatusCode, string(b), nil
}

// unreached reports whether err is a socket that is not there or not
// listening: a daemon not started yet, or stopped.
func unreached(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT)
}
