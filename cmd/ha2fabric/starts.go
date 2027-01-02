// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	fabricui "thingfabric.dev/go-fabric-ui/fabricui"
)

// The daemon's parts — the nodes, the web UI's listener, the local socket —
// start on their own, and one that does not start takes no other down. An
// error that can pass (passing) is retried with a growing pause; any other
// leaves the part off and names its way out. go-fabric-server's
// internal/daemon/starts.go has the same rule.

// startState is where a part stands.
type startState uint8

const (
	// startFine: it runs, or waits for something that is no failure.
	startFine startState = iota
	// startIncomplete: it runs, and something of its start failed.
	startIncomplete
	// startRetrying: it does not run for a reason that can pass, and is
	// tried again.
	startRetrying
	// startFailed: it does not run, and a further try would change nothing.
	startFailed
)

// trouble is what a part's start ran into; the zero value is none.
type trouble struct {
	state startState
	err   error
	// since is when the part stopped running or was first tried.
	since time.Time
	// comeback marks a node's come-back after an erase.
	comeback bool
}

// next is the trouble after t when a try fails with err, and whether it says
// something t did not: the log and the web UI hear of a reason once, however
// often it is met.
func (t *trouble) next(state startState, err error, comeback bool) (n trouble, fresh bool) {
	n = trouble{state: state, err: err, since: t.since, comeback: comeback}
	if t.since.IsZero() {
		n.since = time.Now()
	}
	return n, t.state != state || t.err == nil || t.err.Error() != err.Error()
}

// down is how /healthz names a part that does not run, "" for one that does.
func (t *trouble) down() string {
	switch t.state {
	case startRetrying:
		return "retrying"
	case startFailed:
		return "failed"
	case startFine, startIncomplete:
	}
	return ""
}

// retryHint is what the log and the web UI say of a part that is tried again.
const retryHint = "the reason can pass: it is tried again, at most a minute apart"

// retryPause is the pause before retry n: from one second, doubled up to a
// minute, and between half and all of that, so that daemons which start
// together do not ask together. A variable so a test can shorten it.
var retryPause = func(n int) time.Duration {
	d := time.Minute
	if n < 6 {
		d = time.Second << n
	}
	return d/2 + rand.N(d/2) //nolint:gosec // G404: a pause, no secret
}

// passing reports whether the reason of a failed start can pass without
// anybody changing a setting or a file: an address or a port that is not
// there or not free yet, a name that does not resolve, a full or read-only
// disk, a store that is busy. It knows the errors that say so; any other
// lasts.
func passing(err error) bool {
	var (
		dns *net.DNSError
		op  *net.OpError
		db  interface{ Code() int }
	)
	switch {
	case err == nil:
		return false
	case errors.As(err, &dns), errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), errors.Is(err, driver.ErrBadConn):
		return true
	case errors.As(err, &op) && op.Timeout():
		return true
	case errors.As(err, &db) && slices.Contains(passingSQLite, db.Code()&0xff):
		return true
	}
	is := func(e syscall.Errno) bool { return errors.Is(err, e) }
	return slices.ContainsFunc(passingErrnos, is) || slices.ContainsFunc(platformErrnos, is)
}

var passingErrnos = []syscall.Errno{
	syscall.EADDRINUSE, syscall.EADDRNOTAVAIL, syscall.ENODEV, syscall.ENETDOWN, syscall.ENETUNREACH,
	syscall.EHOSTUNREACH, syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ETIMEDOUT,
	syscall.ENOSPC, syscall.EDQUOT, syscall.EROFS, syscall.EIO, syscall.EMFILE, syscall.ENFILE, syscall.ENOMEM, syscall.EAGAIN,
}

// passingSQLite are SQLite's primary result codes of a state that can pass
// (https://www.sqlite.org/rescode.html): BUSY, LOCKED, NOMEM, IOERR, FULL,
// CANTOPEN (a directory without space for the file, or no free descriptor)
// and PROTOCOL.
var passingSQLite = []int{5, 6, 7, 10, 13, 14, 15}

// wayOut is what to do about a start error that does not pass.
func wayOut(err error) string {
	if isDamage(err) {
		return "the store is damaged: stop the daemon, put the file aside and restore it from a backup"
	}
	return "correct what the error names and restart the daemon"
}

// listener is one listener of the daemon, kept open by keep: the web UI's
// and the local socket's.
type listener struct {
	// name is the listener as the log, the status page and /healthz name it.
	name string
	// without is what the daemon lacks while it is not open.
	without string
	log     *slog.Logger

	mu      sync.Mutex
	trouble trouble
}

// serveFunc serves an open listener until its context ends; nil without that
// is a listener that wants to be opened anew, at another address.
type serveFunc func(context.Context) error

// keep opens the listener and serves it until ctx ends. An open that fails
// for a reason that can pass, and a listener that fails while it serves, is
// opened again after a growing pause; an open that fails for any other leaves
// it closed.
func (l *listener) keep(ctx context.Context, open func(context.Context) (serveFunc, error)) {
	for n := 0; ; {
		serve, err := open(ctx)
		again := passing(err)
		if err == nil {
			l.opened()
			began := time.Now()
			if err = serve(ctx); err == nil && ctx.Err() == nil {
				n = 0
				continue
			}
			if time.Since(began) > time.Minute {
				n = 0
			}
			again = true
		}
		if ctx.Err() != nil {
			if err != nil && !errors.Is(err, context.Canceled) {
				l.log.Warn("ha2fabric.listener_stop", slog.String("listener", l.name), slog.String("error", err.Error()))
			}
			return
		}
		l.failed(err, again)
		if !again {
			return
		}
		t := time.NewTimer(retryPause(n))
		n++
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (l *listener) opened() {
	l.mu.Lock()
	was := l.trouble
	l.trouble = trouble{}
	l.mu.Unlock()
	if was.err != nil {
		l.log.Info("ha2fabric.listener_open", slog.String("listener", l.name), slog.Duration("waited", time.Since(was.since).Round(time.Millisecond)))
	}
}

func (l *listener) failed(err error, again bool) {
	state := startFailed
	if again {
		state = startRetrying
	}
	l.mu.Lock()
	t, fresh := l.trouble.next(state, err, false)
	l.trouble = t
	l.mu.Unlock()
	switch {
	case !fresh:
	case again:
		l.log.Warn("ha2fabric.listener_retry", slog.String("listener", l.name), slog.String("error", err.Error()), slog.String("hint", l.without+"; "+retryHint))
	default:
		l.log.Error("ha2fabric.listener", slog.String("listener", l.name), slog.String("error", err.Error()),
			slog.String("hint", l.without+"; the daemon and its nodes run on: "+wayOut(err)))
	}
}

// state is what the listener ran into, the zero trouble while it is open.
func (l *listener) state() trouble {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.trouble
}

// Warnings is the listener's line on the status pages while it is not open.
func (l *listener) Warnings() []fabricui.Warning {
	t := l.state()
	switch t.state {
	case startRetrying:
		return []fabricui.Warning{{Code: warningListenerRetrying, Message: fmt.Sprintf("the %s does not listen: %v; %s; %s", l.name, t.err, l.without, retryHint), Since: t.since}}
	case startFailed:
		return []fabricui.Warning{{Code: warningListenerFailed, Message: fmt.Sprintf("the %s does not listen: %v; %s; %s", l.name, t.err, l.without, wayOut(t.err)), Since: t.since}}
	case startFine, startIncomplete:
	}
	return nil
}
