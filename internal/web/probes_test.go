// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package web

import (
	"net/http"
	"net/http/httptest"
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
