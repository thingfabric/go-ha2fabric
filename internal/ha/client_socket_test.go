// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors. Portions derived from Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0. Portions derived from Home Assistant Supervisor, Copyright The Home Assistant Authors, Apache-2.0.

package ha_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// seen is what the socket's server saw of the client.
type seen struct {
	mu          sync.Mutex
	host, path  string
	authHeader  []string
	accessToken []string
	auths       int
	firstFrame  string
}

// unixServer serves h on a Unix socket and returns its path. The path
// stays short: a Unix socket's path is bounded (104 bytes on macOS).
func unixServer(t *testing.T, h http.Handler) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "hs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return path
}

// proxyLike is the Supervisor's proxy as an add-on meets it on its
// socket: auth_required, an auth message whose token it ignores, auth_ok
// (supervisor api/proxy.py:389-400 at 35a0ef4); with authOKFirst, a
// server that identified the connection already and sends auth_ok at
// once (Core's own Unix socket, websocket_api/http.py:406-409, auth.py:
// 71-81 at 2026.12.2). Both answer every command with a success.
func proxyLike(s *seen, authOKFirst bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/core/api/camera_proxy/camera.a" {
			s.mu.Lock()
			s.authHeader = append(s.authHeader, r.Header.Get("Authorization"))
			s.mu.Unlock()
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte{0xff, 0xd8})
			return
		}
		s.mu.Lock()
		s.host, s.path = r.Host, r.URL.Path
		s.authHeader = append(s.authHeader, r.Header.Get("Authorization"))
		s.mu.Unlock()
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		ctx := r.Context()
		if !authOKFirst {
			send(ctx, ws, `{"type":"auth_required","ha_version":"2026.12.2"}`)
			_, b, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var auth struct {
				Type        string `json:"type"`
				AccessToken string `json:"access_token"`
			}
			_ = json.Unmarshal(b, &auth)
			s.mu.Lock()
			s.auths++
			s.accessToken = append(s.accessToken, auth.AccessToken)
			s.mu.Unlock()
		}
		send(ctx, ws, `{"type":"auth_ok","ha_version":"2026.12.2"}`)
		first := true
		for {
			_, b, err := ws.Read(ctx)
			if err != nil {
				return
			}
			var cmd struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			}
			if json.Unmarshal(b, &cmd) != nil {
				return
			}
			if first {
				s.mu.Lock()
				s.firstFrame = cmd.Type
				s.mu.Unlock()
				first = false
			}
			send(ctx, ws, `{"id":`+itoa(cmd.ID)+`,"type":"result","success":true,"result":null}`)
		}
	})
}

// TestClientOverSupervisorSocket: with Socket set the WebSocket and the
// camera proxy's REST request go over the Unix socket, to the URL's paths
// under its Host; without a token the auth message carries an empty one
// and no Authorization header is sent, with one it is sent as before.
func TestClientOverSupervisorSocket(t *testing.T) {
	for _, tc := range []struct {
		name, token, header string
	}{
		{"no token", "", ""},
		{"token", "sup", "Bearer sup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &seen{}
			sock := unixServer(t, proxyLike(s, false))
			c, r, _ := start(t, ha.Options{
				URL: "ws://supervisor/core/websocket", Socket: sock, Token: tc.token,
				Events: []string{ha.EventStateChanged}, MinBackoff: time.Hour, Logger: slog.New(slog.DiscardHandler),
			})
			r.wait(t, "connected")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, _, err := c.Image(ctx, "camera.a", 0, 0); err != nil {
				t.Fatalf("camera proxy over the socket: %v", err)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.host != "supervisor" || s.path != "/core/websocket" {
				t.Fatalf("handshake to host %q path %q", s.host, s.path)
			}
			if s.auths != 1 || len(s.accessToken) != 1 || s.accessToken[0] != tc.token {
				t.Fatalf("%d auth messages, the expected token not sent (token set %v)", s.auths, tc.token != "")
			}
			// The handshake carries no header (the token goes in the auth
			// message), the camera request the token's Bearer header, if any.
			if len(s.authHeader) != 2 || s.authHeader[0] != "" || s.authHeader[1] != tc.header {
				t.Fatalf("%d requests, Authorization headers not as expected (token set %v)", len(s.authHeader), tc.token != "")
			}
		})
	}
}

// TestClientAuthOKFirst: a server that sends auth_ok at once is
// connected without an auth message — the first frame the client sends
// is its first command.
func TestClientAuthOKFirst(t *testing.T) {
	s := &seen{}
	sock := unixServer(t, proxyLike(s, true))
	c, r, _ := start(t, ha.Options{
		URL: "ws://supervisor/core/websocket", Socket: sock,
		Events: []string{ha.EventStateChanged}, MinBackoff: time.Hour, Logger: slog.New(slog.DiscardHandler),
	})
	r.wait(t, "connected")
	if !c.Connected() {
		t.Fatal("not connected")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auths != 0 || s.firstFrame != "subscribe_events" {
		t.Fatalf("auth messages %d, first frame %q", s.auths, s.firstFrame)
	}
}
