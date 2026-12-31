// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/iotest"
)

// TestReadFrame: a message without large attributes is copied byte for
// byte; large attributes are replaced by their size, whatever stands in
// them, and what follows them is read.
func TestReadFrame(t *testing.T) {
	const limit = 128 * 100 // attributes of up to about 100 bytes
	big := strings.Repeat(`x\"},{\\`, 40)
	for name, c := range map[string]struct{ in, want string }{
		"nothing large": {
			`{"id":1,"type":"result","result":[{"entity_id":"a.b","attributes":{"a":[1,{"b":"}\""}]},"state":"on"}]}`,
			`{"id":1,"type":"result","result":[{"entity_id":"a.b","attributes":{"a":[1,{"b":"}\""}]},"state":"on"}]}`,
		},
		"spaces": {`{ "attributes" : { "a" : 1 } , "b" : 2 }`, `{ "attributes" : { "a" : 1 } , "b" : 2 }`},
		"large in the middle": {
			`[{"attributes":{"a":"` + big + `","attributes":{}},"state":"on"},{"attributes":{"b":1}}]`,
			`[{"attributes":null,"ha2fabric_elided":` + size(`{"a":"`+big+`","attributes":{}}`) + `,"state":"on"},{"attributes":{"b":1}}]`,
		},
		"large at the end": {
			`{"new_state":{"attributes":["` + big + `"]}}`,
			`{"new_state":{"attributes":null,"ha2fabric_elided":` + size(`["`+big+`"]`) + `}}`,
		},
		"the name as a value": {`["attributes",{"a":"attributes"}]`, `["attributes",{"a":"attributes"}]`},
	} {
		t.Run(name, func(t *testing.T) {
			if !json.Valid([]byte(c.in)) || !json.Valid([]byte(c.want)) {
				t.Fatal("the case is not JSON")
			}
			got, err := readFrame(iotest.OneByteReader(strings.NewReader(c.in)), limit)
			if err != nil || string(got) != c.want {
				t.Fatalf("%v\n got %s\nwant %s", err, got, c.want)
			}
		})
	}
}

func size(s string) string {
	b, _ := json.Marshal(len(s))
	return string(b)
}

// TestReadFrameTooLarge: a message over the limit is read to its end and
// names the command it answers when it is a result.
func TestReadFrameTooLarge(t *testing.T) {
	pad := `"` + strings.Repeat("x", 200) + `"`
	for in, want := range map[string]int64{
		`{"id":7,"type":"result","success":true,"result":` + pad + `}`: 7,
		`{"type":"event","event":` + pad + `,"id":7}`:                  0,
		`{"id":7,"type":"event","event":` + pad + `}`:                  0,
		pad: 0,
	} {
		r := strings.NewReader(in)
		_, err := readFrame(r, 100)
		tl, ok := errors.AsType[*errFrameTooLarge](err)
		if !ok || !errors.Is(err, ErrReadLimit) || tl.result != want || r.Len() != 0 {
			t.Errorf("%.40s…: %v, result %+v, %d bytes left", in, err, tl, r.Len())
		}
	}
}

// FuzzReadFrame: whatever arrives, no more than the limit is kept, and a
// JSON message stays one.
func FuzzReadFrame(f *testing.F) {
	f.Add([]byte(`{"id":1,"type":"result","result":[{"attributes":{"a":"xxxxxxxxxxxxxxxxxxxxxx"},"state":"on"}]}`))
	f.Add([]byte(`{"attributes":[[[]]],"attributes":"\"attributes\":"}`))
	f.Add([]byte(`{"attributes"`))
	f.Fuzz(func(t *testing.T, in []byte) {
		const limit = 1024
		out, err := readFrame(bytes.NewReader(in), limit)
		if err != nil {
			if !errors.Is(err, ErrReadLimit) {
				t.Fatal(err)
			}
			return
		}
		if len(out) > limit {
			t.Fatalf("kept %d bytes", len(out))
		}
		if json.Valid(in) && !json.Valid(out) {
			t.Fatalf("%q became %q", in, out)
		}
	})
}
