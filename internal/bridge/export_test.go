// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/device"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
)

// SetCameraEvictIdle sets the idle time after which go-fabric's kit may
// evict a camera's session at its bounds (camera.Options.EvictIdle).
func SetCameraEvictIdle(o *Options, d time.Duration) { o.cameraEvictIdle = d }

// HeldStates is how many states the bridge holds beside its last snapshot.
func HeldStates(b *Bridge) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.states)
}

// SetConfirm sets the wait before Home Assistant's state is carried onto
// a device again after a command that succeeded.
func SetConfirm(o *Options, d time.Duration) { o.confirm = d }

// SetExposedEvery sets how often the exposure list is read beside the syncs.
func SetExposedEvery(o *Options, d time.Duration) { o.exposedEvery = d }

// SetRecheck sets how often a Home Assistant that is not ready is read again.
func SetRecheck(o *Options, d time.Duration) { o.recheck = d }

// Serving reports whether the last sync serves entity id on an endpoint; a
// queued command runs only for such an entity.
func Serving(b *Bridge, id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.serving[id]
	return ok
}

// RunCommand runs one command of the entity served under its id now, as
// its queue does.
func RunCommand(ctx context.Context, b *Bridge, c model.Command) {
	b.mu.Lock()
	reg := b.serving[c.Entity.Key()]
	b.mu.Unlock()
	b.command(ctx, queuedCommand{c: c, reg: reg, at: time.Now()})
}

// MaxWaiting is how many commands of an entity wait.
const MaxWaiting = maxWaiting

// Forgets are the entity ids whose Forget the next sync makes.
func Forgets(b *Bridge) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Sorted(maps.Keys(b.forget))
}

// Plans are the plan of entity id's group and the plan that serves its
// endpoint (group.live), read on the worker; nil when the bridge has no
// group of id.
func Plans(b *Bridge, id string) (own, live *hamapping.Plan) {
	type pair struct{ own, live *hamapping.Plan }
	ch := make(chan pair, 1)
	b.enqueue(func(context.Context) {
		if g := b.owner[id]; g != nil {
			ch <- pair{g.plan, g.live(id).plan}
			return
		}
		ch <- pair{}
	})
	p := <-ch
	return p.own, p.live
}

// PlanCloses counts the plans the bridge closes until the test ends.
func PlanCloses(t *testing.T) func(*hamapping.Plan) int {
	t.Helper()
	var mu sync.Mutex
	n := map[*hamapping.Plan]int{}
	saved := closePlan
	closePlan = func(p *hamapping.Plan) {
		mu.Lock()
		n[p]++
		mu.Unlock()
		saved(p)
	}
	t.Cleanup(func() { closePlan = saved })
	return func(p *hamapping.Plan) int {
		mu.Lock()
		defer mu.Unlock()
		return n[p]
	}
}

// AfterBuild hands each plan the bridge builds, with Build's result, to
// fn, whose result the bridge takes instead, until the test ends. Set it
// before the bridge runs.
func AfterBuild(t *testing.T, fn func(ctx context.Context, p *hamapping.Plan, devs []*device.Device, err error) ([]*device.Device, error)) {
	t.Helper()
	saved := buildPlan
	buildPlan = func(p *hamapping.Plan, ctx context.Context) ([]*device.Device, error) {
		devs, err := saved(p, ctx)
		return fn(ctx, p, devs, err)
	}
	t.Cleanup(func() { buildPlan = saved })
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// Device is the device that serves entity id.
func Device(ctx context.Context, b *Bridge, id string) *device.Device {
	out := make(chan *device.Device, 1)
	b.work <- func(context.Context) {
		if g := b.owner[id]; g != nil {
			out <- g.plan.DeviceFor(id)
			return
		}
		out <- nil
	}
	select {
	case d := <-out:
		return d
	case <-ctx.Done():
		return nil
	}
}

// Records is a log handler that keeps its records.
type Records = records

// Named are the records with message msg.
func (r *records) Named(msg string) []slog.Record { return r.named(msg) }
