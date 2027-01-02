// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// TestEraseDuringASave: Home Assistant accepts commands and answers none. A
// selection saved then waits for it, and neither an erase nor a status page
// waits for the save.
func TestEraseDuringASave(t *testing.T) {
	srv := hatest.New(t)
	u, err := url.Parse(srv.URL())
	if err != nil {
		t.Fatal(err)
	}
	var silent atomic.Bool
	l := relay(t, u.Host, &silent)
	m, web := startsEnv(t, map[string]string{"HA_URL": "ws://" + l + u.Path})
	d := startDaemon(t, config.MapEnv(m), web)
	silent.Store(true)
	saved := make(chan struct{})
	go func() {
		defer close(saved)
		_, _, _ = d.do(http.MethodPut, "/api/v1/node/exposure", `{"items":[{"key":"reg-light-kitchen","enabled":false}]}`)
	}()
	d.logged("bridge.selection_applied")
	time.Sleep(100 * time.Millisecond) // the save is at its sync
	began := time.Now()
	d.want(http.MethodPost, "/api/v1/node/maintenance/erase", eraseBody, http.StatusNoContent)
	d.want(http.MethodGet, "/api/v1/node/status", "", http.StatusOK)
	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("the erase and a status page took %v", took)
	}
	<-saved
	d.stop()
}

// relay passes connections on to host and drops what host sends while silent.
func relay(t *testing.T, host string, silent *atomic.Bool) (addr string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s, err := net.Dial("tcp", host)
			if err != nil {
				_ = c.Close()
				continue
			}
			go func() { _, _ = io.Copy(s, c); _ = s.Close() }()
			go func() {
				defer func() { _ = c.Close() }()
				buf := make([]byte, 64<<10)
				for {
					n, err := s.Read(buf)
					if err != nil {
						return
					}
					if !silent.Load() {
						_, _ = c.Write(buf[:n])
					}
				}
			}()
		}
	}()
	return l.Addr().String()
}
