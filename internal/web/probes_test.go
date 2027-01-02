// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package web

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestProbes: the answers of the health routes. What does not run is named
// beside both words, and it alone is no 503.
func TestProbes(t *testing.T) {
	var now Health
	h := Probes(func() Health { return now })
	ask := func(h http.Handler, method, path string) (int, string) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
		return rec.Code, rec.Body.String()
	}
	down := []string{"node alexa: retrying", "web UI: failed"}
	for _, c := range []struct {
		health Health
		code   int
		body   string
	}{
		{Health{Connected: true}, 200, "ok\n"},
		{Health{Connected: true, Down: down}, 200, "degraded\nnode alexa: retrying\nweb UI: failed\n"},
		{Health{}, 503, "unavailable\n"},
		{Health{Down: down}, 503, "unavailable\nnode alexa: retrying\nweb UI: failed\n"},
	} {
		now = c.health
		if code, body := ask(h, http.MethodGet, HealthPath); code != c.code || body != c.body {
			t.Errorf("%+v: %d %q, want %d %q", c.health, code, body, c.code, c.body)
		}
		if code, body := ask(h, http.MethodGet, LivePath); code != 200 || body != "ok\n" {
			t.Errorf("%+v: live %d %q", c.health, code, body)
		}
	}
	if code, _ := ask(h, http.MethodPost, LivePath); code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", code)
	}
	if code, _ := ask(Probes(nil), http.MethodGet, HealthPath); code != http.StatusNotFound {
		t.Errorf("without a health: %d", code)
	}
}

// TestErrorLog: a kind of net/http's errors writes one line a minute,
// whatever address or error follows it, and the next line says how many were
// left out.
func TestErrorLog(t *testing.T) {
	var logs logBuffer
	l := ErrorLog(slog.New(slog.NewTextHandler(&logs, nil)))
	for range 1000 {
		l.Printf("http: Accept error: accept tcp [::]:8099: accept4: too many open files; retrying in %v", "5ms")
	}
	l.Printf("http: panic serving 192.0.2.1:4000: boom\ngoroutine 1 [running]")
	l.Printf("http: panic serving 192.0.2.1:4001: boom\ngoroutine 2 [running]")
	if got := strings.Count(logs.String(), "msg=web.server_error"); got != 2 {
		t.Fatalf("%d lines, want one of each kind\n%s", got, logs.String())
	}
	w := l.Writer().(*errorWriter)
	w.mu.Lock()
	k := w.kinds["http: Accept error:"]
	if k == nil {
		t.Fatalf("kinds %v", w.kinds)
	}
	k.said = k.said.Add(-errorPause)
	w.mu.Unlock()
	l.Printf("http: Accept error: again")
	if out := logs.String(); !strings.Contains(out, "dropped=999") {
		t.Fatalf("the next line does not count the dropped ones\n%s", out)
	}
	for i := range 10 * maxErrorKinds {
		l.Printf("kind %d of many", i)
	}
	if n := len(w.kinds); n > maxErrorKinds+1 {
		t.Fatalf("%d kinds kept", n)
	}
}
