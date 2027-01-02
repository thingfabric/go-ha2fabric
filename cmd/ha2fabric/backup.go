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
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/datadir"
	"thingfabric.dev/go-ha2fabric/internal/nodes"
)

// The hot backup (#104): a consistent copy of every node store in the
// store's directory, written while the daemon runs, so the Supervisor
// backs the add-on up without stopping it. The recipe is go-fabric's
// (docs/guides/persistence.md, "Hot backup of a running node", at
// v0.52.0): the pre-backup hook asks the daemon for the snapshots
// (ha2fabric --backup snapshot), the backup leaves the live store files
// out (*.db and SQLite's companions) and keeps the snapshots, the
// post-backup hook deletes them (ha2fabric --backup remove), and a start
// adopts a snapshot only where its live store is missing — the state a
// restore leaves. The hooks reach the daemon over a Unix socket inside the
// container (BACKUP_SOCKET): the web UI serves the Ingress proxy only. The
// snapshots, their adoption and their removal follow go-fabric-server's
// internal/daemon/backup.go at dfad23d (its branch go-fabric-0-38); its socket and its hook's client
// (84d3457) follow listenBackup, serveBackup and backupCall here.

// snapshotTimeout bounds one backup's snapshots: each waits for an
// erase or a create in progress, and the Supervisor's hook must not hang.
const snapshotTimeout = 2 * time.Minute

// backupPath is the hot backup's route on the socket: POST writes the
// snapshots, DELETE removes them.
const backupPath = "/backup/snapshot"

// hotBackup writes and removes the snapshots of the stores in the data
// directory; def is the configured node, fl the registry's.
type hotBackup struct {
	storeDir
	def *served
	fl  *fleet
	// mu serialises the backups: one snapshot per store and backup
	// (go-fabric's guide: in the rollback-journal mode, snapshots back to
	// back can keep a writer past the busy timeout).
	mu sync.Mutex
	// damaged are the damaged stores whose snapshot is from before, the copy
	// to come back from, which remove leaves; mu guards it.
	damaged map[string]bool
}

// snapshot writes the snapshot of every store in the data directory: a
// pending or running node's through node.Node.SnapshotStore under its
// owner's lock (no erase, no stop meanwhile; it waits for a Start under
// way), any other — a node whose Start failed or that did not come back from
// an erase, a store no node names — through a handle of its own
// (storeDir.copyStore). The fleet's lock is held throughout, so no node is created or
// deleted meanwhile. It is all or nothing: on a failure the snapshots
// written are removed again, since the Supervisor runs no post-backup
// hook after a failed pre-backup hook (supervisor apps/app.py:1782-1796 and
// 1915-1946 at 2026.12.1). It answers the names of the snapshots that are
// there for the backup.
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
	stores, err := b.stores()
	if err != nil {
		return nil, err
	}
	owners := b.owners()
	var names []string
	for _, store := range stores {
		if err := b.snapshotOne(ctx, owners[store], store); err != nil {
			for _, name := range names {
				if !b.damaged[strings.TrimSuffix(name, nodes.SnapshotSuffix)] {
					_ = os.Remove(b.path(name))
				}
			}
			return nil, fmt.Errorf("%s: %w", store, err)
		}
		names = append(names, nodes.SnapshotName(store))
	}
	return names, nil
}

// owners are the daemon's nodes by the file name of their store.
func (b *hotBackup) owners() map[string]*served {
	owners := map[string]*served{b.configured: b.def}
	b.fl.mu.RLock()
	defer b.fl.mu.RUnlock()
	for _, m := range b.fl.members {
		owners[m.rec.StoreFile()] = m.s
	}
	return owners
}

// snapshotOne writes the snapshot of store, whose owner is s (nil: no
// node of the daemon's holds it). b.mu is held.
func (b *hotBackup) snapshotOne(ctx context.Context, s *served, store string) error {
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
			return b.taken(store, false, n.SnapshotStore(ctx, b.path(nodes.SnapshotName(store))))
		}
	}
	return b.taken(store, true, b.copyStore(ctx, store))
}

// taken is what became of store's snapshot, err the attempt's: a damaged
// store has what copyDamaged finds for it. b.mu is held.
func (b *hotBackup) taken(store string, idle bool, err error) error {
	switch {
	case err == nil:
		delete(b.damaged, store)
		return nil
	case !isDamage(err):
		return err
	}
	kept, err := b.copyDamaged(store, idle, err)
	if err != nil || !kept {
		return err
	}
	if b.damaged == nil {
		b.damaged = map[string]bool{}
	}
	b.damaged[store] = true
	return nil
}

// remove deletes the snapshots, and the temporary files of one a killed
// snapshot left: the post-backup hook's step, so no copy of the keys stays
// beside the live stores — except beside a damaged one, whose snapshot is
// the copy to come back from. It answers the names removed.
func (b *hotBackup) remove() ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	names, err := b.snapshots()
	if err != nil {
		return nil, err
	}
	var removed []string
	var errs []error
	for _, name := range names {
		if b.damaged[strings.TrimSuffix(name, nodes.SnapshotSuffix)] {
			continue
		}
		if err := os.Remove(b.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, name)
	}
	errs = append(errs, datadir.RemoveTemps(b.dir, b.isSnapshot))
	return removed, errors.Join(errs...)
}

// atStop copies every store to its snapshot once the nodes stopped
// (SNAPSHOT_ON_STOP): the Supervisor runs no pre-backup hook for a stopped
// add-on and its backup still leaves the live stores out (supervisor
// apps/app.py:1787-1788 and 1818-1835, 1883-1890 at 2026.12.1). A store that
// does not copy is logged; the others are copied. A node that did not stop
// does not matter (copyStore), an operation that outlasted the stop does: a
// store being created, erased or deleted is left out, or its snapshot could
// outlive the delete and bring the node back. The next start removes the
// snapshots (storeDir.settle).
func (b *hotBackup) atStop(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	busy := ""
	if b.fl.op.TryLock() {
		defer b.fl.op.Unlock()
	} else {
		busy = b.fl.working()
	}
	stores, err := b.stores()
	if err != nil {
		b.log.Warn("ha2fabric.backup.stop_snapshot_failed", slog.String("error", err.Error()))
		return
	}
	owners := b.owners()
	var names []string
	for _, store := range stores {
		if err := b.atStopOne(ctx, owners[store], store, store == busy); err != nil {
			b.log.Warn("ha2fabric.backup.stop_snapshot_failed", slog.String("store", store), slog.String("error", err.Error()))
			continue
		}
		names = append(names, nodes.SnapshotName(store))
	}
	b.log.Info("ha2fabric.backup.stop_snapshot", slog.Any("files", names))
}

// atStopOne is atStop's step for store of owner s (nil: none). b.mu is held.
func (b *hotBackup) atStopOne(ctx context.Context, s *served, store string, busy bool) error {
	if busy || s != nil && !s.op.TryLock() {
		return errors.New("a create, erase or delete of its node still runs")
	}
	idle := true
	if s != nil {
		defer s.op.Unlock()
		idle = s.closed && !s.unstopped
	}
	return b.taken(store, idle, b.copyStore(ctx, store))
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

// listenBackup binds the hot backup's socket at path, mode 0600. Its
// directory is made 0700 when it is not there; one that is there must be
// private (privateDir). A socket a former run left is removed; one that
// something answers on is another daemon's and an error, as is any other
// file there. Only a process inside the container reaches it; the add-on's
// host networking does not apply to a file socket.
func listenBackup(ctx context.Context, path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := privateDir(dir); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&fs.ModeSocket == 0 {
			return nil, fmt.Errorf("%s is there and is not a socket", path)
		}
		var d net.Dialer
		switch c, err := d.DialContext(ctx, "unix", path); {
		case err == nil:
			_ = c.Close()
			return nil, fmt.Errorf("%s is in use: another daemon listens on it", path)
		case !unreached(err):
			return nil, err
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

// privateDir refuses a directory in which anyone but the daemon's user and
// root could put a socket of their own in the place of the daemon's: the
// backup hook would take its answer for the daemon's.
func privateDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil // no POSIX modes; the directory's ACL is the service's concern
	}
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if uid, ok := fileOwner(st); ok && uid != os.Geteuid() && uid != 0 {
		return fmt.Errorf("the socket's directory %s belongs to another user (uid %d); BACKUP_SOCKET needs one of the daemon's user", dir, uid)
	}
	if st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("the socket's directory %s is writable for group or others (%s); BACKUP_SOCKET needs one that only the daemon's user writes, such as a directory of its own", dir, st.Mode().Perm())
	}
	return nil
}

// serveBackup serves h on l until ctx ends, then removes the socket; errs is
// the server's ErrorLog.
func serveBackup(ctx context.Context, l net.Listener, path string, h http.Handler, errs *log.Logger) error {
	srv := &http.Server{
		Handler:           h,
		ErrorLog:          errs,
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
