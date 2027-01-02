// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package web

import (
	"log"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// ErrorLog is an http.Server's ErrorLog on logger, at warn: an accept that
// fails, a handler that panics. net/http writes them at the pace they come, up
// to one a request; of each kind one line a minute goes through, with how many
// were left out since the one before.
func ErrorLog(logger *slog.Logger) *log.Logger {
	return log.New(&errorWriter{log: logger, kinds: map[string]*errorKind{}}, "", 0)
}

// errorPause is how long a kind of error stays silent after a line.
const errorPause = time.Minute

// maxErrorKinds bounds the kinds kept apart; what comes beyond is one kind.
const maxErrorKinds = 32

type errorWriter struct {
	log *slog.Logger

	mu    sync.Mutex
	kinds map[string]*errorKind
}

type errorKind struct {
	said    time.Time
	dropped int
}

// Write takes one line of net/http's, which log.Logger writes at once.
func (w *errorWriter) Write(p []byte) (int, error) {
	line := strings.TrimRight(string(p), "\n")
	// net/http's lines begin with the kind ("http: Accept error: ",
	// "http: panic serving <address>: "); an address or an error follows.
	kind := line
	if f := strings.Fields(line); len(f) > 3 {
		kind = strings.Join(f[:3], " ")
	}
	w.mu.Lock()
	k := w.kinds[kind]
	if k == nil {
		if len(w.kinds) >= maxErrorKinds {
			kind = ""
			k = w.kinds[kind]
		}
		if k == nil {
			k = &errorKind{}
			w.kinds[kind] = k
		}
	}
	now := time.Now()
	if !k.said.IsZero() && now.Sub(k.said) < errorPause {
		k.dropped++
		w.mu.Unlock()
		return len(p), nil
	}
	dropped := k.dropped
	k.said, k.dropped = now, 0
	w.mu.Unlock()
	w.log.Warn("web.server_error", slog.String("error", line), slog.Int("dropped", dropped))
	return len(p), nil
}
