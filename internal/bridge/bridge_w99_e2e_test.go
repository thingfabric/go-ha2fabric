// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridge_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	descdef "thingfabric.dev/go-fabric/cluster/spec/descriptor"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// w99Run is one start's bridge and its worker, as cmd/ha2fabric's
// prepare and install make them.
type w99Run struct {
	br     *bridge.Bridge
	cancel context.CancelFunc
	done   chan struct{}
}

// TestRestartPrimesPartsListWithTheBridgedEndpoints is #99 on a
// fabrictest site (brief W99 T2): a controller holds a sustained
// subscription to the Aggregator's PartsList, the node restarts silently,
// and the report the re-established subscription primes with names every
// bridged endpoint from before — when the node starts after its bridge's
// first sync, as cmd/ha2fabric orders it (go-fabric's cookbook "Embed in a
// daemon", §4 at commit c07b56ac2). The topology's Prepare runs after
// node.New and before Start on every start (fabrictest/device.go:65-71 at
// v0.46.0), so it mirrors the daemon's steps up to its Primed; the helpers mirror go-fabric's
// TestRestartPrimesPartsListFromTheTreeBuiltBeforeStart
// (fabrictest/restart_parts_list_test.go:45 at v0.46.0), with public API
// only. It asserts what the controller is told, not who re-established
// the subscription.
func TestRestartPrimesPartsListWithTheBridgedEndpoints(t *testing.T) {
	t.Run("first sync before Start", func(t *testing.T) {
		before, priming := w99Restart(t, true)
		for _, ep := range before {
			if !slices.Contains(priming, ep) {
				t.Fatalf("the re-established priming PartsList %v misses endpoint %d, served before the restart (%v)", priming, ep, before)
			}
		}
	})
	// A characterisation of da64bf2's order: the bridge joins the
	// connection only after Start, so the priming misses its endpoints.
	t.Run("bridge joins after Start", func(t *testing.T) {
		before, priming := w99Restart(t, false)
		for _, ep := range before {
			if slices.Contains(priming, ep) {
				t.Fatalf("the re-established priming PartsList %v names endpoint %d, which the bridge adds only after Start", priming, ep)
			}
		}
	})
}

// w99Restart serves the fixtures, commissions, subscribes to the
// Aggregator's PartsList, restarts the node silently and returns the
// PartsList before the restart and the re-established priming one. wait
// is the daemon's order (the bridge on the connection, Start once its
// first batch called Primed); without it the bridge joins after Start, as
// before.
func w99Restart(t *testing.T, wait bool) (before, priming []datatype.EndpointNumber) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	srv := hatest.New(t)
	cl := ha.New(ha.Options{
		URL: srv.URL(), Token: hatest.Token, Logger: logger(),
		Events:     []string{ha.EventStateChanged, ha.EventEntityRegistryUpdated, ha.EventDeviceRegistryUpdated, ha.EventLabelRegistryUpdated},
		MinBackoff: 20 * time.Millisecond, MaxBackoff: 100 * time.Millisecond,
	})
	fan := &ha.Fanout{}
	in := func() plan.Input { return plan.Input{Rule: expose.Rule{Assist: true}} }
	opts := bridge.Options{Input: in, Debounce: 20 * time.Millisecond, Logger: logger(), Snapshots: fan.Snapshots(cl)}
	rctx, stop := context.WithCancel(ctx)
	clDone := make(chan struct{})
	go func() {
		defer close(clDone)
		_ = cl.Run(rctx, fan)
	}()
	var cur *w99Run
	end := func() {
		if cur != nil {
			fan.Remove(cur.br)
			cur.cancel()
			<-cur.done
			cur = nil
		}
	}
	t.Cleanup(func() {
		end()
		stop()
		<-clDone
	})
	// prepare is the daemon's steps up to Start: the bridge on the
	// unstarted node, its worker, the fan-out, the wait for Primed — where
	// the daemon calls Start, which fabrictest calls after Prepare here.
	prepare := func(n *node.Node) {
		end()
		primed := make(chan struct{})
		o := opts
		o.Primed = func(context.Context) { close(primed) }
		br := bridge.New(n, cl, o)
		bctx, bcancel := context.WithCancel(rctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = br.Run(bctx)
		}()
		cur = &w99Run{br: br, cancel: bcancel, done: done}
		if !wait {
			return
		}
		fan.Add(br)
		select {
		case <-primed:
		case <-ctx.Done():
			t.Error("no Primed before Start")
		}
	}
	join := func() {
		if wait {
			return
		}
		fan.Add(cur.br)
		select {
		case <-cur.br.Synced():
		case <-ctx.Done():
			t.Fatal("no first sync after Start")
		}
	}

	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: logger()})
	daemon := siteNode(&config.Config{
		Passcode: 20202021, Discriminator: 3840, VendorID: 0xFFF1, ProductID: 0x8000, Label: "go-ha2fabric",
	})
	// Configure takes the daemon's identity and commissioning values, as
	// the camera env does (bridge_e2e_test.go); Site.AddNode passes an
	// empty Topology, so Prepare needs AddDevice (fabrictest/device.go:
	// 150-153 at v0.46.0).
	dev := site.AddDevice(fabrictest.Topology{
		Configure: func(cfg *node.Config) {
			cfg.Commissioning.Passcode, cfg.Commissioning.Discriminator = daemon.Commissioning.Passcode, daemon.Commissioning.Discriminator
			cfg.ProductDescription, cfg.BasicInformation = daemon.ProductDescription, daemon.BasicInformation
		},
		Prepare: prepare,
	})
	join()
	ctrl := site.AddController(fabrictest.ControllerOptions{})
	pair, err := ctrl.Commission(ctx, dev, fabrictest.CommissionOptions{})
	if err != nil {
		t.Fatalf("commission: %v", err)
	}
	topo := dev.Node().Bridge().Topology()
	if topo == nil || topo.Aggregator() == nil {
		t.Fatal("the node serves no Aggregator")
	}
	agg := topo.Aggregator().ID
	reports := make(chan *client.Report, 64)
	sub, err := fabrictest.Subscribe(ctx, pair, client.SubscribeRequest{
		Attributes:       []client.AttributePath{client.AttributeAt(agg, descdef.ClusterID, descdef.AttrPartsList)},
		MinIntervalFloor: client.Interval(time.Second), MaxIntervalCeiling: client.Interval(time.Minute),
		Updated: func(_ context.Context, r *client.Report) error { reports <- r; return nil },
		Sustain: &client.SustainOptions{},
	})
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	t.Cleanup(sub.Close)
	before = w99NextPartsList(ctx, t, site, reports, agg)
	if len(before) == 0 {
		t.Fatal("the node serves no bridged endpoint before the restart")
	}
	w99WaitPersistedSubscription(ctx, t, site, dev)
	for len(reports) > 0 {
		<-reports
	}
	// The silent restart (go-fabric fabrictest/silent_restart_test.go:27-38
	// at v0.46.0, unchanged at c07b56ac2): every datagram the device sends while it stops is
	// lost, as on a power cut; Start runs Prepare again.
	addr := dev.Addr().String()
	site.Net().Filter(func(d fabrictest.Datagram) bool { return d.From.String() != addr })
	if err := dev.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	site.Net().Filter(nil)
	if err := dev.Start(ctx); err != nil {
		t.Fatal(err)
	}
	priming = w99NextPartsList(ctx, t, site, reports, agg)
	join()
	return before, priming
}

// w99WaitPersistedSubscription waits until the device stored the
// subscription for re-establishment (go-fabric fabrictest/
// silent_restart_test.go:213-227 at v0.46.0).
func w99WaitPersistedSubscription(ctx context.Context, t *testing.T, site *fabrictest.Site, dev *fabrictest.Device) {
	t.Helper()
	if err := site.Eventually(ctx, "the device to persist the subscription", func() bool {
		persisted := false
		_ = dev.Act(func(n *node.Node) error {
			rows, err := n.Store().LoadServerSubscriptions(ctx)
			persisted = err == nil && len(rows) > 0
			return nil
		})
		return persisted
	}); err != nil {
		t.Fatal(err)
	}
}

// w99NextPartsList waits for the next report that carries the
// Aggregator's PartsList and returns it.
func w99NextPartsList(ctx context.Context, t *testing.T, site *fabrictest.Site, reports chan *client.Report, agg datatype.EndpointNumber) []datatype.EndpointNumber {
	t.Helper()
	var parts []datatype.EndpointNumber
	if err := site.Eventually(ctx, "a PartsList report", func() bool {
		for {
			select {
			case r := <-reports:
				v, ok := r.Value(agg, descdef.ClusterID, descdef.AttrPartsList)
				if !ok {
					continue
				}
				parts = parts[:0]
				for _, c := range v.Children {
					parts = append(parts, datatype.EndpointNumber(c.El.Uint))
				}
				return true
			default:
				return false
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	return parts
}
