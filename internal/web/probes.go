// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package web

import (
	"io"
	"net/http"
	"strings"
)

// The health routes. HealthPath says whether Home Assistant is connected and
// which parts of the daemon do not run ([Health]); LivePath that the daemon is
// alive, whatever those say, so nobody who asks it restarts a daemon over what
// a restart does not bring back.
const (
	HealthPath = "/healthz"
	LivePath   = "/livez"
)

// Degraded is the first line of HealthPath's answer while a part of the daemon
// does not run.
const Degraded = "degraded"

// Health is what HealthPath answers.
type Health struct {
	// Connected is the connection to Home Assistant.
	Connected bool
	// Down names each part of the daemon that does not run, one line each,
	// without the reason: whoever reaches the route need not see it.
	Down []string
}

// Probes answers GET and HEAD of LivePath with 200 "ok", and of HealthPath from
// health: 503 "unavailable" while Home Assistant is not connected, else 200,
// "ok" or "degraded" when a part does not run; the lines of Down follow. nil
// serves no HealthPath. Who may ask is the caller's concern.
func Probes(health func() Health) http.Handler {
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, code int, lines ...string) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, strings.Join(lines, "\n")+"\n")
	}
	mux.HandleFunc("GET "+LivePath, func(w http.ResponseWriter, _ *http.Request) { answer(w, http.StatusOK, "ok") })
	if health == nil {
		return mux
	}
	mux.HandleFunc("GET "+HealthPath, func(w http.ResponseWriter, _ *http.Request) {
		h := health()
		code, word := http.StatusOK, "ok"
		switch {
		case !h.Connected:
			code, word = http.StatusServiceUnavailable, "unavailable"
		case len(h.Down) > 0:
			word = Degraded
		}
		answer(w, code, append([]string{word}, h.Down...)...)
	})
	return mux
}
