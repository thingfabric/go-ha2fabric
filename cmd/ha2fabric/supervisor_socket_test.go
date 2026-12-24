// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestSupervisorOverSocket: with SUPERVISOR_SOCKET the gate's GET /info
// and GET /addons/self/info go over the Unix socket, under the Host
// "supervisor"; without a token no Authorization header is sent, with
// one it is sent as before.
func TestSupervisorOverSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "ss")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Host+r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		switch r.URL.Path {
		case "/info":
			_, _ = fmt.Fprint(w, `{"result":"ok","data":{"supervisor":"2026.12.1"}}`)
		case "/addons/self/info":
			_, _ = fmt.Fprint(w, `{"result":"ok","data":{"ip_address":"172.30.32.1"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	for _, tc := range []struct{ name, token, header string }{
		{"no token", "", ""},
		{"token", "sup-token", "Bearer sup-token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			seen = nil
			mu.Unlock()
			g := newSupervisorGate(tc.token, sock, slog.New(slog.DiscardHandler))
			g.retry, g.recheck = 10*time.Millisecond, time.Hour
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); g.run(ctx) }()
			eventually(t, "the gate open", g.open)
			cancel()
			<-done
			a, err := addonAddress(context.Background(), supervisorClient(sock), addonInfoURL, tc.token)
			if err != nil || a.String() != "172.30.32.1" {
				t.Fatalf("address %v, %v", a, err)
			}
			mu.Lock()
			defer mu.Unlock()
			want := []string{"supervisor/info " + tc.header, "supervisor/addons/self/info " + tc.header}
			if len(seen) != 2 || seen[0] != want[0] || seen[1] != want[1] {
				t.Fatalf("%d requests, not the expected paths and headers (token set %v)", len(seen), tc.token != "")
			}
		})
	}
}
