// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha_test

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// gate stands between the client and Home Assistant and can hold back what
// the client sends: a network that lost its way, or a Home Assistant whose
// event loop stands still.
type gate struct {
	mu   sync.Mutex
	cond *sync.Cond
	shut bool
	// ended carries how the client's side of each connection ended.
	ended chan error
}

func (g *gate) set(shut bool) {
	g.mu.Lock()
	g.shut = shut
	g.mu.Unlock()
	g.cond.Broadcast()
}

func (g *gate) pass() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.shut {
		g.cond.Wait()
	}
}

// gated is a gate in front of target, and the URL that leads through it.
func gated(t *testing.T, target string) (g *gate, through string) {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g = &gate{ended: make(chan error, 8)}
	g.cond = sync.NewCond(&g.mu)
	t.Cleanup(func() { _ = l.Close(); g.set(false) })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", u.Host)
			if err != nil {
				_ = in.Close()
				continue
			}
			go func() { _, _ = io.Copy(in, out); _ = in.Close() }()
			go func() {
				defer func() { _ = out.Close() }()
				buf := make([]byte, 32<<10)
				for {
					n, err := in.Read(buf)
					g.pass()
					if _, werr := out.Write(buf[:n]); werr != nil || err != nil {
						g.ended <- err
						return
					}
				}
			}()
		}
	}()
	return g, strings.Replace(target, u.Host, l.Addr().String(), 1)
}

// TestLateUnlockDoesNotRun: a call with a latest time is not written into a
// connection nobody reads, where it would wait until the way is free again:
// it expires, and never runs. One without a latest time is written.
func TestLateUnlockDoesNotRun(t *testing.T) {
	srv := hatest.New(t)
	g, addr := gated(t, srv.URL())
	c, r, _ := start(t, ha.Options{URL: addr, Token: hatest.Token, Logger: slog.New(slog.DiscardHandler)})
	r.wait(t, "connected")
	unlock := ha.ServiceCall{Domain: "lock", Service: "unlock", EntityID: "lock.front", NotAfter: time.Now().Add(time.Minute)}
	if err := c.CallService(t.Context(), unlock); err != nil || len(srv.Calls()) != 1 {
		t.Fatalf("an answering Home Assistant: %v, calls %v", err, srv.Calls())
	}
	g.set(true)
	time.Sleep(1100 * time.Millisecond) // nothing heard for longer than a second
	unlock.NotAfter = time.Now().Add(100 * time.Millisecond)
	err := c.CallService(t.Context(), unlock)
	g.set(false)
	if !errors.Is(err, ha.ErrExpired) {
		t.Errorf("the unlock: %v, want ErrExpired", err)
	}
	unlock.Service, unlock.NotAfter = "lock", time.Time{}
	if err := c.CallService(t.Context(), unlock); err != nil {
		t.Fatal(err)
	}
	if calls := srv.Calls(); len(calls) != 2 || calls[1].Service != "lock" {
		t.Fatalf("Home Assistant ran %v", calls)
	}
}

// wsaReset is WSAECONNRESET, which syscall.ECONNRESET is not on Windows; no
// other system has the number.
const wsaReset = syscall.Errno(10054)

// TestFailedConnectionIsReset: a connection given up is reset, so the system
// does not go on delivering what was written into it.
func TestFailedConnectionIsReset(t *testing.T) {
	srv := hatest.New(t)
	g, addr := gated(t, srv.URL())
	_, r, _ := start(t, ha.Options{
		URL: addr, Token: hatest.Token, PingInterval: 50 * time.Millisecond, CallTimeout: 300 * time.Millisecond,
		MinBackoff: time.Hour, Logger: slog.New(slog.DiscardHandler),
	})
	r.wait(t, "connected")
	g.set(true)
	r.wait(t, "disconnected")
	g.set(false)
	select {
	case err := <-g.ended:
		if !errors.Is(err, syscall.ECONNRESET) && !errors.Is(err, wsaReset) {
			t.Fatalf("the client's connection ended with %v, want a reset", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the connection stayed")
	}
}
