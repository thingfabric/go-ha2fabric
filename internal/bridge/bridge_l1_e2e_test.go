// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridge_test

import (
	"context"
	"errors"
	"testing"

	wcdef "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/device"

	hamapping "sukramj.dev/go-hamapping"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
)

// TestCommandFunctionsSetBeforeBuild (HM-P0-pre-69): a plan's command
// functions are set before Build, so a command a built device takes
// before the node serves it is handed on, not refused for want of an
// OnChange.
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
		if err != nil {
			t.Fatalf("StopMotion on the built %s: %v", id, err)
		}
	default:
		t.Fatalf("%s never built", id)
	}
}

// TestFailedBuildClosesItsPlan (HM-P2-consumer-105): a plan whose Build
// failed is closed by the sync that built it, and the group keeps no
// plan.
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

// TestReplacedGroupClosesItsPlan (HM-P2-consumer-105): a re-sync that
// replaces a group's endpoints closes the plan before, so the replaced
// device's handled command is refused and reaches no one.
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
