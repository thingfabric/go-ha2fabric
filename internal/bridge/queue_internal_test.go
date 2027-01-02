// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors. Portions derived from Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0.

package bridge

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-ha2fabric/internal/adapt"

	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
	"thingfabric.dev/go-ha2fabric/internal/surface"
)

// fakeUp is an upstream whose connection the test sets and whose every
// read fails; a sync that reaches Home Assistant counts one read.
type fakeUp struct {
	connected atomic.Bool
	reads     atomic.Int32
	call      func(ha.ServiceCall) error
	calls     chan ha.ServiceCall
	// ctxs, when set, takes each call_service's context as the call saw
	// it: its value under requestKey and its Err.
	ctxs chan seenCtx
}

// seenCtx is a call_service's context at the call.
type seenCtx struct {
	value any
	err   error
}

var errFakeRead = errors.New("fake: no snapshot")

func (f *fakeUp) ListEntities(context.Context) ([]ha.EntityEntry, error) { return nil, errFakeRead }
func (f *fakeUp) ListDevices(context.Context) ([]ha.DeviceEntry, error)  { return nil, errFakeRead }
func (f *fakeUp) ListAreas(context.Context) ([]ha.Area, error)           { return nil, errFakeRead }
func (f *fakeUp) ListLabels(context.Context) ([]ha.Label, error)         { return nil, errFakeRead }

// GetStates is a snapshot's first read that fails, so it is the one counted.
func (f *fakeUp) GetStates(context.Context) ([]ha.State, error) {
	f.reads.Add(1)
	return nil, errFakeRead
}

func (f *fakeUp) GetConfig(context.Context) (ha.Config, error) { return ha.Config{}, nil }

func (f *fakeUp) ListExposed(context.Context) (ha.Exposed, error) { return ha.Exposed{}, errFakeRead }

func (f *fakeUp) Connected() bool { return f.connected.Load() }

func (f *fakeUp) CallService(ctx context.Context, sc ha.ServiceCall) error {
	if f.ctxs != nil {
		f.ctxs <- seenCtx{value: ctx.Value(requestKey{}), err: ctx.Err()}
	}
	if f.calls != nil {
		f.calls <- sc
	}
	if f.call != nil {
		return f.call(sc)
	}
	return nil
}

// floodBridge is a bridge on up whose worker is not running, with one
// served device for light.a and a queue the test fills.
func floodBridge(t *testing.T, up *fakeUp) (*Bridge, *device.Device) {
	t.Helper()
	b := New(nil, up, Options{Debounce: 5 * time.Millisecond, Logger: slog.New(slog.DiscardHandler), Input: func() plan.Input { return plan.Input{} }})
	b.connected.Store(up.Connected())
	plug, err := device.NewOnOffPlugInUnit(context.Background(), device.Options{Surface: surface.Policies(), StableKey: device.StringKey("ha:dev/a"), Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	// known without an owner: draining a state_changed arms nothing.
	b.known["light.a"] = true
	hp, _, err := hamapping.Map(surface.Policies(), adapt.OwnDevice("light.a", "a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	b.groups["dev"] = &group{Group: &plan.Group{Key: "dev"}, plan: hp, devices: []*device.Device{plug.Device}, keys: []device.SourceKey{device.StringKey("ha:dev/a")}}
	return b, plug.Device
}

// flood fills the worker's queue past its capacity with state_changed
// events of light.a.
func flood(b *Bridge) {
	ev := ha.Event{EventType: ha.EventStateChanged, Data: []byte(`{"entity_id":"light.a","new_state":{"entity_id":"light.a","state":"on"}}`)}
	for range cap(b.work) + 76 {
		b.Event(ev)
	}
}

// run starts the worker and stops it at the test's end.
func run(t *testing.T, b *Bridge) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = b.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestQueueFullResyncIsOwed: the overflow promises a re-sync; its debounce
// fires while the queue is still full, and the sync runs all the same once
// the worker has drained the queue.
func TestQueueFullResyncIsOwed(t *testing.T) {
	up := &fakeUp{}
	up.connected.Store(true)
	b, _ := floodBridge(t, up)
	flood(b)
	time.Sleep(50 * time.Millisecond) // the debounce fires on a full queue
	run(t, b)
	waitFor(t, "the queue drained", func() bool { return len(b.work) == 0 })
	waitFor(t, "a sync after the overflow", func() bool { return up.reads.Load() > 0 })
}

// TestOwedAfterDrain: the overflow's failed send and its mark are two
// steps, so the worker can drain the queue between them and wait with a
// sync owed. Built here by marking the sync owed while the worker waits on
// an empty queue: the sync still runs.
func TestOwedAfterDrain(t *testing.T) {
	up := &fakeUp{}
	up.connected.Store(true)
	b, _ := floodBridge(t, up)
	run(t, b)
	waitFor(t, "the worker waiting", func() bool { return len(b.work) == 0 })
	b.owe()
	waitFor(t, "the owed sync", func() bool { return up.reads.Load() > 0 })
}

// TestQueueFullDisconnected: a Disconnected while the queue is full still
// leaves every endpoint unreachable.
func TestQueueFullDisconnected(t *testing.T) {
	up := &fakeUp{}
	up.connected.Store(true)
	b, d := floodBridge(t, up)
	flood(b)
	up.connected.Store(false)
	b.Disconnected(errors.New("dropped"))
	run(t, b)
	waitFor(t, "the endpoint unreachable", func() bool { return !d.Reachable() })
}

// TestQueueFullRemoveIsForgotten: an entity removed from the registry
// while the queue is full is still forgotten at the next sync, not only
// removed.
func TestQueueFullRemoveIsForgotten(t *testing.T) {
	up := &fakeUp{}
	up.connected.Store(true)
	b, _ := floodBridge(t, up)
	b.last = &ha.Snapshot{Entities: []ha.EntityEntry{{ID: "reg-a", EntityID: "light.a"}}}
	flood(b)
	b.Event(ha.Event{EventType: ha.EventEntityRegistryUpdated, Data: []byte(`{"action":"remove","entity_id":"light.a"}`)})
	run(t, b)
	waitFor(t, "the queue drained", func() bool { return len(b.work) == 0 })
	b.mu.Lock()
	k := b.forget["light.a"]
	b.mu.Unlock()
	if k == nil || k.String() != "ha-entity:light.a/reg-a" {
		t.Fatalf("forget %v", k)
	}
}

// rangeBridge is a bridge whose climate.a is in heat_cool with the range
// 18 to 24, on an upstream that refuses a low above the high, as Home
// Assistant does (climate/services.py:115-132 at 2026.12.2).
func rangeBridge(t *testing.T) (*Bridge, *fakeUp) {
	t.Helper()
	up := &fakeUp{calls: make(chan ha.ServiceCall, 16)}
	up.connected.Store(true)
	up.call = func(sc ha.ServiceCall) error {
		lo, okL := sc.Data["target_temp_low"].(float64)
		hi, okH := sc.Data["target_temp_high"].(float64)
		if okL && okH && lo > hi {
			return errors.New("low_temp_higher_than_high_temp")
		}
		return nil
	}
	b := New(nil, up, Options{Logger: slog.New(slog.DiscardHandler), Input: func() plan.Input { return plan.Input{} }})
	b.states["climate.a"] = &ha.State{EntityID: "climate.a", State: "heat_cool", Attributes: map[string]any{"target_temp_low": 18.0, "target_temp_high": 24.0}}
	b.serving = map[string]string{"climate.a": ""}
	// served: the bridge keeps a served entity's states only.
	b.owner["climate.a"] = &group{Group: &plan.Group{Key: "a"}}
	return b, up
}

func rangeCmd(method, payload string) model.Command {
	st := &ha.State{EntityID: "climate.a", State: "heat_cool", Attributes: map[string]any{}}
	e := adapt.Entity(adapt.Input{EntityID: "climate.a", State: st, Device: adapt.OwnDevice("climate.a", "a"), TemperatureUnit: "°C"})
	return model.Command{Entity: e, Method: method, Payload: []byte(payload)}
}

// rangeCalls runs the commands in order and returns the calls made.
func rangeCalls(t *testing.T, b *Bridge, up *fakeUp, cmds ...model.Command) []ha.ServiceCall {
	t.Helper()
	var out []ha.ServiceCall
	for i := range cmds {
		c := &cmds[i]
		RunCommand(t.Context(), b, *c)
		select {
		case sc := <-up.calls:
			out = append(out, sc)
		default:
			t.Fatalf("no call for %s %s", c.Method, c.Payload)
		}
	}
	return out
}

func bounds(sc ha.ServiceCall) [2]any {
	return [2]any{sc.Data["target_temp_low"], sc.Data["target_temp_high"]}
}

// TestRangeCommandIsOneCall: each range command go-hamapping hands out is
// one set_temperature with the pair it carries, whatever Home Assistant's
// state shows: the bridge completes no bound of its own.
func TestRangeCommandIsOneCall(t *testing.T) {
	b, up := rangeBridge(t)
	calls := rangeCalls(t, b, up,
		rangeCmd(hamapping.MethodTemperatureRange, `{"target_temp_low":25,"target_temp_high":28}`),
		rangeCmd(hamapping.MethodTemperatureRange, `{"target_temp_low":20,"target_temp_high":26}`))
	if got := [][2]any{bounds(calls[0]), bounds(calls[1])}; got[0] != [2]any{25.0, 28.0} || got[1] != [2]any{20.0, 26.0} {
		t.Fatalf("calls %v", got)
	}
	if s := b.Status(); s.CommandErrs != 0 {
		t.Fatalf("status %+v", s)
	}
}

// TestStateChangedOversizedLogged: a state_changed whose new state was
// over ha.MaxStateBytes is logged ha.state_oversized as the client logs
// get_states', at Warn the first time for the entity and at Debug after.
func TestStateChangedOversizedLogged(t *testing.T) {
	b, _ := rangeBridge(t)
	rec := &records{}
	b.log = slog.New(rec)
	big := func() ha.StateChanged {
		return ha.StateChanged{EntityID: "climate.a", NewState: &ha.State{EntityID: "climate.a", State: "heat", Oversized: 300 << 10}}
	}
	b.stateChanged(t.Context(), big())
	b.stateChanged(t.Context(), big())
	recs := rec.named("ha.state_oversized")
	if len(recs) != 2 || recs[0].Level != slog.LevelWarn || recs[1].Level != slog.LevelDebug {
		t.Fatalf("ha.state_oversized lines %v", recs)
	}
}

// TestQueuedStatesAreBounded: the state_changed events waiting for the
// worker hold a bounded number of bytes, however large each one is; what did
// not fit is owed as a sync, and the held bytes are free once the queue is
// drained.
func TestQueuedStatesAreBounded(t *testing.T) {
	up := &fakeUp{}
	up.connected.Store(true)
	b, _ := floodBridge(t, up)
	blob := strings.Repeat("x", ha.MaxStateBytes)
	ev := ha.Event{EventType: ha.EventStateChanged, Data: []byte(`{"entity_id":"light.a","old_state":{"attributes":{"b":"` + blob + `"}},"new_state":{"entity_id":"light.a","state":"on","attributes":{"b":"` + blob + `"}}}`)}
	for range 200 {
		b.Event(ev)
	}
	if n := len(b.work); n == 0 || n*ha.MaxStateBytes > maxHeld {
		t.Fatalf("%d events of %d bytes wait", n, ha.MaxStateBytes)
	}
	if !b.owed.Load() {
		t.Fatal("the dropped events owe no sync")
	}
	run(t, b)
	waitFor(t, "a sync after the overflow", func() bool { return up.reads.Load() > 0 })
	if n := b.held.Load(); n != 0 {
		t.Fatalf("%d bytes held by an empty queue", n)
	}
}

// TestResyncEndsWithTheBridge: a Resync that waits for the bridge's worker
// returns when the bridge ends, and one that comes later returns at once.
func TestResyncEndsWithTheBridge(t *testing.T) {
	up := &fakeUp{}
	up.connected.Store(true)
	b, _ := floodBridge(t, up)
	held, free := make(chan struct{}), make(chan struct{})
	b.enqueue(func(context.Context) { close(held); <-free })
	ctx, stop := context.WithCancel(t.Context())
	ran := make(chan struct{})
	go func() { _ = b.Run(ctx); close(ran) }()
	<-held
	errs := make(chan error, 1)
	go func() { errs <- b.Resync(t.Context()) }()
	waitFor(t, "the sync queued", func() bool { return len(b.work) == 1 })
	stop()
	close(free)
	<-ran
	got := func() error {
		select {
		case err := <-errs:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("Resync waits for a bridge that has ended")
			return nil
		}
	}
	// The worker may have taken the sync before it saw the end.
	if err := got(); err == nil {
		t.Fatal("no error")
	}
	go func() { errs <- b.Resync(t.Context()) }()
	if err := got(); !errors.Is(err, errEnded) {
		t.Fatalf("after the end: %v", err)
	}
}

// TestShortOutageLeavesNothingStale: the connection dropped and came back
// before the worker ran, and the read then fails: the endpoints still show
// the states from before the outage, so they are unreachable.
func TestShortOutageLeavesNothingStale(t *testing.T) {
	up := &fakeUp{}
	up.connected.Store(true)
	b, d := floodBridge(t, up)
	b.Disconnected(errors.New("dropped"))
	b.Connected("")
	run(t, b)
	waitFor(t, "the endpoint unreachable", func() bool { return !d.Reachable() })
}
