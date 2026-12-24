// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"context"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// TestPrimedHoldsTheWorker (#101): Primed runs on the worker, after the
// first sync's batch, and holds it — a registry event that arrives while
// Primed runs starts no second sync, and so no batch, until Primed
// returned. The daemon starts the node inside Primed, so no batch runs
// beside its Start.
func TestPrimedHoldsTheWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	srv := hatest.New(t)
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: logger()})
	dev := site.AddNode(siteNode(&config.Config{
		Passcode: 20202021, Discriminator: 3840, VendorID: 0xFFF1, ProductID: 0x8001, Label: "go-ha2fabric",
	}))
	cl := ha.New(ha.Options{
		URL: srv.URL(), Token: hatest.Token, Logger: logger(),
		Events:     []string{ha.EventStateChanged, ha.EventEntityRegistryUpdated, ha.EventDeviceRegistryUpdated, ha.EventLabelRegistryUpdated},
		MinBackoff: 20 * time.Millisecond, MaxBackoff: 100 * time.Millisecond,
	})
	entered := make(chan struct{})
	release := make(chan struct{})
	calls := 0
	br := bridge.New(dev.Node(), cl, bridge.Options{
		Input: func() plan.Input { return plan.Input{Rule: expose.Rule{Assist: true}} }, Debounce: 20 * time.Millisecond, Logger: logger(),
		Primed: func(context.Context) {
			calls++
			close(entered)
			<-release
		},
	})
	fan := &ha.Fanout{}
	rctx, stop := context.WithCancel(ctx)
	done := make(chan struct{}, 2)
	t.Cleanup(func() {
		stop()
		for range 2 {
			<-done
		}
	})
	go func() { _ = br.Run(rctx); done <- struct{}{} }()
	fan.Add(br)
	go func() { _ = cl.Run(rctx, fan); done <- struct{}{} }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("Primed was never called")
	}
	first := br.Status().LastSync
	if first.IsZero() {
		t.Fatal("Primed before the first sync finished")
	}
	srv.UpdateEntity("light.kitchen", map[string]any{"name": "Kitchen ceiling"})
	// Many debounces: the event's sync would have run by now.
	time.Sleep(time.Second)
	if got := br.Status().LastSync; !got.Equal(first) {
		t.Fatalf("a sync ran while Primed held the worker (last sync %v, the first %v)", got, first)
	}
	close(release)
	deadline := time.Now().Add(30 * time.Second)
	for br.Status().LastSync.Equal(first) {
		if time.Now().After(deadline) {
			t.Fatal("the event's sync never ran after Primed returned")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if calls != 1 {
		t.Fatalf("Primed called %d times, want once", calls)
	}
}
