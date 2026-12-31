// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package web

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	fabricui "thingfabric.dev/go-fabric-ui/fabricui"
)

// logBuffer is a log the server writes while the test reads it.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// serveLimited runs a server with set applied to its limits and returns its
// address and its log.
func serveLimited(t *testing.T, ui fabricui.Options, set func(*limits)) (addr string, logs *logBuffer) {
	t.Helper()
	logs = &logBuffer{}
	s := mustNew(t, Options{Listen: "127.0.0.1:0", Logger: slog.New(slog.NewTextHandler(logs, nil)), UI: ui})
	set(&s.limits)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	listening := regexp.MustCompile(`msg=web\.listening addr=(\S+)`)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if m := listening.FindStringSubmatch(logs.String()); m != nil {
			return m[1], logs
		}
		if time.Now().After(deadline) {
			t.Fatalf("not listening\n%s", logs.String())
		}
	}
}

func dial(t *testing.T, addr string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func ask(t *testing.T, c net.Conn, path string) {
	t.Helper()
	if _, err := io.WriteString(c, "GET "+path+" HTTP/1.1\r\nHost: 127.0.0.1\r\n"+fabricui.RequestHeader+": 1\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
}

// answered reports whether c gets an answer to a request, false when the
// server closed it.
func answered(t *testing.T, c net.Conn) bool {
	t.Helper()
	_, _ = io.WriteString(c, "GET "+LivePath+" HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n")
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("neither an answer nor the connection's end")
	}
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// TestWriteTimeout: a client that asks for more than it reads loses its
// connection once the write timeout is over.
func TestWriteTimeout(t *testing.T) {
	addr, _ := serveLimited(t, fabricui.Options{Admin: ReadOnly}, func(l *limits) { l.write = 300 * time.Millisecond })
	c := dial(t, addr)
	ask(t, c, "/")
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	page, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	m := regexp.MustCompile(`src="\./?([^"]+\.js)"`).FindSubmatch(page)
	if m == nil {
		t.Fatalf("no script in the page: %.300s", page)
	}

	// The same large file often enough to fill every buffer between the two.
	const asks = 64
	c = dial(t, addr)
	_, _ = io.WriteString(c, strings.Repeat("GET /"+string(m[1])+" HTTP/1.1\r\nHost: 127.0.0.1\r\n\r\n", asks))
	time.Sleep(time.Second) // past the timeout, reading nothing
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	r, whole := bufio.NewReader(c), 0
	for ; ; whole++ {
		res, err := http.ReadResponse(r, nil)
		if err != nil {
			break
		}
		_, err = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if err != nil {
			break
		}
	}
	if whole == asks {
		t.Fatal("the server waited for a client that did not read")
	}
}

// TestStreamOutlivesTimeouts: the event stream stays open past the server's
// read and write timeouts and still carries an event.
func TestStreamOutlivesTimeouts(t *testing.T) {
	events := fabricui.NewEvents()
	addr, _ := serveLimited(t, fabricui.Options{Admin: From("127.0.0.1"), Events: events}, func(l *limits) {
		l.header, l.read, l.write = 200*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
	})
	c := dial(t, addr)
	ask(t, c, "/api/v1/node/stream")
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	res, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("%v %v", res, err)
	}
	defer func() { _ = res.Body.Close() }()
	lines := bufio.NewScanner(res.Body)
	if !lines.Scan() || !strings.Contains(lines.Text(), "connected") {
		t.Fatalf("no stream: %q %v", lines.Text(), lines.Err())
	}
	time.Sleep(time.Second) // past every timeout
	events.Publish(context.Background(), fabricui.Event{Type: "exposure_changed", Data: map[string]string{}})
	for lines.Scan() {
		if strings.Contains(lines.Text(), "exposure_changed") {
			return
		}
	}
	t.Fatalf("the stream ended: %v", lines.Err())
}

// TestConnectionLimit: a connection beyond an address's share is closed
// unanswered, with one log line, and the next has room once one ended.
func TestConnectionLimit(t *testing.T) {
	addr, logs := serveLimited(t, fabricui.Options{Admin: ReadOnly}, func(l *limits) { l.loopback = [2]int{8, 3} })
	open := make([]net.Conn, 3)
	for i := range open {
		if open[i] = dial(t, addr); !answered(t, open[i]) {
			t.Fatalf("connection %d refused", i+1)
		}
	}
	for range 4 {
		if answered(t, dial(t, addr)) {
			t.Fatal("a connection beyond the limit was served")
		}
	}
	if n := strings.Count(logs.String(), "web.connections_refused"); n != 1 {
		t.Fatalf("%d refusal lines, want 1\n%s", n, logs.String())
	}
	if !answered(t, open[0]) {
		t.Fatal("an open connection was cut")
	}
	_ = open[0].Close()
	for deadline := time.Now().Add(5 * time.Second); !answered(t, dial(t, addr)); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no room after a connection ended")
		}
	}
}

// TestConnectionPools: loopback, the clients WEB_ALLOW lists and the others
// are counted apart, so the others leave the listed ones their room; one
// address leaves room for the next of its group.
func TestConnectionPools(t *testing.T) {
	s := mustNew(t, Options{Allow: []string{"172.30.32.2", "192.168.1.20"}})
	pool := s.pools()
	l := &limitedListener{pool: pool, report: func(string, netip.Addr, int) {}}
	fill := func(ip string) (n int) {
		a := netip.MustParseAddr(ip)
		for l.take(pool(a), a) {
			n++
		}
		return n
	}
	for _, c := range []struct {
		ip   string
		want int
	}{
		{"192.168.1.66", s.limits.refused[1]},
		{"192.168.1.67", s.limits.refused[1]},
		{"172.30.32.2", s.limits.admitted[1]},
		{"192.168.1.20", s.limits.admitted[1]},
		{"127.0.0.1", s.limits.loopback[1]},
		{"::1", s.limits.loopback[1]},
		{"127.0.0.2", 0}, // the group is full
	} {
		if got := fill(c.ip); got != c.want {
			t.Errorf("%s: %d connections, want %d", c.ip, got, c.want)
		}
	}
	a := netip.MustParseAddr("192.168.1.66")
	l.release(pool(a), a)
	if got := fill("192.168.1.66"); got != 1 {
		t.Errorf("after one ended %d more, want 1", got)
	}
	open := mustNew(t, Options{}).pools()
	if p := open(a); p.name != "admitted" {
		t.Errorf("without WEB_ALLOW a client is %s", p.name)
	}
}
