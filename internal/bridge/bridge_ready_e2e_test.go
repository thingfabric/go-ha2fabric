// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// endpoints is how many endpoints the node serves.
func (e *env) endpoints() int { return len(e.dev.Node().Aggregator().Endpoints()) }

// waiting waits until the bridge found Home Assistant not ready, for code.
func (e *env) waiting(code string) {
	e.t.Helper()
	e.eventually("the bridge waits: "+code, func() bool { w := e.br.View().Waiting; return w != nil && w.Code == code })
}

// numbers are the endpoint numbers by entity id.
func (e *env) numbers() map[string]datatype.EndpointNumber {
	out := map[string]datatype.EndpointNumber{}
	vs := e.br.Plan()
	for i := range vs {
		if vs[i].Endpoint != 0 {
			out[vs[i].EntityID] = vs[i].Endpoint
		}
	}
	return out
}

// TestStartingHomeAssistantKeepsTheDevices: Home Assistant restarts and the
// daemon is connected again while it starts, when almost no entity has a
// state. No device leaves, none is reachable before Home Assistant runs —
// not by a state it writes on the way either — and RUNNING ends the wait by
// itself.
func TestStartingHomeAssistantKeepsTheDevices(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	e.commission()
	before, light := e.endpoints(), e.mustEndpoint("light.kitchen")
	numbers := e.numbers()
	e.ha.Down()
	e.eventually("unreachable", func() bool { return !e.reachable(light) })
	e.ha.Starting()
	e.ha.Up()
	e.waiting(bridge.WaitStarting)
	if n := e.endpoints(); n != before {
		t.Fatalf("%d of %d endpoints left while Home Assistant starts", before-n, before)
	}
	if v := e.br.View(); v.SyncFailure != nil || e.br.Status().SyncError != "" {
		t.Errorf("the wait counts as a failed sync: %+v", v.SyncFailure)
	}
	// One integration is set up: its state makes no device reachable yet.
	e.ha.SetState("light.kitchen", "on", map[string]any{"friendly_name": "Kitchen", "supported_color_modes": []any{"onoff"}})
	e.ha.SetCoreState("STARTING")
	time.Sleep(200 * time.Millisecond)
	if e.reachable(light) {
		t.Error("a device is reachable before Home Assistant runs")
	}
	e.ha.FinishStart()
	e.eventually("reachable once Home Assistant runs", func() bool { return e.reachable(light) })
	if v := e.br.View(); v.Waiting != nil {
		t.Errorf("still waiting: %+v", v.Waiting)
	}
	after := e.numbers()
	for id, n := range numbers {
		if after[id] != n {
			t.Errorf("%s: endpoint %d, then %d", id, n, after[id])
		}
	}
}

// TestMissedReadyEventIsRechecked: the wait for a starting Home Assistant
// ends without its core_config_updated as well.
func TestMissedReadyEventIsRechecked(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) { bridge.SetRecheck(&s.Options, 50*time.Millisecond) })
	e.ha.Down()
	e.ha.RecoveryMode()
	e.ha.Up()
	e.waiting(bridge.WaitRecovery)
	e.ha.Repaired() // fires nothing
	e.eventually("the wait is over", func() bool { return e.br.View().Waiting == nil && e.br.Status().HAConnected })
}

// TestRecoveryModeKeepsTheDevices: Home Assistant in recovery mode says
// RUNNING and shows empty registries; every device stays, unreachable, and is
// back under its number after the repair.
func TestRecoveryModeKeepsTheDevices(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	e.commission()
	before, light := e.endpoints(), e.mustEndpoint("light.kitchen")
	e.ha.Down()
	e.eventually("unreachable", func() bool { return !e.reachable(light) })
	e.ha.RecoveryMode()
	e.ha.Up()
	e.waiting(bridge.WaitRecovery)
	if n := e.endpoints(); n != before {
		t.Fatalf("%d of %d endpoints left in recovery mode", before-n, before)
	}
	if e.reachable(light) {
		t.Error("a device is reachable in recovery mode")
	}
	e.ha.Down()
	e.ha.Repaired()
	e.ha.Up()
	e.eventually("reachable after the repair", func() bool { return e.reachable(light) })
	if again := e.mustEndpoint("light.kitchen"); again != light || e.endpoints() != before {
		t.Fatalf("light on %d, then %d; %d endpoints, then %d", light, again, before, e.endpoints())
	}
}

// TestFirstStateAfterTheSync: an entity whose first state comes after the
// sync that read its registry entry gets its device with that state.
func TestFirstStateAfterTheSync(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	before := e.mustEndpoint("light.kitchen")
	st := e.ha.State("light.kitchen")
	e.ha.RemoveState("light.kitchen")
	e.eventually("gone", func() bool { _, ok := e.endpoint("light.kitchen"); return !ok })
	e.ha.SetState("light.kitchen", "on", st["attributes"].(map[string]any))
	e.eventually("back with its state", func() bool { _, ok := e.endpoint("light.kitchen"); return ok })
	if again := e.mustEndpoint("light.kitchen"); again != before {
		t.Fatalf("endpoint %d, then %d", before, again)
	}
}

// midRead runs a function once, between the states and the registries of a
// read.
type midRead struct {
	bridge.Upstream
	mid atomic.Pointer[func()]
}

func (m *midRead) GetStates(ctx context.Context) ([]ha.State, error) {
	s, err := m.Upstream.GetStates(ctx)
	if f := m.mid.Swap(nil); f != nil {
		(*f)()
	}
	return s, err
}

// TestRenameDuringARead: an entity renamed between the states and the
// registry of one read keeps its device.
func TestRenameDuringARead(t *testing.T) {
	m := &midRead{}
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) {
		s.Debounce = time.Minute // no sync but the one asked for
		s.wrap = func(up bridge.Upstream) bridge.Upstream { m.Upstream = up; return m }
	})
	before, light := e.endpoints(), e.mustEndpoint("light.kitchen")
	f := func() { e.ha.RenameEntity("light.kitchen", "light.cooking") }
	m.mid.Store(&f)
	if err := e.br.Resync(e.ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.endpoints(); n != before {
		t.Fatalf("%d endpoints, then %d", before, n)
	}
	if again := e.mustEndpoint("light.cooking"); again != light {
		t.Fatalf("endpoint %d, then %d", light, again)
	}
}

// logs is a log handler that keeps the records of the bridge's events.
type logs struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (*logs) Enabled(context.Context, slog.Level) bool { return true }
func (l *logs) WithAttrs([]slog.Attr) slog.Handler     { return l }
func (l *logs) WithGroup(string) slog.Handler          { return l }
func (l *logs) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, r)
	return nil
}

// levels are the levels msg was logged at, in order.
func (l *logs) levels(msg string) []slog.Level {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []slog.Level
	for i := range l.recs {
		if l.recs[i].Message == msg {
			out = append(out, l.recs[i].Level)
		}
	}
	return out
}

// TestFirstSyncWaitsForHomeAssistant: a node whose daemon starts beside Home
// Assistant is not started (Primed) before Home Assistant runs, however often
// the bridge looks; the log says why once, and no sync counts as failed.
func TestFirstSyncWaitsForHomeAssistant(t *testing.T) {
	l := &logs{}
	srv := hatest.New(t)
	srv.Starting()
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: logger()})
	dev := site.AddNode(siteNode(&config.Config{Passcode: 20202021, Discriminator: 3840, VendorID: 0xFFF1, ProductID: 0x8001, Label: "go-ha2fabric"}))
	cl := ha.New(ha.Options{URL: srv.URL(), Token: hatest.Token, Logger: logger(), Events: bridge.Events(), MinBackoff: 20 * time.Millisecond})
	counted := &countedConfig{Upstream: cl}
	primed := make(chan struct{})
	opts := bridge.Options{
		Input: func() plan.Input { return plan.Input{Rule: expose.Rule{Assist: true}} }, Debounce: 5 * time.Millisecond, Logger: slog.New(l),
		Primed: func(context.Context) time.Duration { close(primed); return 0 },
	}
	bridge.SetRecheck(&opts, 20*time.Millisecond)
	br := bridge.New(dev.Node(), counted, opts)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{}, 2)
	go func() { _ = br.Run(ctx); done <- struct{}{} }()
	go func() { _ = cl.Run(ctx, br); done <- struct{}{} }()
	t.Cleanup(func() { stop(); <-done; <-done })
	deadline := time.After(20 * time.Second)
	for counted.n.Load() < 5 {
		select {
		case <-primed:
			t.Fatal("the node starts before Home Assistant runs")
		case <-deadline:
			t.Fatalf("%d reads", counted.n.Load())
		case <-time.After(5 * time.Millisecond):
		}
	}
	if w := br.View().Waiting; w == nil || w.Code != bridge.WaitStarting || !strings.Contains(w.Message, "NOT_RUNNING") || w.Since.IsZero() {
		t.Errorf("waiting %+v", w)
	}
	srv.FinishStart()
	select {
	case <-primed:
	case <-deadline:
		t.Fatal("never primed")
	}
	if n := len(l.levels("bridge.waiting")); n < 1 || n > 2 { // NOT_RUNNING, and STARTING when a sync saw it
		t.Errorf("%d bridge.waiting lines", n)
	}
	if n := len(l.levels("bridge.sync_failed")); n != 0 {
		t.Errorf("%d failed syncs", n)
	}
}

type countedConfig struct {
	bridge.Upstream
	n atomic.Int32
}

func (c *countedConfig) GetConfig(ctx context.Context) (ha.Config, error) {
	c.n.Add(1)
	return c.Upstream.GetConfig(ctx)
}

// withoutState is an upstream whose get_states never has the entity id.
type withoutState struct {
	bridge.Upstream
	id    string
	reads atomic.Int32
}

func (w *withoutState) GetStates(ctx context.Context) ([]ha.State, error) {
	w.reads.Add(1)
	s, err := w.Upstream.GetStates(ctx)
	return slices.DeleteFunc(s, func(st ha.State) bool { return st.EntityID == w.id }), err
}

// TestStateNoSyncFinds: an exposed entity whose state never is in a snapshot
// asks for one sync, not for one at each of its states.
func TestStateNoSyncFinds(t *testing.T) {
	up := &withoutState{id: "light.kitchen"}
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) {
		s.Debounce, s.Retry = time.Millisecond, time.Hour
		s.wrap = func(u bridge.Upstream) bridge.Upstream { up.Upstream = u; return up }
	})
	before := up.reads.Load()
	for i := range 20 {
		e.ha.SetState("light.kitchen", []string{"on", "off"}[i%2], map[string]any{"friendly_name": "Kitchen"})
		time.Sleep(10 * time.Millisecond)
	}
	if n := up.reads.Load() - before; n != 1 {
		t.Fatalf("20 states made %d syncs, want 1", n)
	}
}

// TestUnchangedSyncIsQuiet: a sync that changes nothing after one that
// succeeded is logged at Debug; one that changes an endpoint at Info.
func TestUnchangedSyncIsQuiet(t *testing.T) {
	l := &logs{}
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) { s.Logger = slog.New(l) })
	resync := func() slog.Level {
		t.Helper()
		if err := e.br.Resync(e.ctx); err != nil {
			t.Fatal(err)
		}
		ls := l.levels("bridge.synced")
		return ls[len(ls)-1]
	}
	// The bridge is ready a moment before it says so in the log.
	e.eventually("the first sync's line", func() bool { return len(l.levels("bridge.synced")) > 0 })
	if first := l.levels("bridge.synced"); first[0] != slog.LevelInfo {
		t.Errorf("the first sync at %v", first[0])
	}
	if got := resync(); got != slog.LevelDebug {
		t.Errorf("an unchanged sync at %v", got)
	}
	n := len(l.levels("bridge.synced"))
	e.ha.RemoveEntity("light.kitchen")
	e.eventually("the removal", func() bool { _, ok := e.endpoint("light.kitchen"); return !ok && len(l.levels("bridge.synced")) > n })
	if got := l.levels("bridge.synced")[n]; got != slog.LevelInfo {
		t.Errorf("a sync that removes an endpoint at %v", got)
	}
}

// TestUnreadAttributeReplacesNothing: a changed attribute no row reads
// leaves the device's endpoints as they are.
func TestUnreadAttributeReplacesNothing(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) { s.Debounce = time.Millisecond })
	before, n := e.served(e.key("light.kitchen")), e.br.Status().LastSync
	attrs := e.ha.State("light.kitchen")["attributes"].(map[string]any)
	attrs["supported_features"] = 4 // light/const.py at 2026.12.2: EFFECT
	e.ha.SetState("light.kitchen", "on", attrs)
	e.eventually("the state", func() bool { return e.ha.State("light.kitchen")["state"] == "on" })
	if err := e.br.Resync(e.ctx); err != nil {
		t.Fatal(err)
	}
	if after := e.served(e.key("light.kitchen")); after != before || !e.br.Status().LastSync.After(n) {
		t.Fatal("the endpoint was replaced")
	}
}

// key is the stable key of entity id, an entity of the fixtures on a device.
func (e *env) key(id string) string {
	e.t.Helper()
	for _, ep := range e.dev.Node().Aggregator().Endpoints() {
		if k := ep.Spec().StableKey.String(); strings.HasSuffix(k, "/"+e.regID(id)) {
			return k
		}
	}
	e.t.Fatalf("%s is not served", id)
	return ""
}
