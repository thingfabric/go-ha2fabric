// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// The member a state's attributes are held under
// (homeassistant/core.py:2054-2080 at 2026.12.2), as it stands on the wire,
// and the member readFrame puts beside attributes it left out: their size in
// bytes ([State.Oversized]).
const (
	attributesMember = `"attributes"`
	elidedMember     = `"ha2fabric_elided"`
)

// attributesShare is the part of a message's remaining room one state's
// attributes may take ([readFrame]). With DefaultReadLimit it leaves
// MaxStateBytes in force until half the limit is used, and from there
// bounds each state to less the fuller the message is, so the large
// attributes give way and ordinary ones, a few KiB, still fit. The figure is
// this module's judgement.
const attributesShare = 128

// errFrameTooLarge is a message that stays over the read limit without
// its large attributes. result is the id of the command it answers, 0
// when it is no result.
type errFrameTooLarge struct {
	limit  int64
	result int64
}

func (e *errFrameTooLarge) Error() string {
	return fmt.Sprintf("%v of %d bytes", ErrReadLimit, e.limit)
}

func (e *errFrameTooLarge) Unwrap() error { return ErrReadLimit }

// readFrame reads one message of Home Assistant from r, at most limit
// bytes of it in memory. get_states is one message with every entity's
// attributes, and Home Assistant bounds neither, so the limit is not put on
// the message as it arrives: attributes over their bound (MaxStateBytes, or
// less in a message that fills up, attributesShare) are left out while
// they are read, with their size in their place, and the message goes on
// behind them. One entity's attributes so never cost the other entities
// their state. A message that is over limit all the same — a registry list,
// say — is read to its end, so the connection stays usable, and is an
// *errFrameTooLarge.
func readFrame(r io.Reader, limit int64) ([]byte, error) {
	f := frameFilter{limit: int(limit)}
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 && !f.write(buf[:n]) {
			if _, err := io.Copy(io.Discard, r); err != nil {
				return nil, err
			}
			return nil, &errFrameTooLarge{limit: limit, result: resultID(f.out)}
		}
		if errors.Is(err, io.EOF) {
			return f.out, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// frameFilter copies a JSON message to out without the attributes that
// are over their bound. It follows strings and nesting only: whether the
// message is well-formed is the decoder's to say.
type frameFilter struct {
	limit int
	out   []byte

	inString, escaped bool
	depth             int
	// str is where the last string of out began and strEnd where it ended:
	// before a colon it is the member's name.
	str, strEnd int
	// value is where the attributes being read began in out, 0 outside
	// them, valueDepth the nesting of the state that holds them, and size
	// their bytes so far; bound is what they may take, and skipping is set
	// once they took more.
	value, valueDepth, size, bound int
	skipping                       bool
}

// write takes the message's next bytes; false once out is over the limit.
func (f *frameFilter) write(p []byte) bool {
	for _, c := range p {
		if f.value > 0 {
			f.attribute(c)
		} else {
			f.copy(c)
		}
		if len(f.out) > f.limit {
			return false
		}
	}
	return true
}

// copy takes one byte outside a state's attributes.
func (f *frameFilter) copy(c byte) {
	f.out = append(f.out, c)
	switch {
	case f.inString:
		if f.quoted(c) {
			f.strEnd = len(f.out)
		}
	case c == '"':
		f.inString, f.str = true, len(f.out)-1
	case c == '{', c == '[':
		f.depth++
	case c == '}', c == ']':
		f.depth--
	case c == ':' && f.strEnd > f.str && string(f.out[f.str:f.strEnd]) == attributesMember:
		f.value, f.valueDepth, f.size, f.skipping = len(f.out), f.depth, 0, false
		f.bound = min(MaxStateBytes, (f.limit-len(f.out))/attributesShare)
	}
}

// attribute takes one byte of a state's attributes, or the one behind
// them, which ends them.
func (f *frameFilter) attribute(c byte) {
	if !f.inString && f.depth == f.valueDepth && (c == ',' || c == '}') {
		if f.skipping {
			f.out = append(f.out, "null,"+elidedMember+":"+strconv.Itoa(f.size)...)
		}
		f.value, f.strEnd = 0, 0
		f.copy(c)
		return
	}
	switch {
	case f.inString:
		f.quoted(c)
	case c == '"':
		f.inString = true
	case c == '{', c == '[':
		f.depth++
	case c == '}', c == ']':
		f.depth--
	}
	f.size++
	if f.skipping {
		return
	}
	f.out = append(f.out, c)
	if f.size > f.bound {
		f.skipping, f.out = true, f.out[:f.value]
	}
}

// quoted takes one byte inside a string and reports whether it ends it.
func (f *frameFilter) quoted(c byte) bool {
	switch {
	case f.escaped:
		f.escaped = false
	case c == '\\':
		f.escaped = true
	case c == '"':
		f.inString = false
		return true
	}
	return false
}

// resultID is the id of the command that head, the beginning of a message,
// is the result of, or 0. Home Assistant writes a result's id and type
// first (websocket_api/messages.py:63-78 at 2026.12.2).
func resultID(head []byte) int64 {
	d := json.NewDecoder(bytes.NewReader(head))
	d.UseNumber()
	var tok [5]json.Token
	for i := range tok {
		var err error
		if tok[i], err = d.Token(); err != nil {
			return 0
		}
	}
	id, ok := tok[2].(json.Number)
	if tok[0] != json.Delim('{') || tok[1] != "id" || !ok || tok[3] != "type" || tok[4] != TypeResult {
		return 0
	}
	n, err := id.Int64()
	if err != nil {
		return 0
	}
	return n
}
