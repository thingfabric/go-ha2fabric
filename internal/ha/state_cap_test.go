// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
)

// bigState is a state object of about n bytes, its attributes the bulk.
func bigState(id string, n int) string {
	return `{"entity_id":"` + id + `","state":"on","attributes":{"friendly_name":"Big","blob":"` + strings.Repeat("x", n) +
		`"},"last_changed":"2026-11-24T10:00:00Z","last_updated":"2026-11-24T10:00:01Z"}`
}

// TestStateOverTheCap: a state over MaxStateBytes keeps its id, its state
// and its times and drops its attributes, saying so in Oversized; one
// under it decodes whole. The same holds inside state_changed.
func TestStateOverTheCap(t *testing.T) {
	var st ha.State
	if err := json.Unmarshal([]byte(bigState("sensor.big", ha.MaxStateBytes)), &st); err != nil {
		t.Fatal(err)
	}
	if st.EntityID != "sensor.big" || st.State != "on" || st.LastUpdated != "2026-11-24T10:00:01Z" || st.Attributes != nil || st.Oversized <= ha.MaxStateBytes {
		t.Fatalf("a state over the cap: %q %q %q attributes %d, oversized %d", st.EntityID, st.State, st.LastUpdated, len(st.Attributes), st.Oversized)
	}
	var small ha.State
	if err := json.Unmarshal([]byte(bigState("sensor.small", 100)), &small); err != nil {
		t.Fatal(err)
	}
	if small.Attributes["friendly_name"] != "Big" || small.Oversized != 0 {
		t.Fatalf("a state under the cap: %+v", small)
	}
	var sc ha.StateChanged
	if err := json.Unmarshal([]byte(`{"entity_id":"sensor.big","old_state":null,"new_state":`+bigState("sensor.big", ha.MaxStateBytes)+`}`), &sc); err != nil {
		t.Fatal(err)
	}
	if sc.NewState == nil || sc.NewState.Attributes != nil || sc.NewState.Oversized == 0 {
		t.Fatalf("state_changed over the cap: %+v", sc.NewState)
	}
}

// TestGetStatesLogsTheOversized: get_states names a state over the cap in
// the log, with its entity id, once per entity.
func TestGetStatesLogsTheOversized(t *testing.T) {
	url := hostile(t, func(ctx context.Context, ws *websocket.Conn) {
		send(ctx, ws, `{"type":"auth_required"}`)
		if _, _, err := ws.Read(ctx); err != nil {
			return
		}
		send(ctx, ws, `{"type":"auth_ok","ha_version":"2026.10.3"}`)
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
			if cmd.Type == "get_states" {
				send(ctx, ws, `{"id":`+itoa(cmd.ID)+`,"type":"result","success":true,"result":[`+bigState("sensor.big", ha.MaxStateBytes)+`,`+bigState("sensor.small", 10)+`]}`)
			}
		}
	})
	var logs syncBuffer
	c, r, _ := start(t, ha.Options{URL: url, Token: "t", MinBackoff: time.Hour, Logger: slog.New(slog.NewTextHandler(&logs, nil))})
	r.wait(t, "connected")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for range 2 {
		states, err := c.GetStates(ctx)
		if err != nil || len(states) != 2 || states[0].Attributes != nil || states[1].Attributes == nil {
			t.Fatalf("GetStates: %v, %d states", err, len(states))
		}
	}
	if n := strings.Count(logs.String(), "ha.state_oversized"); n != 1 || !strings.Contains(logs.String(), "entity_id=sensor.big") {
		t.Fatalf("%d log lines:\n%s", n, logs.String())
	}
}

// asked runs a scripted Home Assistant whose answer to typ is result,
// written as Home Assistant writes it, and a client on it with a read
// limit.
func asked(t *testing.T, typ, result string, limit int64) (*ha.Client, *recorder) {
	t.Helper()
	url := scripted(t, nil, func(_ context.Context, out func(string), id int64, got string, _ []byte) {
		res := "null"
		if got == typ {
			res = result
		}
		out(`{"id":` + itoa(id) + `,"type":"result","success":true,"result":` + res + `}`)
	})
	c, r, _ := start(t, ha.Options{URL: url, Token: "t", ReadLimit: limit, MinBackoff: time.Hour, Logger: slog.New(slog.DiscardHandler)})
	r.wait(t, "connected")
	return c, r
}

// TestLargeStateLeavesTheOthers: a state whose attributes are larger than
// the read limit costs its own attributes; the other states of the message
// arrive whole and the connection stays.
func TestLargeStateLeavesTheOthers(t *testing.T) {
	c, _ := asked(t, "get_states", `[`+bigState("sensor.a", 10)+`,`+bigState("sensor.big", 1<<20)+`,`+bigState("sensor.z", 10)+`]`, 256<<10)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for range 2 {
		states, err := c.GetStates(ctx)
		if err != nil || len(states) != 3 {
			t.Fatalf("GetStates: %v, %d states", err, len(states))
		}
		for _, st := range states {
			big := st.EntityID == "sensor.big"
			if st.State != "on" || st.LastUpdated != "2026-11-24T10:00:01Z" || (st.Attributes == nil) != big || (st.Oversized > 1<<20) != big {
				t.Fatalf("%s: state %q, updated %q, %d attributes, oversized %d", st.EntityID, st.State, st.LastUpdated, len(st.Attributes), st.Oversized)
			}
		}
	}
	if !c.Connected() {
		t.Fatal("the connection ended")
	}
}

// TestManyLargeStatesLeaveTheOrdinary: states that are together over the
// read limit, each under MaxStateBytes, give way as the message fills up;
// an ordinary state after them keeps its attributes.
func TestManyLargeStatesLeaveTheOrdinary(t *testing.T) {
	const limit = 32 << 20
	var b strings.Builder
	b.WriteString("[")
	for i := range 300 {
		b.WriteString(bigState("sensor.big_"+itoa(int64(i)), 200<<10) + ",")
	}
	b.WriteString(bigState("sensor.last", 2<<10) + "]")
	c, _ := asked(t, "get_states", b.String(), limit)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	states, err := c.GetStates(ctx)
	if err != nil || len(states) != 301 {
		t.Fatalf("GetStates: %v, %d states", err, len(states))
	}
	whole := 0
	for _, st := range states {
		if st.Oversized == 0 {
			whole++
		}
	}
	if last := states[300]; last.Attributes["friendly_name"] != "Big" || whole < 10 || whole > limit/(200<<10) {
		t.Fatalf("the ordinary state %+v, %d whole states", last.Oversized, whole)
	}
}

// TestReadLimitFailsTheCommand: a result that stays over the read limit —
// a registry list, whose entries are never cut — fails its command with an
// error that says so; the connection and its other commands stay.
func TestReadLimitFailsTheCommand(t *testing.T) {
	c, _ := asked(t, "config/area_registry/list", `[{"area_id":"a","name":"`+strings.Repeat("x", 8192)+`"}]`, 4096)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := c.ListAreas(ctx); !errors.Is(err, ha.ErrReadLimit) || !strings.Contains(err.Error(), "4096") {
		t.Fatalf("ListAreas over the read limit: %v", err)
	}
	if err := c.Call(ctx, map[string]any{"type": "x"}, nil); err != nil || !c.Connected() {
		t.Fatalf("a command after it: %v", err)
	}
}

// TestReadLimitEndsTheConnection: an event over the read limit is lost, so
// the connection ends with an error that says so, and everything is read
// again after the reconnection.
func TestReadLimitEndsTheConnection(t *testing.T) {
	url := scripted(t, nil, func(_ context.Context, out func(string), id int64, typ string, _ []byte) {
		out(`{"id":` + itoa(id) + `,"type":"result","success":true,"result":null}`)
		if typ == "subscribe_events" {
			out(`{"type":"event","event":{"event_type":"x","data":"` + strings.Repeat("x", 8192) + `"},"id":` + itoa(id) + `}`)
		}
	})
	_, r, _ := start(t, ha.Options{URL: url, Token: "t", ReadLimit: 4096, MinBackoff: time.Hour, Events: []string{"x"}, Logger: slog.New(slog.DiscardHandler)})
	r.wait(t, "disconnected")
	r.mu.Lock()
	defer r.mu.Unlock()
	if !errors.Is(r.errs[0], ha.ErrReadLimit) {
		t.Fatalf("the connection ended with %v", r.errs[0])
	}
}

// TestStatesInParts: a get_states too large for the proxy in between ends
// the connection once; from then on the states are read in parts, as
// get_states has them.
func TestStatesInParts(t *testing.T) {
	srv := hatest.New(t)
	for i := range 250 {
		srv.SetState("sensor.s_"+itoa(int64(i)), "1", map[string]any{"blob": strings.Repeat("x", 1000)})
	}
	c, r, _ := start(t, ha.Options{URL: srv.URL(), Token: hatest.Token, MinBackoff: time.Millisecond, MaxBackoff: 10 * time.Millisecond, Logger: slog.New(slog.DiscardHandler)})
	r.wait(t, "connected")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	want, err := c.GetStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Below 200 entities' states, so the first part is halved once too.
	srv.LimitMessages(150_000)
	for drops := 0; ; drops++ {
		got, err := c.GetStates(ctx)
		if errors.Is(err, ha.ErrReadLimit) && drops < 3 {
			r.wait(t, "disconnected")
			r.wait(t, "connected")
			continue
		}
		if err != nil {
			t.Fatalf("after %d connections: %v", drops, err)
		}
		for _, l := range [][]ha.State{want, got} {
			slices.SortFunc(l, func(a, b ha.State) int { return strings.Compare(a.EntityID, b.EntityID) })
		}
		if len(got) != len(want) {
			t.Fatalf("%d states, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i].EntityID != want[i].EntityID || got[i].State != want[i].State || !reflect.DeepEqual(got[i].Attributes, want[i].Attributes) {
				t.Fatalf("got %+v\nwant %+v", got[i], want[i])
			}
		}
		return
	}
}
