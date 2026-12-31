// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha

import (
	"encoding/json"
	"testing"
)

// TestCompressedState: a state of subscribe_entities reads as one of
// get_states; one over the bound comes without its attributes, and one that
// does not decode is an error, not an empty state.
func TestCompressedState(t *testing.T) {
	const whole = `{"s":"on","a":{"friendly_name":"A"},"lc":1764000000,"lu":1764000001.5}`
	st, err := compressedState("light.a", json.RawMessage(whole), len(whole))
	if err != nil || st.EntityID != "light.a" || st.State != "on" || st.Oversized != 0 || st.Attributes["friendly_name"] != "A" {
		t.Fatalf("%+v, %v", st, err)
	}
	if st.LastChanged != isoTime(1764000000) || st.LastUpdated != isoTime(1764000001.5) || st.LastChanged == st.LastUpdated {
		t.Fatalf("changed %q, updated %q", st.LastChanged, st.LastUpdated)
	}
	if st, err = compressedState("light.a", json.RawMessage(whole), len(whole)-1); err != nil || st.Oversized != len(whole) || st.Attributes != nil || st.State != "on" {
		t.Fatalf("over the bound: %+v, %v", st, err)
	}
	if st, err = compressedState("light.a", json.RawMessage(`{"s":"off","lc":1764000000}`), 100); err != nil || st.LastUpdated != st.LastChanged {
		t.Fatalf("without lu: %+v, %v", st, err)
	}
	for _, raw := range []string{`{"s":1}`, `[]`, `{"s":"on","a":[]}`} {
		if st, err := compressedState("light.a", json.RawMessage(raw), 100); err == nil {
			t.Errorf("%s decoded to %+v", raw, st)
		}
	}
}
