// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"log/slog"
	"sync"
	"time"
)

// dropEvery is how often a run of dropped items is summed up in the log.
const dropEvery = 10 * time.Second

// dropLog logs a run of dropped items (a full work or command queue, commands
// refused during an outage) as one line at its first item and then, every interval while items
// keep being dropped, one line with their count: one line per item would
// fill go-fabric's log ring, and the operation page would show nothing
// else.
type dropLog struct {
	log   *slog.Logger
	msg   string
	hint  string
	every time.Duration
	// warn logs at Warn instead: whoever asked was told.
	warn bool

	mu     sync.Mutex
	n      int
	active bool
}

// drop counts one dropped item; attrs describe the first of a run.
func (d *dropLog) drop(attrs ...slog.Attr) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active {
		d.n++
		return
	}
	d.active = true
	args := make([]any, 0, len(attrs)+2)
	for _, a := range attrs {
		args = append(args, a)
	}
	d.line(append(args, slog.Int("dropped", 1), slog.String("hint", d.hint))...)
	time.AfterFunc(d.every, d.flush)
}

// flush logs the items dropped since the last line, and ends the run when
// there were none.
func (d *dropLog) flush() {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := d.n
	d.n = 0
	if n == 0 {
		d.active = false
		return
	}
	d.line(slog.Int("dropped", n), slog.Duration("within", d.every), slog.String("hint", d.hint))
	time.AfterFunc(d.every, d.flush)
}

func (d *dropLog) line(args ...any) {
	if d.warn {
		d.log.Warn(d.msg, args...)
		return
	}
	d.log.Error(d.msg, args...)
}
