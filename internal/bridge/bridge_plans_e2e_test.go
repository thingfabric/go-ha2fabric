// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"context"
	"errors"
	"testing"
	"time"

	switchdef "thingfabric.dev/go-fabric/cluster/spec/switchcluster"
	wcdef "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"

	hamapping "sukramj.dev/go-hamapping"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// TestCommandFunctionsSetBeforeBuild: a plan's command functions are set
// before Build, so a command a built device takes before the node serves
// it comes to the bridge, which refuses it with FAILURE; without an OnChange
// the plan would answer INVALID_COMMAND.
func TestCommandFunctionsSetBeforeBuild(t *testing.T) {
	const id = "cover.living_blind"
	errs := make(chan error, 1)
	bridge.AfterBuild(t, func(ctx context.Context, p *hamapping.Plan, devs []*device.Device, err error) ([]*device.Device, error) {
		if d := p.DeviceFor(id); err == nil && d != nil {
			_, e := d.Server(wcdef.ClusterID).MatterInvoke(ctx, wcdef.CmdStopMotion, nil)
			select {
			case errs <- e:
			default:
			}
		}
		return devs, err
	})
	newEnv(t, expose.Rule{Assist: true})
	select {
	case err := <-errs:
		var refused contract.StatusError
		if !errors.As(err, &refused) || refused.Status != contract.StatusFailure {
			t.Fatalf("StopMotion on the built %s: %v, want the bridge's FAILURE", id, err)
		}
	default:
		t.Fatalf("%s never built", id)
	}
}

// TestFailedBuildClosesItsPlan: a plan whose Build failed is closed by the
// sync that built it, and the group keeps no plan.
func TestFailedBuildClosesItsPlan(t *testing.T) {
	const id = "cover.living_blind"
	closes := bridge.PlanCloses(t)
	failed := make(chan *hamapping.Plan, 1)
	bridge.AfterBuild(t, func(_ context.Context, p *hamapping.Plan, devs []*device.Device, err error) ([]*device.Device, error) {
		if err == nil && p.DeviceFor(id) != nil {
			select {
			case failed <- p:
			default:
			}
			return nil, errors.New("refused for the test")
		}
		return devs, err
	})
	e := newEnv(t, expose.Rule{Assist: true})
	var p *hamapping.Plan
	select {
	case p = <-failed:
	default:
		t.Fatalf("%s never built", id)
	}
	if n := closes(p); n != 1 {
		t.Fatalf("the failed plan closed %d times", n)
	}
	if own, live := bridge.Plans(e.br, id); own != nil || live != nil {
		t.Fatalf("the group keeps a plan: own %p, live %p", own, live)
	}
	if _, ok := e.endpoint(id); ok {
		t.Fatalf("%s has an endpoint", id)
	}
}

// TestReplacedGroupClosesItsPlan: a re-sync that replaces a group's
// endpoints closes the plan before, so the replaced device's handled
// command is refused and reaches no one.
func TestReplacedGroupClosesItsPlan(t *testing.T) {
	const id = "cover.living_blind"
	closes := bridge.PlanCloses(t)
	e := newEnv(t, expose.Rule{Assist: true})
	p0, _ := bridge.Plans(e.br, id)
	d0 := p0.DeviceFor(id)
	if d0 == nil {
		t.Fatalf("%s not built", id)
	}
	st := e.ha.State(id)
	attrs, _ := st["attributes"].(map[string]any)
	attrs["supported_features"] = 11 // OPEN|CLOSE|STOP: no SET_POSITION, a new signature
	e.ha.SetState(id, "open", attrs)
	if err := e.br.Resync(e.ctx); err != nil {
		t.Fatal(err)
	}
	p1, live := bridge.Plans(e.br, id)
	if p1 == nil || p1 == p0 || live != p1 {
		t.Fatalf("not replaced: own %p, live %p, before %p", p1, live, p0)
	}
	if n := closes(p0); n != 1 {
		t.Fatalf("the replaced plan closed %d times", n)
	}
	if n := closes(p1); n != 0 {
		t.Fatalf("the serving plan closed %d times", n)
	}
	mark := len(e.ha.Calls())
	if _, err := d0.Server(wcdef.ClusterID).MatterInvoke(e.ctx, wcdef.CmdStopMotion, nil); err == nil {
		t.Fatal("the replaced device's StopMotion answered success")
	}
	if calls := e.callsOn(mark, id); len(calls) != 0 {
		t.Fatalf("the replaced device's StopMotion reached Home Assistant: %v", calls)
	}
}

// TestOutageReplaysNoPress: Home Assistant's outage reaches each served
// entity through its plan as the unavailable state, which forgets an event
// entity's baseline: a timestamp that moved during the outage is the
// baseline after the reconnect, not a press.
func TestOutageReplaysNoPress(t *testing.T) {
	const id = "event.hall_remote"
	e := newEnv(t, expose.Rule{Assist: true})
	e.commission()
	remote := e.mustEndpoint(id)
	presses := make(chan struct{}, 16)
	// Urgent, so a press is reported at once and not with the next
	// attribute report.
	press := client.EventAt(remote, switchdef.ClusterID, switchdef.EventInitialPress)
	press.IsUrgent = true
	sub, err := fabrictest.Subscribe(e.ctx, e.pair, client.SubscribeRequest{
		Events: []client.EventPath{press},
		Updated: func(_ context.Context, r *client.Report) error {
			for _, ev := range r.Events {
				if ev.Path.Endpoint == remote && ev.Path.Event == switchdef.EventInitialPress {
					presses <- struct{}{}
				}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	e.ha.Down()
	e.eventually("the remote is unreachable while Home Assistant is gone", func() bool { return !e.reachable(remote) })
	e.ha.SetState(id, "2026-10-31T12:00:00.000+00:00", nil)
	since := time.Now()
	e.ha.Up()
	e.eventually("a sync after the reconnect", func() bool {
		s := e.br.Status()
		return s.HAConnected && s.LastSync.After(since)
	})
	e.eventually("the remote is reachable again", func() bool { return e.reachable(remote) })
	select {
	case <-presses:
		t.Fatal("the timestamp moved during the outage replayed a press")
	case <-time.After(3 * time.Second): // past the subscription's 1 s floor
	}
	// The baseline is the new timestamp: the next one is a press.
	e.ha.SetState(id, "2026-10-31T12:05:00.000+00:00", nil)
	select {
	case <-presses:
	case <-time.After(20 * time.Second):
		t.Fatal("no press after the reconnect")
	}
}

// TestRestoreDuringOutageKeepsUnreachable: a controller's command during
// Home Assistant's outage is refused; its restore
// applies the unavailable state, not the one held from before the outage,
// so the device stays unreachable.
func TestRestoreDuringOutageKeepsUnreachable(t *testing.T) {
	const id = "cover.living_blind"
	e := newEnv(t, expose.Rule{Assist: true})
	e.commission()
	ep := e.mustEndpoint(id)
	e.ha.Down()
	e.eventually("the cover is unreachable while Home Assistant is gone", func() bool { return !e.reachable(ep) })
	errs := e.br.Status().CommandErrs
	e.coverRefused(ep, wcdef.StopMotionRequest{})
	e.eventually("the command is counted", func() bool { return e.br.Status().CommandErrs > errs })
	// The command loop queues the restore right after it counts the
	// failure; a read on the worker after a pause runs behind it.
	time.Sleep(100 * time.Millisecond)
	bridge.Plans(e.br, id)
	if e.reachable(ep) {
		t.Fatal("the failed command's restore made the cover reachable during the outage")
	}
	e.ha.Up()
	e.eventually("the cover is reachable again", func() bool { return e.reachable(ep) })
}

// connectedUp answers Connected true throughout: the worker that runs a
// Disconnected's sync finds the connection back, as after a reconnect
// within the client's backoff, and its read succeeds: it waits for the
// connection.
type connectedUp struct{ bridge.Upstream }

func (connectedUp) Connected() bool { return true }

func (u connectedUp) GetConfig(ctx context.Context) (ha.Config, error) {
	for !u.Upstream.Connected() {
		select {
		case <-ctx.Done():
			return ha.Config{}, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
	return u.Upstream.GetConfig(ctx)
}

// TestQuickReconnectReplaysNoPress: an outage whose sync never saw Home
// Assistant away (unreachable did not run) is forgotten by the next sync
// that reads it: a timestamp moved during the outage is the baseline, not
// a press.
func TestQuickReconnectReplaysNoPress(t *testing.T) {
	const id = "event.hall_remote"
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) {
		s.wrap = func(up bridge.Upstream) bridge.Upstream { return connectedUp{up} }
	})
	e.commission()
	remote := e.mustEndpoint(id)
	presses := make(chan struct{}, 16)
	press := client.EventAt(remote, switchdef.ClusterID, switchdef.EventInitialPress)
	press.IsUrgent = true
	sub, err := fabrictest.Subscribe(e.ctx, e.pair, client.SubscribeRequest{
		Events: []client.EventPath{press},
		Updated: func(_ context.Context, r *client.Report) error {
			for _, ev := range r.Events {
				if ev.Path.Endpoint == remote && ev.Path.Event == switchdef.EventInitialPress {
					presses <- struct{}{}
				}
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	e.ha.Down()
	e.eventually("the bridge saw the disconnect", func() bool { return !e.br.Status().HAConnected })
	if !e.reachable(remote) {
		t.Fatal("precondition: unreachable ran")
	}
	e.ha.SetState(id, "2026-10-31T12:00:00.000+00:00", nil)
	since := time.Now()
	e.ha.Up()
	e.eventually("a sync after the reconnect", func() bool {
		s := e.br.Status()
		return s.HAConnected && s.LastSync.After(since)
	})
	select {
	case <-presses:
		t.Fatal("the timestamp moved during the outage replayed a press")
	case <-time.After(3 * time.Second): // past the subscription's 1 s floor
	}
}
