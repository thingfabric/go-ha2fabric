// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// slowUp is an upstream whose calls to an entity last as long as slow says.
type slowUp struct {
	*fakeUp
	slow map[string]time.Duration

	mu   sync.Mutex
	made []string
}

func (s *slowUp) CallService(ctx context.Context, sc ha.ServiceCall) error {
	s.mu.Lock()
	s.made = append(s.made, sc.String())
	s.mu.Unlock()
	select {
	case <-time.After(s.slow[sc.EntityID]):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *slowUp) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.made)
}

// commandBridge is a bridge without a node, connected and read, that serves
// ids under the registry ids "reg:<id>", with its commands running.
func commandBridge(t *testing.T, slow map[string]time.Duration, ids ...string) (*Bridge, *slowUp, map[string]*ha.EntityEntry) {
	t.Helper()
	b, up, regs := idleCommandBridge(slow, ids...)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { b.commandLoop(ctx); close(done) }()
	t.Cleanup(func() { stop(); <-done })
	synctest.Wait() // commands run from now on
	return b, up, regs
}

// idleCommandBridge is commandBridge whose commands do not run yet.
func idleCommandBridge(slow map[string]time.Duration, ids ...string) (*Bridge, *slowUp, map[string]*ha.EntityEntry) {
	up := &slowUp{fakeUp: &fakeUp{}, slow: slow}
	up.connected.Store(true)
	b := New(nil, up, Options{Input: func() plan.Input { return plan.Input{} }, Logger: discard()})
	regs := map[string]*ha.EntityEntry{}
	b.serving = map[string]string{}
	for _, id := range ids {
		regs[id] = &ha.EntityEntry{ID: "reg:" + id, EntityID: id}
		b.serving[id] = "reg:" + id
		b.states[id] = &ha.State{EntityID: id, State: "x", Attributes: map[string]any{}}
		b.owner[id] = &group{Group: &plan.Group{Key: id}}
	}
	return b, up, regs
}

// press is the command of a domain's payload key, or its method.
func press(id, key string) model.Command {
	e := adapt.Entity(adapt.Input{EntityID: id, State: &ha.State{EntityID: id, State: "x", Attributes: map[string]any{}}, Device: adapt.OwnDevice(id, id)})
	if m, ok := map[string]string{"turn_on": hamapping.MethodTurnOn, "open": hamapping.MethodOpenValve, "close": hamapping.MethodCloseValve}[key]; ok {
		return model.Command{Entity: e, Method: m, Payload: []byte("X")}
	}
	// The defaults of Home Assistant's MQTT platforms (go-ha-catalog
	// data/mqtt.json), which adapt reads for the same key.
	p := map[string]string{
		"payload_on": "ON", "payload_off": "OFF", "payload_lock": "LOCK", "payload_unlock": "UNLOCK",
		"payload_open": "OPEN", "payload_close": "CLOSE", "payload_stop": "STOP",
	}[key]
	return model.Command{Entity: e, Payload: []byte(p)}
}

func results(b *Bridge, id string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, 0, len(b.outcomes[id]))
	for _, o := range b.outcomes[id] {
		out = append(out, o.service+" "+o.result)
	}
	return out
}

// TestSlowEntityHoldsUpNoOther: while a script's service hangs, a command to
// another entity goes out at once, and the script's own next command waits.
func TestSlowEntityHoldsUpNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, up, regs := commandBridge(t, map[string]time.Duration{"script.slow": 5 * time.Second}, "script.slow", "lock.front")
		send := b.onCommand(regs)
		send(t.Context(), press("script.slow", "turn_on"))
		send(t.Context(), press("script.slow", "turn_on"))
		synctest.Wait()
		send(t.Context(), press("lock.front", "payload_lock"))
		synctest.Wait()
		if got := up.sent(); !slices.Equal(got, []string{"script.turn_on script.slow", "lock.lock lock.front"}) {
			t.Fatalf("sent %q", got)
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if got := up.sent(); len(got) != 3 {
			t.Fatalf("the script's second command: %q", got)
		}
	})
}

// TestLateCommandIsNotSent: a command that waited longer than its kind may
// is not sent, is recorded as expired, and the device gets Home Assistant's
// state again; what locks or shuts off is sent however late.
func TestLateCommandIsNotSent(t *testing.T) {
	for _, c := range []struct {
		id, first, late string
		wait            time.Duration
		sent            bool
	}{
		{"lock.front", "payload_lock", "payload_unlock", accessAge - time.Second, true},
		{"lock.front", "payload_lock", "payload_unlock", accessAge + time.Second, false},
		{"lock.front", "payload_unlock", "payload_lock", accessAge + time.Second, true},
		{"cover.garage", "payload_close", "payload_open", accessAge + time.Second, false},
		{"cover.garage", "payload_open", "payload_close", accessAge + time.Second, false},
		{"cover.garage", "payload_open", "payload_stop", accessAge + time.Second, true},
		{"valve.main", "close", "open", accessAge + time.Second, false},
		{"valve.main", "open", "close", accessAge + time.Second, true},
		{"script.night", "turn_on", "turn_on", accessAge + time.Second, false},
		{"switch.pump", "payload_off", "payload_on", accessAge + time.Second, true},
	} {
		t.Run(c.id+" "+c.late+" after "+c.wait.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, up, regs := commandBridge(t, map[string]time.Duration{c.id: c.wait}, c.id)
				send := b.onCommand(regs)
				send(t.Context(), press(c.id, c.first))
				send(t.Context(), press(c.id, c.late))
				time.Sleep(c.wait + time.Millisecond)
				synctest.Wait()
				if got := up.sent(); (len(got) == 2) != c.sent {
					t.Fatalf("sent %q", got)
				}
				if c.sent {
					return
				}
				if r := results(b, c.id); len(r) != 2 || r[1][len(r[1])-7:] != resultExpired {
					t.Fatalf("outcomes %q", r)
				}
				if len(b.work) == 0 {
					t.Fatal("the device keeps the controller's value")
				}
			})
		})
	}
}

// TestValueExpires: a value waits for the calls before it at most commandAge;
// with a silent service the third thing set comes too late.
func TestValueExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "light.dimmer"
		b, up, regs := commandBridge(t, map[string]time.Duration{id: time.Hour}, id)
		send := b.onCommand(regs)
		for _, p := range []string{`{"state":"ON","brightness":9}`, `{"state":"ON","color_temp":3000}`, `{"state":"OFF"}`} {
			send(t.Context(), method(id, "", p))
			synctest.Wait()
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if got := up.sent(); len(got) != 2 {
			t.Fatalf("sent %q", got)
		}
		if got, want := results(b, id), []string{"light.turn_on " + resultFailed, "light.turn_on " + resultFailed, "light.turn_off " + resultExpired}; !slices.Equal(got, want) {
			t.Fatalf("outcomes %q, want %q", got, want)
		}
	})
}

// TestCallCarriesItsLatestTime: the call goes to the client with the time
// it may be sent until, counted from the controller's request.
func TestCallCarriesItsLatestTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, up, regs := commandBridge(t, nil, "lock.front")
		up.calls = make(chan ha.ServiceCall, 2)
		b.up = up.fakeUp
		at := time.Now()
		b.command(t.Context(), queuedCommand{c: press("lock.front", "payload_unlock"), reg: registryID(regs, "lock.front"), at: at.Add(-time.Second)})
		b.command(t.Context(), queuedCommand{c: press("lock.front", "payload_lock"), reg: registryID(regs, "lock.front"), at: at.Add(-time.Hour)})
		if sc := <-up.calls; !sc.NotAfter.Equal(at.Add(accessAge - time.Second)) {
			t.Fatalf("unlock not after %v, the request at %v", sc.NotAfter, at.Add(-time.Second))
		}
		if sc := <-up.calls; !sc.NotAfter.IsZero() {
			t.Fatalf("lock not after %v", sc.NotAfter)
		}
	})
}

// TestCommandGoesToItsEntity: a command waits while its entity id goes to
// another entity: it is not sent, neither once a sync serves the new entity
// under the id nor before that sync, from the registry's event on.
func TestCommandGoesToItsEntity(t *testing.T) {
	const id = "lock.front"
	run := func(t *testing.T, change func(b *Bridge)) []string {
		t.Helper()
		var sent []string
		synctest.Test(t, func(t *testing.T) {
			b, up, regs := commandBridge(t, map[string]time.Duration{id: time.Second}, id)
			send := b.onCommand(regs)
			send(t.Context(), press(id, "payload_lock"))
			send(t.Context(), press(id, "payload_unlock"))
			synctest.Wait()
			change(b)
			time.Sleep(3 * time.Second)
			synctest.Wait()
			sent = up.sent()
			b.mu.Lock()
			if b.timer != nil {
				b.timer.Stop()
			}
			b.mu.Unlock()
		})
		return sent
	}
	event := func(data string) func(*Bridge) {
		return func(b *Bridge) {
			b.Event(ha.Event{EventType: ha.EventEntityRegistryUpdated, Data: []byte(data)})
		}
	}
	for name, c := range map[string]struct {
		change func(*Bridge)
		sent   int
	}{
		"nothing changed": {func(*Bridge) {}, 2},
		"another entity served": {func(b *Bridge) {
			b.mu.Lock()
			b.serving[id] = "reg:other"
			b.mu.Unlock()
		}, 1},
		"renamed away":     {event(`{"action":"update","entity_id":"lock.old","old_entity_id":"lock.front"}`), 1},
		"given by rename":  {event(`{"action":"update","entity_id":"lock.front","old_entity_id":"lock.back"}`), 1},
		"removed":          {event(`{"action":"remove","entity_id":"lock.front"}`), 1},
		"created":          {event(`{"action":"create","entity_id":"lock.front"}`), 1},
		"changed in place": {event(`{"action":"update","entity_id":"lock.front","changes":{"icon":null}}`), 2},
		"another renamed":  {event(`{"action":"update","entity_id":"lock.a","old_entity_id":"lock.b"}`), 2},
	} {
		t.Run(name, func(t *testing.T) {
			if got := run(t, c.change); len(got) != c.sent {
				t.Fatalf("sent %q, want %d", got, c.sent)
			}
		})
	}
}

// TestCommandWaitsForTheReadAfterAnOutage: after a reconnection no command
// reaches Home Assistant until it was read again: what is exposed may have
// changed meanwhile. The controller is told, as it is while there is no
// connection, and a command that waited since before the outage is not sent.
func TestCommandWaitsForTheReadAfterAnOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, up, regs := commandBridge(t, nil, "lock.front")
		b.connected.Store(true)
		b.Disconnected(errors.New("dropped"))
		send := b.onCommand(regs)
		if err := send(t.Context(), press("lock.front", "payload_unlock")); err == nil {
			t.Error("the command was taken before Home Assistant was read")
		}
		up.connected.Store(false)
		if err := send(t.Context(), press("lock.front", "payload_unlock")); err == nil {
			t.Error("the command was taken without a connection")
		}
		up.connected.Store(true)
		synctest.Wait()
		if got, r := up.sent(), results(b, "lock.front"); len(got) != 0 || !slices.Equal(r, []string{" " + resultUnread, " " + resultAway}) {
			t.Fatalf("sent %q, outcomes %q", got, r)
		}
		b.mu.Lock()
		b.servedGone = b.gone // the sync read Home Assistant
		b.mu.Unlock()
		b.outage.Store(false)
		send(t.Context(), press("lock.front", "payload_unlock"))
		synctest.Wait()
		if got := up.sent(); len(got) != 1 {
			t.Fatalf("after the read: sent %q", got)
		}
	})
}
