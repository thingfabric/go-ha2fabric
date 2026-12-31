// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package web

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

// This file is self-contained: it knows net only, and neither the web UI
// nor its configuration, so another daemon of the family can take it as it
// stands.

// connPool bounds the open connections of one group of clients: total for
// the group, perClient for each address in it. A group has a pool of its
// own so that its clients cannot take the connections of another's.
type connPool struct {
	name             string
	total, perClient int

	open    int
	clients map[netip.Addr]int
	// refused counts the connections closed since the last report, which
	// came at reported.
	refused  int
	reported time.Time
}

// refusalPause is how long a pool that refuses connections stays silent
// after it said so: refusals come at the clients' pace, the log lines do
// not.
const refusalPause = time.Minute

// limitedListener closes a connection beyond its pool's bounds as soon as
// it is accepted, before anything is read from it. It does not leave it in
// the backlog instead: there it would hold up the clients of the pools
// that have room.
type limitedListener struct {
	net.Listener
	// pool is the pool of a client's address.
	pool func(netip.Addr) *connPool
	// report hears that pool refused connections: client's, and how many
	// since the last report. At most once per pool and refusalPause.
	report func(pool string, client netip.Addr, refused int)

	mu sync.Mutex // guards every pool
}

// limitConns is ln with the connections of each client counted in the pool
// that pool names for its address. The pools are the listener's from here
// on.
func limitConns(ln net.Listener, pool func(netip.Addr) *connPool, report func(pool string, client netip.Addr, refused int)) net.Listener {
	return &limitedListener{Listener: ln, pool: pool, report: report}
}

// Accept returns the next connection that has room in its pool.
func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		client := remoteIP(c)
		p := l.pool(client)
		if l.take(p, client) {
			return &limitedConn{Conn: c, release: sync.OnceFunc(func() { l.release(p, client) })}, nil
		}
		_ = c.Close()
	}
}

// take counts a connection of client in p, or reports that it has no room.
func (l *limitedListener) take(p *connPool, client netip.Addr) bool {
	l.mu.Lock()
	if p.open < p.total && p.clients[client] < p.perClient {
		if p.clients == nil {
			p.clients = map[netip.Addr]int{}
		}
		p.open++
		p.clients[client]++
		l.mu.Unlock()
		return true
	}
	p.refused++
	n := 0
	if now := time.Now(); now.Sub(p.reported) >= refusalPause {
		n, p.refused, p.reported = p.refused, 0, now
	}
	l.mu.Unlock()
	if n > 0 {
		l.report(p.name, client, n)
	}
	return false
}

func (l *limitedListener) release(p *connPool, client netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p.open--
	p.clients[client]--
	if p.clients[client] == 0 {
		delete(p.clients, client)
	}
}

// limitedConn gives its place back when it is closed.
type limitedConn struct {
	net.Conn
	release func()
}

func (c *limitedConn) Close() error {
	err := c.Conn.Close()
	c.release()
	return err
}

// remoteIP is the address c comes from, an IPv4 one in its IPv4 form; the
// zero Addr when it is not an IP address.
func remoteIP(c net.Conn) netip.Addr {
	a, ok := c.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return netip.Addr{}
	}
	return a.AddrPort().Addr().Unmap()
}
