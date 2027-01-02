// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	bridgedbidef "thingfabric.dev/go-fabric/cluster/spec/bridgeddevicebasicinformation"

	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
	"thingfabric.dev/go-ha2fabric/internal/plan"
	"thingfabric.dev/go-ha2fabric/internal/surface"
)

// scriptID is one of the fixtures' entities without a device, scriptReg its
// registry entry id and renamedID another entity id for it; oldKey and newKey
// are its stable keys by a version up to 0.22.0 and by this one.
const (
	scriptID  = "script.markise_einfahren"
	scriptReg = "reg-script-markise-einfahren"
	sceneReg  = "reg-scene-abend"
	renamedID = "script.sonnensegel"
	oldKey    = "ha-entity:" + scriptID + "/" + scriptReg
	newKey    = "ha-entity:" + scriptReg + "/" + scriptReg
	// The UniqueIDs go-fabric derives from the two keys.
	oldUniqueID = "ec65292659c2e66f024ed19226c23e34"
	newUniqueID = "e9c5f2b7a08efa0f8ff2a1e9fc4db938"
)

// daemon is a daemon that can stop and start on one store: a fabrictest
// device whose every start makes a new bridge and waits for its first sync
// before the node starts, as cmd/ha2fabric does, and a fake Home Assistant
// that goes on meanwhile.
type daemon struct {
	t    *testing.T
	ctx  context.Context
	ha   *hatest.Server
	cl   *ha.Client
	fan  *ha.Fanout
	dev  *fabrictest.Device
	pair *fabrictest.Pair
	br   *bridge.Bridge
	stop func()
	// bare starts the node without a bridge.
	bare bool
}

// newDaemon starts a daemon; seed, when set, is what an earlier version left
// in the store.
func newDaemon(t *testing.T, seed func(*node.Node)) *daemon {
	t.Helper()
	return newDaemonWith(t, func(*daemon) func(*node.Node) { return seed })
}

// newDaemonWith is newDaemon with the seed made once Home Assistant is there.
func newDaemonWith(t *testing.T, seed func(*daemon) func(*node.Node)) *daemon {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	d := &daemon{t: t, ctx: ctx, ha: hatest.New(t), fan: &ha.Fanout{}}
	old := seed(d)
	d.bare = old != nil
	d.cl = ha.New(ha.Options{
		URL: d.ha.URL(), Token: hatest.Token, Logger: logger(), Events: bridge.Events(),
		MinBackoff: 20 * time.Millisecond, MaxBackoff: 100 * time.Millisecond,
	})
	rctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = d.cl.Run(rctx, d.fan) }()
	t.Cleanup(func() {
		d.endBridge()
		stop()
		<-done
	})
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: logger()})
	values := siteNode(&config.Config{Passcode: 20202021, Discriminator: 3840, VendorID: 0xFFF1, ProductID: 0x8000, Label: "go-ha2fabric"})
	d.dev = site.AddDevice(fabrictest.Topology{
		Configure: func(cfg *node.Config) {
			cfg.Commissioning.Passcode, cfg.Commissioning.Discriminator = values.Commissioning.Passcode, values.Commissioning.Discriminator
			cfg.ProductDescription, cfg.BasicInformation = values.ProductDescription, values.BasicInformation
		},
		Prepare: d.prepare,
	})
	if old != nil {
		old(d.dev.Node())
		d.bare = false
		d.restart(func() {})
	}
	pair, err := site.AddController(fabrictest.ControllerOptions{}).Commission(ctx, d.dev, fabrictest.CommissionOptions{})
	if err != nil {
		t.Fatalf("commission: %v", err)
	}
	d.pair = pair
	return d
}

func (d *daemon) prepare(n *node.Node) {
	if d.bare {
		return
	}
	br := bridge.New(n, d.cl, bridge.Options{
		Input:    func() plan.Input { return plan.Input{Rule: expose.Rule{Assist: true}} },
		Debounce: 20 * time.Millisecond, Logger: logger(), Snapshots: d.fan.Snapshots(d.cl),
	})
	bctx, cancel := context.WithCancel(d.ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = br.Run(bctx) }()
	d.fan.Add(br)
	d.br = br
	d.stop = func() { d.fan.Remove(br); cancel(); <-done }
	select {
	case <-br.Synced():
	case <-d.ctx.Done():
		d.t.Error("no first sync before the start")
	}
}

func (d *daemon) endBridge() {
	if d.stop != nil {
		d.stop()
		d.stop = nil
	}
}

// restart stops the daemon, runs away, and starts it again on its store.
func (d *daemon) restart(away func()) {
	d.t.Helper()
	d.endBridge()
	if err := d.dev.Stop(d.ctx); err != nil {
		d.t.Fatal(err)
	}
	away()
	if err := d.dev.Start(d.ctx); err != nil {
		d.t.Fatal(err)
	}
}

// bridged is what a controller sees of one entity: its endpoint number and
// its UniqueID.
type bridged struct {
	number   datatype.EndpointNumber
	uniqueID string
}

// bridged reads the endpoint of entity id, whose registry entry is reg, over
// the controller, once the bridge knows it by that id and serves it.
func (d *daemon) bridged(id, reg string) bridged {
	d.t.Helper()
	var out bridged
	deadline := time.Now().Add(20 * time.Second)
	for {
		known := slices.ContainsFunc(d.br.Plan(), func(v plan.Verdict) bool { return v.EntityID == id && v.Exposed })
		if key := d.served(reg); known && key != "" {
			if n, ok := d.dev.EndpointOf(key); ok {
				out.number = n
				break
			}
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("%s is never served", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
	values, err := fabrictest.ReadCluster(d.ctx, d.pair, out.number, bridgedbidef.ClusterID)
	if err != nil {
		d.t.Fatalf("read BridgedDeviceBasicInformation of %s on %d: %v", id, out.number, err)
	}
	st, _ := bridgedbidef.StateFrom(values)
	if st.UniqueId == "" {
		d.t.Fatalf("%s on %d states no UniqueID", id, out.number)
	}
	out.uniqueID = st.UniqueId
	return out
}

// retained are the stored keys no endpoint serves.
func (d *daemon) retained() []string {
	d.t.Helper()
	rs, err := d.dev.Node().Aggregator().Retained(d.ctx)
	if err != nil {
		d.t.Fatal(err)
	}
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Key.String())
	}
	return out
}

// storedBy022 seeds a store as a version up to 0.22.0 leaves it, which keys
// an entity without a device by the entity id it had: one number for each of
// keys, in their order.
func storedBy022(t *testing.T, keys ...string) func(*node.Node) {
	t.Helper()
	return func(n *node.Node) {
		for _, k := range keys {
			dev, err := device.NewOnOffPlugInUnit(t.Context(), device.Options{Surface: surface.Policies(), StableKey: device.StringKey(k), Name: "old"})
			if err != nil {
				t.Fatal(err)
			}
			if err := n.Aggregator().Add(t.Context(), dev); err != nil {
				t.Fatal(err)
			}
			if err := n.Aggregator().Remove(t.Context(), device.StringKey(k)); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func (d *daemon) same(what, id, reg string, want bridged) {
	d.t.Helper()
	if got := d.bridged(id, reg); got != want {
		d.t.Fatalf("%s: %+v, then %+v", what, want, got)
	}
}

// TestRenamedEntityWithoutDeviceKeepsItsEndpoint: an entity that belongs to
// no Home Assistant device keeps its endpoint number and its UniqueID when
// its entity id changes, while the daemon runs and while it is stopped.
func TestRenamedEntityWithoutDeviceKeepsItsEndpoint(t *testing.T) {
	d := newDaemon(t, nil)
	first := d.bridged(scriptID, scriptReg)
	if first.uniqueID != newUniqueID {
		t.Errorf("UniqueID %s is not its registry entry id's, %s", first.uniqueID, newUniqueID)
	}
	d.ha.RenameEntity(scriptID, renamedID)
	d.same("renamed while running", renamedID, scriptReg, first)
	d.restart(func() {})
	d.same("restarted", renamedID, scriptReg, first)
	d.restart(func() { d.ha.RenameEntity(renamedID, "script.awning") })
	d.same("renamed while stopped", "script.awning", scriptReg, first)
	if r := d.retained(); len(r) != 0 {
		t.Errorf("stored keys nothing serves: %q", r)
	}
}

// TestEntityWithoutDeviceKeepsTheKeyOfAnOlderStore: the key a version up to
// 0.22.0 stored stays the entity's, with its number and UniqueID, over the
// update, a rename, a restart and a rename while the daemon is stopped.
func TestEntityWithoutDeviceKeepsTheKeyOfAnOlderStore(t *testing.T) {
	for _, c := range []struct {
		name string
		id   string // the entity's id at the update
	}{
		{"unchanged", scriptID},
		{"renamed while stopped for the update", renamedID},
	} {
		t.Run(c.name, func(t *testing.T) {
			var number datatype.EndpointNumber
			d := newDaemonWith(t, func(d *daemon) func(*node.Node) {
				if c.id != scriptID {
					d.ha.RenameEntity(scriptID, c.id)
				}
				return func(n *node.Node) {
					storedBy022(t, "ha-entity:scene.other/reg-other", oldKey)(n)
					number = storedNumber(t, n, oldKey)
				}
			})
			first := d.bridged(c.id, scriptReg)
			if first != (bridged{number, oldUniqueID}) {
				t.Fatalf("%+v, stored as %d with UniqueID %s", first, number, oldUniqueID)
			}
			d.ha.RenameEntity(c.id, "script.awning")
			d.same("renamed while running", "script.awning", scriptReg, first)
			d.restart(func() { d.ha.RenameEntity("script.awning", "script.shade") })
			d.same("renamed while stopped", "script.shade", scriptReg, first)
		})
	}
}

// TestRenamesOfAnOlderVersionAreCleanedUp: of the several keys renames under
// an older version left for one entity, the one it was last served under
// stays and the numbers of the others are freed.
func TestRenamesOfAnOlderVersionAreCleanedUp(t *testing.T) {
	var number datatype.EndpointNumber
	d := newDaemon(t, func(n *node.Node) {
		storedBy022(t, "ha-entity:script.first/"+scriptReg, oldKey, "ha-entity:script.between/"+scriptReg, "ha-entity:script.between/"+scriptReg+"#1")(n)
		number = storedNumber(t, n, oldKey)
	})
	first := d.bridged(scriptID, scriptReg)
	if first != (bridged{number, oldUniqueID}) {
		t.Fatalf("%+v, stored as %d", first, number)
	}
	if r := d.retained(); len(r) != 0 {
		t.Errorf("stored keys nothing serves: %q", r)
	}
}

// TestFreedEntityIDGetsItsOwnEndpoint: an entity that takes the id another
// one had is a device of its own, and the renamed one keeps its endpoint;
// both stores' forms.
func TestFreedEntityIDGetsItsOwnEndpoint(t *testing.T) {
	for _, c := range []struct {
		name string
		seed func(*testing.T) func(*node.Node)
	}{
		{"new store", func(*testing.T) func(*node.Node) { return nil }},
		{"older store", func(t *testing.T) func(*node.Node) {
			t.Helper()
			return storedBy022(t, oldKey, "ha-entity:scene.abend/"+sceneReg)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDaemon(t, c.seed(t))
			script, scene := d.bridged(scriptID, scriptReg), d.bridged("scene.abend", sceneReg)
			d.ha.RenameEntity(scriptID, renamedID)
			d.same("renamed", renamedID, scriptReg, script)
			d.ha.RenameEntity("scene.abend", scriptID)
			d.same("the other entity under the freed id", scriptID, sceneReg, scene)
			d.same("the renamed entity", renamedID, scriptReg, script)
			d.restart(func() {})
			d.same("the other entity after a restart", scriptID, sceneReg, scene)
			d.same("the renamed entity after a restart", renamedID, scriptReg, script)
		})
	}
}

// TestRemovedEntityWithoutDeviceIsForgotten: removing an entity without a
// device frees its stored number, also when its key is an older store's.
func TestRemovedEntityWithoutDeviceIsForgotten(t *testing.T) {
	d := newDaemon(t, storedBy022(t, oldKey))
	first := d.bridged(scriptID, scriptReg)
	d.ha.RenameEntity(scriptID, renamedID)
	d.same("renamed", renamedID, scriptReg, first)
	d.ha.RemoveEntity(renamedID)
	deadline := time.Now().Add(20 * time.Second)
	for d.served(scriptReg) != "" || len(d.retained()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("still stored: %q", d.retained())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// served is the key the node serves the entity of registry entry reg under,
// "" when it serves none.
func (d *daemon) served(reg string) string {
	for _, ep := range d.dev.Node().Aggregator().Endpoints() {
		if key := ep.Spec().StableKey.String(); strings.HasSuffix(key, "/"+reg) {
			return key
		}
	}
	return ""
}

func storedNumber(t *testing.T, n *node.Node, key string) datatype.EndpointNumber {
	t.Helper()
	rs, err := n.Aggregator().Retained(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.Key.String() == key {
			return r.EndpointID
		}
	}
	t.Fatalf("%s is not stored", key)
	return 0
}
