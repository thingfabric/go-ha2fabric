// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package bridge is the reconciler: it brings one go-fabric node to what
// internal/plan decides from Home Assistant. Its worker reads a snapshot
// (internal/ha) at every connection and after registry changes, assesses
// it with the plan's input, builds each changed device group through
// go-hamapping, applies plan.Diff in one aggregator batch, and carries
// every state onto its device; a controller's command comes back through
// go-hamapping's OnChange and leaves as a call_service. What the last sync
// left (View) is the read model the web UI's provider shows
// (internal/exposure).
//
// It follows go-fabric's cookbook "Embed in a daemon"
// (docs/guides/embed-in-a-daemon.md at v0.52.0): one aggregator batch for
// the whole exposed set at start and on every registry change (§4),
// states to attributes through the plan's typed Sets (§5), reachability
// from each entity's availability and from the Home Assistant connection
// (§6). The node's configuration (§2) is internal/config's, the pairing
// codes in the log (§7) are the composition root's.
//
// The bridge holds no mapping and no exposure rule: go-hamapping's Map
// decides every device type and cluster, internal/plan which entities it
// gets; the bridge imports go-fabric's facade only, and neither the web
// UI nor the configuration (internal/arch).
package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/camera"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// Upstream is the Home Assistant side the bridge reads and calls: the
// snapshot's reads, the connection's state and the service call;
// *ha.Client is the daemon's.
type Upstream interface {
	ha.Source
	Connected() bool
	CallService(ctx context.Context, sc ha.ServiceCall) error
}

// Options configure a [Bridge].
type Options struct {
	// Input is the plan's input at every sync: the effective exposure
	// rule (the configured one with the web UI's overrides, read at every
	// sync), the names, the camera option and the dry camera ports
	// (plan.Effective). Required.
	Input func() plan.Input
	// Debounce coalesces registry events into one re-sync; 0 is one
	// second. A stream of events closer than it puts the sync off by at
	// most maxWait debounces from the first ([Bridge.resyncSoon]).
	Debounce time.Duration
	// Logger is the bridge's logger; nil is slog.Default().
	Logger *slog.Logger
	// OnChange, when set, is called on the worker after a sync that
	// changed the exposure (the web UI's keys, plan.ItemKey, of the entities whose decision moved) or that
	// owes the endpoints' change (endpoints true): owed from the first
	// sync whose diff added, replaced or removed a device, and handed on,
	// once, by the first sync from then on whose batch returned nil. A host
	// that rebuilds on its own publishes endpoints_changed after its
	// rebuild returned nil (go-fabric-ui docs/embedding.md:237-239 at
	// v0.37.0), and the web UI clears its "not in effect" notice on that
	// event only (go-fabric-ui ui/src/lib/store.svelte.ts:560-569 at
	// v0.37.0). ctx is the sync's that made the change.
	OnChange func(ctx context.Context, exposure []string, endpoints bool)
	// Retry is the first wait before a sync that failed while Home Assistant
	// stays connected is tried again; it doubles with each failure up to
	// maxRetry and starts again after a sync that succeeded. 0 is five
	// seconds.
	Retry time.Duration
	// Snapshots is the connection's shared snapshot reader
	// (ha.Fanout.Snapshots), so the nodes on one connection read Home
	// Assistant once per event, not once each; nil reads through the upstream
	// alone.
	Snapshots *ha.Snapshots
	// CameraUpstream is Home Assistant's side of the camera relay
	// (camera.HA of the client). Without it a camera has no host ports
	// and go-hamapping skips its row.
	CameraUpstream camera.Upstream
	// Primed, when set, is called once, on the worker, after the first
	// sync's batch — the first sync that read Home Assistant, whatever its
	// batch answered — and before the worker takes further work: while it
	// runs no batch is applied, so a host that starts the node inside it
	// never has a batch beside the node's Start. ctx is the worker's. A
	// result above 0 asks for another call after that time, on the worker
	// again: until then it applies its work, as before a first Start.
	Primed func(ctx context.Context) time.Duration

	// cameraEvictIdle is the camera hosts' camera.Options.EvictIdle; 0 is
	// camera.DefaultEvictIdle. A test's seam (SetCameraEvictIdle), no
	// setting.
	cameraEvictIdle time.Duration
	// confirm is the wait of [Bridge.confirm]; 0 is DefaultConfirm. A test's
	// seam (SetConfirm), no setting.
	confirm time.Duration
	// exposedEvery is the interval of [Bridge.pollExposed]; 0 is
	// DefaultExposedEvery. A test's seam (SetExposedEvery), no setting.
	exposedEvery time.Duration
	// recheck is how often a Home Assistant that is not ready is read again;
	// 0 is DefaultRecheck. A test's seam (SetRecheck), no setting.
	recheck time.Duration
}

// Status is the bridge's state for the web UI and the health endpoint.
type Status struct {
	HAConnected bool      `json:"ha_connected"`
	LastSync    time.Time `json:"last_sync"`
	SyncError   string    `json:"sync_error,omitempty"`
	Endpoints   int       `json:"endpoints"`
	Candidates  int       `json:"candidates"`
	Commands    uint64    `json:"commands"`
	CommandErrs uint64    `json:"command_errors"`
	LastCommand string    `json:"last_command_error,omitempty"`
	// Discards counts the controller commands a row answered with success
	// and the entity had no action for (bridge.command_discarded).
	Discards uint64 `json:"discards"`
	// Warnings are the configuration's problems that do not stop the
	// bridge: a label value that names no Home Assistant label.
	Warnings []string `json:"warnings,omitempty"`
}

// group is one Home Assistant device and the plan serving its exposed
// entities.
type group struct {
	*plan.Group
	plan     *hamapping.Plan
	verdicts []hamapping.Verdict
	devices  []*device.Device
	keys     []device.SourceKey
	// cameras are the entities whose camera host the build attached.
	cameras map[string]bool
	// stale are the entities whose endpoint's Replace go-fabric refused: the
	// node still serves the device of an earlier group under the key, so that
	// group's plan stays live for them — states, reachability, commands and
	// the read model's endpoint — until a later batch applies the Replace.
	// Each maps to that group.
	stale map[string]*group
	// served are the devices the node serves under the refused keys, for
	// unreachable.
	served []*device.Device
}

// live is the group whose plan serves entity id: g, or the earlier group
// whose device the node still serves after a refused Replace.
func (g *group) live(id string) *group {
	if s := g.stale[id]; s != nil {
		return s
	}
	return g
}

// built is g as plan.Diff reads it: its signature and its endpoints with
// their stable keys.
func (g *group) built() *plan.Built[*device.Device] {
	return &plan.Built[*device.Device]{Key: g.Key, Sig: g.Sig, Keys: g.keys, Endpoints: g.devices}
}

// Bridge is the composition. Its work — syncs, states, reachability —
// runs on one goroutine ([Bridge.Run]); controller commands run on
// others, one per entity with a command (lanes), so a slow service call
// holds neither an attribute report nor another entity's command.
type Bridge struct {
	n     *node.Node
	up    Upstream
	snaps *ha.Snapshots
	opts  Options
	log   *slog.Logger

	work chan func(context.Context)
	cmds lanes

	connected atomic.Bool
	// outage is set by Disconnected, and by a sync that finds Home Assistant
	// not ready, and cleared by the next sync that reads Home Assistant: a
	// reconnect within the client's backoff, before the
	// worker ran the Disconnected's sync, finds the connection back and never
	// runs unreachable, so that sync forgets the outage itself.
	outage atomic.Bool
	// owed is a sync the worker owes: work that did not fit the queue
	// (an event, a Connected, a Disconnected, the debounce's sync). The
	// worker runs it once the queue is drained, so the snapshot it reads
	// is newer than every closure applied before it; a sync reads
	// everything and marks every endpoint unreachable while Home
	// Assistant is away, so nothing a dropped closure carried is lost.
	owed atomic.Bool
	// held is the bytes of the state_changed events in the queue ([maxHeld]).
	held atomic.Int64
	// ended is closed when Run returned: no work runs any more.
	ended   chan struct{}
	endOnce sync.Once
	// drops are the logs of the work and the command queues' dropped
	// items, and of the commands refused ([dropLog]).
	drops struct{ work, cmds, refused *dropLog }
	// wake tells a waiting worker that a sync is owed: the failed send and the
	// mark are two steps, so the worker can drain the queue between them and
	// would otherwise wait with the sync owed.
	wake chan struct{}
	// primeAgain is the time of Options.Primed's next call; stopped while
	// none is due.
	primeAgain *time.Timer

	// worker-owned
	groups map[string]*group
	owner  map[string]*group
	// known are the entities the last sync judged: a state of another one is
	// a reason to sync. An entity the rule exposes and that had no state is
	// none of them (plan.Verdict.NoState).
	known map[string]bool
	// asked bounds the syncs each entity that is not known asks for
	// ([Bridge.resyncFor]).
	asked map[string]asked
	// skipped is when the last state was left to the next sync
	// ([Bridge.stateChanged]), which must not take an older read.
	skipped time.Time
	// undecoded holds the entities whose state_changed that did not decode
	// was logged at Warn.
	undecoded map[string]bool
	// quiet is set while the last sync succeeded: one after it that changes
	// nothing is logged at Debug.
	quiet bool
	// oversized holds the entities whose state_changed over ha.MaxStateBytes
	// was logged at Warn.
	oversized map[string]bool
	// hollow holds the exposed entities the last sync left unmappable for a
	// state over ha.MaxStateBytes: a state under the cap re-syncs.
	hollow map[string]bool
	unit   string
	warned string
	since  map[string]time.Time
	// cameraLogged is set once the skipped cameras were logged.
	cameraLogged bool
	// hosts are the camera hosts by entity id: made when go-hamapping
	// asks for an entity's ports, closed when no built device of the
	// entity carries them any more.
	hosts map[string]*camera.Host
	// closing are the camera hosts' closes in flight ([Bridge.closeCameras]).
	closing sync.WaitGroup
	// labelIDs are the label ids the rule's label values resolved to at
	// the last sync (expose.Rule.LabelIDs): a renamed label keeps its
	// inclusion or exclusion.
	labelIDs map[string][]string
	// down is set once the endpoints were marked unreachable for an
	// outage of Home Assistant, so the outage is logged once.
	down bool
	// retry is the wait before the next retry of a failed sync, 0 after a
	// sync that succeeded.
	retry time.Duration
	// endpointsOwed is set by a sync whose diff changed the endpoints and
	// cleared by the sync whose batch returned nil, which hands
	// endpoints true to Options.OnChange.
	endpointsOwed bool

	mu sync.Mutex
	// states are the served entities' current states: the snapshot's,
	// then each state_changed's.
	states   map[string]*ha.State
	verdicts []plan.Verdict
	// plans are the go-hamapping plans whose devices the node serves
	// after the last sync: every group's, and the stale ones they keep
	// ([Bridge.Plans]).
	plans []*hamapping.Plan
	// outcomes are the last commands of each entity and what became of
	// them (diagnostics.go).
	outcomes map[string][]outcome
	last     *ha.Snapshot
	// own are last's entities without a device (plan.OwnFrom).
	own      plan.Own
	all      map[string]*plan.Verdict
	status   Status
	warnings []Warning
	timer    *time.Timer
	// first is the first request the pending timer serves, zero while
	// none is pending, and latest its latest: the sync's read begins after
	// it. armed counts the timers armed, so a timer that fired while it
	// was replaced does nothing ([Bridge.fire]).
	first  time.Time
	latest time.Time
	armed  uint64
	synced chan struct{}
	// forget is the stable key of every entity removed from Home
	// Assistant's registry since the last sync, by entity id: the next
	// sync forgets it instead of removing it ([Bridge.noteRemoved]).
	// Recorded under mu at the event, never through the droppable queue.
	forget map[string]device.SourceKey
	// removals counts the removals noted; removedAt is each forget's count. A
	// sync whose read began before a removal may still plan the entity, so
	// that forget is kept for the next sync.
	removals  uint64
	removedAt map[string]uint64
	// serving are the entities the last sync serves on an endpoint, by
	// entity id, each with its registry entry's id ("" without one): a
	// queued command runs only for the entity it was meant for
	// ([Bridge.refusal]).
	serving map[string]string
	// gone counts the outages, and servedGone is its count when the read
	// behind serving began: while they differ, Home Assistant was not read
	// since the last outage.
	gone, servedGone uint64
	// moved are the entity ids a registry event named as given to an entity
	// or taken from one, by the count of such events (moves), until a sync
	// whose read began after it; movedAt is the last such event's time.
	moved   map[string]uint64
	moves   uint64
	movedAt time.Time
	// viewLabelIDs is labelIDs for readers ([View]).
	viewLabelIDs map[string][]string
	// failures counts the syncs that failed in a row while Home Assistant
	// was connected, failure is the last one's error and failedSince the
	// first one's time: from the second, a warning ([View.SyncFailure]).
	failures    int
	failure     string
	failedSince time.Time
	// waiting is the Home Assistant that is connected and not ready, as the
	// last sync found it ([View.Waiting]).
	waiting *Warning
}

// New returns the bridge of node n and upstream up. The node may be
// started or not; [Bridge.Run] serves it.
func New(n *node.Node, up Upstream, opts Options) *Bridge {
	if opts.Debounce <= 0 {
		opts.Debounce = time.Second
	}
	if opts.Retry <= 0 {
		opts.Retry = 5 * time.Second
	}
	if opts.confirm <= 0 {
		opts.confirm = DefaultConfirm
	}
	if opts.exposedEvery <= 0 {
		opts.exposedEvery = DefaultExposedEvery
	}
	if opts.recheck <= 0 {
		opts.recheck = DefaultRecheck
	}
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	snaps := opts.Snapshots
	if snaps == nil {
		snaps = ha.NewSnapshots(up)
	}
	primeAgain := time.NewTimer(time.Hour)
	primeAgain.Stop()
	b := &Bridge{
		primeAgain: primeAgain,
		n:          n, up: up, snaps: snaps, opts: opts, log: log,
		work:   make(chan func(context.Context), 1024),
		wake:   make(chan struct{}, 1),
		groups: map[string]*group{}, owner: map[string]*group{}, known: map[string]bool{},
		forget: map[string]device.SourceKey{}, removedAt: map[string]uint64{}, moved: map[string]uint64{},
		states: map[string]*ha.State{},
		synced: make(chan struct{}), ended: make(chan struct{}),
	}
	b.drops.work = &dropLog{log: log, msg: "bridge.queue_full", every: dropEvery, hint: "Home Assistant sends faster than the bridge applies; a re-sync follows once the queue is drained"}
	b.drops.cmds = &dropLog{log: log, msg: "bridge.command_dropped", every: dropEvery, hint: "too many commands of the entity were waiting; the oldest that sets no value was dropped"}
	b.drops.refused = &dropLog{log: log, warn: true, msg: "bridge.command_refused", every: dropEvery, hint: "the controller was told that the command failed; the device shows Home Assistant's state again"}
	return b
}

// Run serves the bridge until ctx ends: the worker and the command
// queue. Home Assistant's connection reaches it through the
// [ha.Handler] methods the bridge implements.
func (b *Bridge) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	wg.Go(func() { b.commandLoop(ctx) })
	wg.Go(func() { b.pollExposed(ctx) })
	defer wg.Wait()
	defer b.primeAgain.Stop()
	for {
		select {
		case <-b.primeAgain.C:
			b.prime(ctx)
		case <-ctx.Done():
			b.endOnce.Do(func() { close(b.ended) })
			b.mu.Lock()
			if b.timer != nil {
				b.timer.Stop()
			}
			b.mu.Unlock()
			b.closePlans(nil)
			b.closeAll(ctx)
			return nil
		case fn := <-b.work:
			fn(ctx)
			if len(b.work) == 0 && b.owed.Swap(false) {
				_ = b.sync(ctx, time.Now())
			}
		case <-b.wake:
			if len(b.work) == 0 && b.owed.Swap(false) {
				_ = b.sync(ctx, time.Now())
			}
		}
	}
}

// enqueue hands work to the worker; it never blocks the caller (an
// ha.Handler method on the client's goroutine). Work that does not fit
// is dropped and a sync is owed instead ([Bridge.owed]): only work a sync
// covers goes through the queue. False is dropped work.
func (b *Bridge) enqueue(fn func(context.Context)) bool {
	select {
	case b.work <- fn:
		return true
	default:
		b.owe()
		b.drops.work.drop()
		return false
	}
}

// owe marks a sync owed and wakes the worker if it waits; a worker busy
// with the queue finds the mark after its next function.
func (b *Bridge) owe() {
	b.owed.Store(true)
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// Synced is closed after the first sync finished.
func (b *Bridge) Synced() <-chan struct{} { return b.synced }

// Connected implements ha.Handler: a (re)connection reads everything
// again.
func (b *Bridge) Connected(string) {
	b.connected.Store(true)
	b.setStatus(func(s *Status) { s.HAConnected = true })
	since := time.Now()
	b.enqueue(func(ctx context.Context) { _ = b.sync(ctx, since) })
}

// Disconnected implements ha.Handler: while Home Assistant is away every
// endpoint is unreachable (cookbook §6, "Upstream down"). The marking is
// the sync's while Home Assistant is not connected, so a dropped closure
// leaves it owed, not lost.
func (b *Bridge) Disconnected(error) {
	if !b.connected.Swap(false) {
		return
	}
	b.outage.Store(true)
	b.mu.Lock()
	b.gone++
	b.mu.Unlock()
	b.setStatus(func(s *Status) { s.HAConnected = false })
	b.enqueue(func(ctx context.Context) { _ = b.sync(ctx, time.Now()) })
}

// unreachable marks every served endpoint unreachable, and logs the outage
// once. Each served entity — a primary or a rider, on its group's plan or
// on the plan a refused Replace keeps live (group.live) — gets Home
// Assistant's unavailable state through its plan's Apply, as a
// state_changed to unavailable does: Apply sets the device's reachability
// and forgets the entity's event baselines, so the first state after the
// outage does not replay a press (go-hamapping plan.go:788-796,
// events.go:85-96 at v0.23.0). A rider on its primary's device sets no
// reachability; its clusters take the unavailable state, so a riding
// measurement (a battery, a temperature) reads null until the reconnect's
// sync, as after a state_changed to unavailable. A served device no plan
// made unreachable that way keeps SetReachable.
func (b *Bridge) unreachable(ctx context.Context) {
	reached := map[*device.Device]bool{}
	for _, g := range b.groups {
		for _, e := range g.Entities {
			if d := b.applyDown(ctx, g, e.Key()); d != nil {
				reached[d] = true
			}
		}
		for i, d := range g.devices {
			if reached[d] {
				continue
			}
			if err := d.SetReachable(ctx, false); err != nil {
				key := ""
				if i < len(g.keys) {
					key = g.keys[i].String()
				}
				b.log.Debug("bridge.unreachable", slog.String("key", key), slog.String("error", err.Error()))
			}
		}
		for _, d := range g.served {
			if reached[d] {
				continue
			}
			if err := d.SetReachable(ctx, false); err != nil {
				b.log.Debug("bridge.unreachable", slog.String("error", err.Error()))
			}
		}
	}
	if !b.down {
		b.down = true
		b.log.Warn("bridge.upstream_unusable", slog.String("hint", "every endpoint is unreachable until Home Assistant is back"))
	}
}

// applyDown applies Home Assistant's unavailable state to entity id of
// g on the plan that serves it (group.live), and returns the device
// whose reachability that set; nil when the entity is not served or its
// Apply set no reachability (a rider on its primary's device).
func (b *Bridge) applyDown(ctx context.Context, g *group, id string) *device.Device {
	c := g.live(id)
	if c.plan == nil || len(c.devices) == 0 {
		return nil
	}
	d := c.plan.DeviceFor(id)
	if d == nil {
		return nil
	}
	var reached *device.Device
	// A group's devices are top-level, never parts, so go-fabric's
	// ErrNotBridged cannot come; any error stays a Debug line, as a
	// reachability patch's does (apply).
	for _, p := range c.plan.Apply(ctx, id, adapt.State(&ha.State{State: ha.StateUnavailable})) {
		if p.Reachable != nil && p.Err == nil {
			reached = d
		}
		if p.Err != nil {
			b.log.Debug("bridge.unreachable", slog.String("entity", id), slog.String("error", p.Err.Error()))
		}
	}
	return reached
}

// Events are the event types the bridge reads ([Bridge.Event]), for the
// client's subscriptions.
func Events() []string {
	return []string{ha.EventStateChanged, ha.EventEntityRegistryUpdated, ha.EventDeviceRegistryUpdated, ha.EventLabelRegistryUpdated, ha.EventCoreConfigUpdated}
}

// Event implements ha.Handler.
func (b *Bridge) Event(ev ha.Event) {
	switch ev.EventType {
	case ha.EventStateChanged:
		if err := b.stateEvent(ev.Data); err != nil {
			b.log.Warn("bridge.event_refused", slog.String("event", ev.EventType), slog.String("error", err.Error()))
		}
	case ha.EventEntityRegistryUpdated:
		// A remove takes the entity out of the registry for good
		// (homeassistant/helpers/entity_registry.py:196-200, :1824-1872 at
		// 2026.12.2): its endpoint number is forgotten, not kept. An
		// update (disabled, hidden, renamed, unexposed) keeps it.
		var u struct {
			Action      string `json:"action"`
			EntityID    string `json:"entity_id"`
			OldEntityID string `json:"old_entity_id"`
		}
		if err := json.Unmarshal(ev.Data, &u); err == nil {
			if u.Action == "remove" && u.EntityID != "" {
				b.noteRemoved(u.EntityID)
			}
			if u.Action != "update" {
				b.noteMoved(u.EntityID)
			} else if u.OldEntityID != "" {
				b.noteMoved(u.EntityID, u.OldEntityID)
			}
		}
		b.resyncSoon()
	case ha.EventDeviceRegistryUpdated, ha.EventLabelRegistryUpdated, ha.EventCoreConfigUpdated:
		// A label rename is an update with the same label_id
		// (helpers/label_registry.py:181-223): the re-sync resolves the
		// names again. core_config_updated may be Home Assistant's state
		// reaching RUNNING (ha.Config.Ready) or another unit system.
		b.resyncSoon()
	}
}

// DefaultExposedEvery is how often the exposure list is read beside the
// syncs ([Bridge.pollExposed]): this module's judgement, one small command
// against the time an entity stays on the bridge after its exposure went.
const DefaultExposedEvery = 15 * time.Second

// pollExposed reads the Assist exposure list from time to time and asks for
// a sync when it is not the last sync's. The exposure of an entity with a
// registry entry is an option of the entry, whose change is an event; that of
// an entity without one — YAML without a unique_id — changes in a store of
// Home Assistant's that tells no client, and only the list shows it
// (homeassistant/components/homeassistant/exposed_entities.py:182-247,
// 585-610 at 2026.12.2).
func (b *Bridge) pollExposed(ctx context.Context) {
	tick := time.NewTicker(b.opts.exposedEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		b.mu.Lock()
		read := b.last != nil && b.waiting == nil
		b.mu.Unlock()
		if !read || !b.up.Connected() || !b.opts.Input().Rule.Assist {
			continue
		}
		// The nodes of one connection share a read of the same interval.
		now, err := b.snaps.Exposed(ctx, time.Now().Add(-b.opts.exposedEvery/2))
		if err != nil {
			b.log.Debug("bridge.exposed_unread", slog.String("error", err.Error()))
			continue
		}
		b.mu.Lock()
		moved := !now.SameToAssist(b.last.Exposed)
		b.mu.Unlock()
		if moved {
			b.resyncSoon()
		}
	}
}

// noteMoved records entity ids that a registry event says went to another
// entry or lost theirs — a rename names both ids (old_entity_id,
// homeassistant/helpers/entity_registry.py:203-214 at 2026.12.2) —: until
// the next sync the bridge does not know which entity they are, so no
// command and no state goes by them.
func (b *Bridge) noteMoved(ids ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.moves++
	b.movedAt = time.Now()
	for _, id := range ids {
		if _, served := b.serving[id]; served {
			b.moved[id] = b.moves
		}
	}
}

// noteRemoved records the stable key of an entity removed from the
// registry, read from the last snapshot (the new one no longer has its
// entry), for the next sync to forget. It runs on the client's goroutine,
// under mu, so a full queue cannot drop it.
//
// Home Assistant keeps a removed entry's id in deleted_entities and gives
// it back when the entity is created again
// (homeassistant/helpers/entity_registry.py:1824-1872, :1703 at
// 2026.12.2), so without Forget a re-added entity would get its old
// number from go-fabric's store; with it, it gets a fresh one, as a new
// device would (node.Aggregator.Forget).
func (b *Bridge) noteRemoved(entityID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if k := plan.RemovedKey(b.last, b.own, entityID); k != nil {
		b.forget[entityID] = k
		b.removals++
		b.removedAt[entityID] = b.removals
	}
}

// keepStaleForgets records again, for the next sync, each forget that
// Diff dropped because the plan still serves its key while the removal
// was noted after this sync's read began: the snapshot may predate the
// removal, so the entity is not known to be back. A forget noted before
// the read is of an entity back in the registry, which keeps its endpoint.
func (b *Bridge) keepStaleForgets(forget map[string]device.SourceKey, removedAt map[string]uint64, readFrom uint64, forgotten map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, k := range forget {
		if _, done := forgotten[k.String()]; done || removedAt[id] <= readFrom {
			continue
		}
		if _, newer := b.forget[id]; !newer {
			b.forget[id], b.removedAt[id] = k, removedAt[id]
		}
	}
}

// maxRetry bounds the back-off of a failed sync's retry.
const maxRetry = 5 * time.Minute

var (
	// errNotConnected is a sync's answer while Home Assistant is away.
	errNotConnected = errors.New("bridge: Home Assistant is not connected")
	// errEnded is the answer to a Resync, and to a controller's command, once
	// the bridge has ended.
	errEnded = errors.New("bridge: the node's bridge is stopped")
)

// maxWait is how many debounces a stream of re-sync requests can put a
// sync off, counted from the first request.
const maxWait = 5

// resyncSoon schedules one sync after the debounce; requests within it
// coalesce, but a stream of them cannot put the sync off without end: it
// runs at the latest maxWait debounces after the first request the timer
// serves. A full queue when it fires leaves the sync owed.
func (b *Bridge) resyncSoon() {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.first.IsZero() {
		b.first = now
	}
	b.latest = now
	at := now.Add(b.opts.Debounce)
	if latest := b.first.Add(maxWait * b.opts.Debounce); at.After(latest) {
		at = latest
	}
	b.armLocked(at)
}

// retryLater schedules the retry of a failed sync after its back-off,
// unless a sync is pending already: that one is the retry.
func (b *Bridge) retryLater() {
	if b.retry == 0 {
		b.retry = b.opts.Retry
	}
	wait := b.retry
	b.retry = min(2*b.retry, max(maxRetry, b.opts.Retry))
	b.syncIn(wait)
}

// syncIn schedules a sync after wait, unless one is pending already.
func (b *Bridge) syncIn(wait time.Duration) {
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.first.IsZero() {
		return
	}
	b.first, b.latest = now, now.Add(wait)
	b.armLocked(b.latest)
}

// armLocked arms the one sync timer to fire at at, in place of a pending
// one. Called with mu held.
func (b *Bridge) armLocked(at time.Time) {
	if b.timer != nil {
		b.timer.Stop()
	}
	b.armed++
	armed := b.armed
	b.timer = time.AfterFunc(time.Until(at), func() { b.fire(armed) })
}

// fire is the sync timer's end: the sync it served goes to the worker.
// A timer replaced after it fired does nothing; the one that replaced it
// serves its requests.
func (b *Bridge) fire(armed uint64) {
	b.mu.Lock()
	if armed != b.armed {
		b.mu.Unlock()
		return
	}
	b.first = time.Time{}
	since := b.latest
	b.mu.Unlock()
	select {
	case b.work <- func(ctx context.Context) { _ = b.sync(ctx, since) }:
	default:
		b.owe()
	}
}

func (b *Bridge) setStatus(fn func(*Status)) {
	b.mu.Lock()
	fn(&b.status)
	b.mu.Unlock()
}

// Status returns the bridge's state.
func (b *Bridge) Status() Status {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status
}

// Plan returns every candidate entity's verdict, in entity id order.
func (b *Bridge) Plan() []plan.Verdict {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.verdicts)
}

// logCameraOff logs, once per start, the exposed cameras the camera
// option left out.
func (b *Bridge) logCameraOff(verdicts []plan.Verdict) {
	if b.cameraLogged {
		return
	}
	n := 0
	for i := range verdicts {
		if verdicts[i].Reason == plan.CameraOff {
			n++
		}
	}
	if n > 0 {
		b.cameraLogged = true
		b.log.Info("bridge.camera_disabled", slog.Int("skipped", n), slog.String("enable", "CAMERA=true or the add-on option camera"))
	}
}

// sync reads everything and brings the Aggregator's set to it in one
// batch: new devices added, changed ones replaced, vanished ones removed.
// While Home Assistant is not connected it marks every endpoint
// unreachable instead and returns errNotConnected, and so it does while
// Home Assistant is connected and not ready ([Bridge.notReady]). A read or a batch that
// fails while Home Assistant stays connected is tried again after a
// back-off; the error is the sync's. Its snapshot is a read that began at
// or after since, the time of what the sync is for ([ha.Snapshots]).
func (b *Bridge) sync(ctx context.Context, since time.Time) error {
	if !b.up.Connected() {
		b.quiet = false
		b.unreachable(ctx)
		b.mu.Lock()
		b.waiting = nil
		b.mu.Unlock()
		return errNotConnected
	}
	if b.skipped.After(since) {
		since = b.skipped
	}
	err := b.syncConnected(ctx, since)
	b.quiet = err == nil
	if nr, ok := errors.AsType[*ha.NotReadyError](err); ok {
		b.notReady(ctx, nr)
		return err
	}
	switch {
	case err == nil:
		b.retry = 0
		b.mu.Lock()
		b.failures, b.failure, b.failedSince = 0, "", time.Time{}
		b.waiting = nil
		b.mu.Unlock()
	case ctx.Err() == nil:
		b.mu.Lock()
		b.waiting = nil
		if b.failures == 0 {
			b.failedSince = time.Now()
		}
		b.failures++
		b.failure = err.Error()
		b.mu.Unlock()
		if b.up.Connected() {
			b.retryLater()
		}
	}
	return err
}

// The codes of [View.Waiting].
const (
	// WaitStarting: Home Assistant has not fully started.
	WaitStarting = "ha_starting"
	// WaitRecovery: Home Assistant is in recovery mode.
	WaitRecovery = "ha_recovery_mode"
)

// DefaultRecheck is how often a Home Assistant that is not ready is read
// again beside its core_config_updated, which normally ends the wait: this
// module's judgement, one small command.
const DefaultRecheck = 30 * time.Second

// notReady holds the bridge where it is while Home Assistant is connected
// and not ready ([ha.Config.Ready]): its lists are not the installation's,
// so an entity missing from them says nothing. It is an outage to the
// controllers — every endpoint stays, unreachable, and no command goes out
// — and no failure: a node that waits for its first sync goes on waiting.
// There is no limit to the wait: the next core_config_updated ends it, the
// recheck if that is missed.
func (b *Bridge) notReady(ctx context.Context, nr *ha.NotReadyError) {
	w := &Warning{Code: WaitStarting, Message: nr.Error(), Since: time.Now()}
	if nr.RecoveryMode {
		w.Code = WaitRecovery
	}
	outage := b.outage.Swap(true)
	b.mu.Lock()
	if !outage {
		b.gone++
	}
	was := b.waiting
	if was != nil && was.Code == w.Code {
		w.Since = was.Since
	}
	b.waiting = w
	b.failures, b.failure, b.failedSince = 0, "", time.Time{}
	b.status.SyncError = ""
	b.mu.Unlock()
	if was == nil || was.Message != w.Message {
		b.log.Warn("bridge.waiting", slog.String("reason", w.Message),
			slog.String("hint", "no device is added or removed and every endpoint is unreachable until Home Assistant is ready"))
	}
	if !b.down {
		b.unreachable(ctx)
	}
	b.retry = 0
	b.syncIn(b.opts.recheck)
}

// syncConnected is the sync while Home Assistant is connected.
func (b *Bridge) syncConnected(ctx context.Context, since time.Time) error {
	r, err := b.read(ctx, since)
	for try := 1; err == nil && try < maxReads && b.torn(r); try++ {
		r, err = b.read(ctx, time.Now())
	}
	if err != nil {
		if ctx.Err() != nil {
			// A stop, an erase or a delete ended the worker: no failure.
			b.log.Debug("bridge.sync_cancelled", slog.String("error", err.Error()))
			return err
		}
		if _, ok := errors.AsType[*ha.NotReadyError](err); ok {
			return err
		}
		b.log.Error("bridge.sync_failed", slog.String("error", err.Error()))
		b.setStatus(func(s *Status) { s.SyncError = err.Error() })
		if b.outage.Load() && !b.down {
			// Back before the worker ran the Disconnected's sync: the
			// endpoints still show the states from before the outage.
			b.unreachable(ctx)
		}
		return err
	}
	// An outage unreachable did not mark (b.down false): each served
	// entity gets the unavailable state before the snapshot's, so its
	// event baselines are forgotten as after a marked outage; the states
	// below make the devices reachable again.
	if b.outage.Swap(false) && !b.down {
		for _, g := range b.groups {
			for _, e := range g.Entities {
				b.applyDown(ctx, g, e.Key())
			}
		}
	}
	in, snap, verdicts := r.in, r.snap, r.verdicts
	b.unit = snap.Config.TemperatureUnit()
	registry := plan.Registry(snap)
	// The candidates map with the input's dry ports: the live hosts are
	// made for the devices the bridge builds, not for every camera.
	all := plan.Candidates(snap, in)
	b.logCameraOff(verdicts)
	warnings, uiWarnings := b.warn(plan.Warnings(in, snap))
	b.labelIDs = in.Rule.Resolutions(plan.Labels(snap))

	b.known = map[string]bool{}
	exposed := map[string]bool{}
	for i := range verdicts {
		b.known[verdicts[i].EntityID] = !verdicts[i].NoState
		exposed[verdicts[i].EntityID] = verdicts[i].Exposed
	}
	maps.DeleteFunc(b.asked, func(id string, a asked) bool { return b.known[id] || time.Since(a.next) > maxRetry })
	b.hollow = map[string]bool{}
	for i := range snap.States {
		if st := &snap.States[i]; st.Oversized > 0 && exposed[st.EntityID] {
			b.hollow[st.EntityID] = true
		}
	}
	b.mu.Lock()
	before := map[string]bool{}
	for i := range b.verdicts {
		before[b.verdicts[i].EntityID] = b.verdicts[i].Exposed
	}
	b.mu.Unlock()

	// Keep or build, by signature; plan.Diff makes the batch of the
	// result: an entity removed from the registry is forgotten instead
	// of removed, one back in the plan already (re-added within the
	// debounce) keeps its endpoint.
	served := make(map[string]*plan.Built[*device.Device], len(b.groups))
	for k, g := range b.groups {
		served[k] = g.built()
	}
	next := map[string]*group{}
	planned := make([]*plan.Built[*device.Device], 0, len(r.groups))
	var mapped []hamapping.Verdict
	for _, p := range r.groups {
		if old := b.groups[p.Key]; old != nil && old.Sig == p.Sig {
			next[p.Key] = old
			planned = append(planned, served[p.Key])
			mapped = append(mapped, old.verdicts...)
			continue
		}
		g, mv := b.build(ctx, p)
		mapped = append(mapped, mv...)
		next[p.Key] = g
		planned = append(planned, g.built())
	}
	plan.MergeVerdicts(verdicts, mapped)
	b.mu.Lock()
	forget, removedAt := b.forget, b.removedAt
	b.forget, b.removedAt = map[string]device.SourceKey{}, map[string]uint64{}
	b.mu.Unlock()
	gone := r.stale
	for id, k := range forget {
		gone = append(gone, plan.Gone{Entity: id, Key: k})
	}
	ch := plan.Diff(served, planned, gone)
	b.keepStaleForgets(forget, removedAt, r.removals, ch.Forgotten)
	// A batch is not a transaction (node.Partition.Batch): each operation
	// applies or fails on its own. A call the batch holds (a key another
	// endpoint serves at the call) answers nil and is judged after fn.
	// Batch returns nil, fn's error as it is, node.ErrStopped, or a
	// *node.BatchError (go-fabric node/aggregator.go:657-660,
	// node/batch_error.go:57-83 at v0.52.0) whose Calls name each call
	// that failed after fn by its kind and own key, in call order, one
	// entry per call and no call index (node/batch_error.go:60-64,
	// :113-136 at v0.52.0); a call refused at the call returns its error there and is
	// not among them (:113-114). So the calls' errors are kept by index,
	// the entries of Calls are joined in by kind and key
	// (batchCallErrors), and what applied is read from the node's set after
	// the batch (settle): a call that returned nil succeeded unless Calls
	// names it or a later call of the batch on the same key superseded or
	// dropped it (:50-54). The errors are for the log and a Forget's own
	// failure.
	opErrs := make([]error, len(ch.Ops))
	// A new device has its state before the node serves it: a controller would
	// read or hear the initial values else, a closed door as an open one. The
	// states go onto every device again after the batch, since the node restores
	// its stored nonvolatile values over these (go-hamapping plan.go:772-775 at
	// v0.23.0).
	b.applyNew(ctx, next, snap.States)
	ran := false
	err = b.n.Aggregator().Batch(ctx, func(bt *node.Batch) error {
		ran = true
		for i, op := range ch.Ops {
			var e error
			switch op.Kind {
			case plan.Remove:
				e = bt.Remove(op.Key)
			case plan.Forget:
				// A Forget whose reservation go-fabric cannot read after
				// fn answers nil here and erases nothing for the key; it
				// is its call's entry of Calls, applied, and "the Forget
				// can be made again" (go-fabric node/reserve.go:772-776,
				// :791-797 at v0.52.0). batchCallErrors puts the entry at
				// this operation, so settle records the Forget again.
				e = bt.Forget(op.Key)
			case plan.Replace:
				e = bt.Replace(op.Key, op.Endpoint)
			case plan.Add:
				e = bt.Add(op.Endpoint)
			}
			if e != nil {
				opErrs[i] = fmt.Errorf("%s %s: %w", opName(op.Kind), op.Key, e)
			}
		}
		return errors.Join(opErrs...)
	})
	for id, h := range b.hosts {
		if rerr := h.Restored(ctx); rerr != nil {
			b.log.Warn("bridge.camera_restored", slog.String("entity", id), slog.String("error", rerr.Error()))
		}
	}
	if err != nil {
		b.log.Error("bridge.batch", slog.String("error", err.Error()))
	}
	if ran {
		batchCallErrors(ch.Ops, opErrs, err)
	} else {
		// Refused before fn ran (a stopped node, node.ErrStopped): no
		// call was made, so every operation failed with the batch.
		for i := range opErrs {
			opErrs[i] = err
		}
	}
	b.settle(ch.Ops, opErrs, next)
	for _, k := range slices.Sorted(maps.Keys(ch.Forgotten)) {
		b.log.Info("bridge.forget", slog.String("entity", ch.Forgotten[k]), slog.String("key", k))
	}
	b.closePlans(next)
	b.groups = next
	b.closeCameras(ctx)
	b.owner = map[string]*group{}
	for _, g := range next {
		for _, e := range g.Entities {
			b.owner[e.Key()] = g
		}
	}
	// The states of the entities the bridge serves, pointing into the
	// snapshot: every other state is the snapshot's alone.
	b.mu.Lock()
	b.states = map[string]*ha.State{}
	for i := range snap.States {
		if id := snap.States[i].EntityID; b.owner[id] != nil {
			b.states[id] = &snap.States[i]
		}
	}
	b.mu.Unlock()
	// Every state onto its device: values and reachability.
	endpoints := 0
	for _, g := range next {
		endpoints += len(g.devices)
		for _, e := range g.Entities {
			b.apply(ctx, g, e.Key())
		}
	}
	for i := range verdicts {
		if g := b.owner[verdicts[i].EntityID]; g != nil && g.plan != nil {
			if d := g.live(verdicts[i].EntityID).plan.DeviceFor(verdicts[i].EntityID); d != nil {
				verdicts[i].Endpoint, _ = d.EndpointNumber()
			}
		}
	}
	var moved []string
	for i := range verdicts {
		v := &verdicts[i]
		if was, ok := before[v.EntityID]; ok && was != v.Exposed || !ok && v.Exposed {
			moved = append(moved, v.EntityID)
		}
		delete(before, v.EntityID)
	}
	for id, was := range before {
		if was {
			moved = append(moved, id)
		}
	}
	slices.Sort(moved)
	// Served is what the plan built: an entity go-fabric refused stays in its
	// group without an endpoint.
	serving := map[string]string{}
	for _, g := range next {
		if len(g.devices) == 0 || g.plan == nil {
			continue
		}
		for _, e := range g.Entities {
			if c := g.live(e.Key()); c.plan.DeviceFor(e.Key()) != nil {
				serving[e.Key()] = registryID(c.Regs, e.Key())
			}
		}
	}
	b.mu.Lock()
	b.serving, b.servedGone = serving, r.gone
	maps.DeleteFunc(b.moved, func(_ string, at uint64) bool { return at <= r.moves })
	b.viewLabelIDs = b.labelIDs
	b.verdicts = verdicts
	b.plans = livePlans(next)
	b.last, b.own = snap, in.Own
	b.all = all
	b.status.Warnings = warnings
	b.warnings = uiWarnings
	b.down = false
	b.status.LastSync = time.Now()
	b.status.SyncError = ""
	if err != nil {
		b.status.SyncError = err.Error()
	}
	b.status.Endpoints = endpoints
	b.status.Candidates = len(verdicts)
	first := false
	select {
	case <-b.synced:
	default:
		close(b.synced)
		first = true
	}
	b.mu.Unlock()
	changed := len(ch.Added)+len(ch.Replaced)+len(ch.Removed) > 0
	level := slog.LevelInfo
	if b.quiet && !changed && len(moved) == 0 && err == nil {
		level = slog.LevelDebug
	}
	b.log.Log(ctx, level, "bridge.synced", slog.Int("candidates", len(verdicts)), slog.Int("devices", len(next)), slog.Int("endpoints", endpoints),
		slog.Int("added", len(ch.Added)), slog.Int("replaced", len(ch.Replaced)), slog.Int("removed", len(ch.Removed)))
	endpointsDone := b.endpointsDone(changed, err)
	if b.opts.OnChange != nil && (len(moved) > 0 || endpointsDone) {
		for i, id := range moved {
			moved[i] = plan.ItemKey(registry, id)
		}
		b.opts.OnChange(ctx, moved, endpointsDone)
	}
	if first && b.opts.Primed != nil {
		b.prime(ctx)
	}
	return err
}

// reading is one read of Home Assistant and what this node makes of it.
type reading struct {
	in       plan.Input
	snap     *ha.Snapshot
	verdicts []plan.Verdict
	groups   []*plan.Group
	// stale are the stored keys no entity uses any more (plan.OwnFrom).
	stale []plan.Gone
	// removals, gone and moves are the bridge's counts before the read.
	removals, gone, moves uint64
}

// read reads Home Assistant, at or after since, and assesses it.
func (b *Bridge) read(ctx context.Context, since time.Time) (*reading, error) {
	r := &reading{in: b.opts.Input()}
	r.in.Rule.LabelIDs = b.labelIDs
	b.mu.Lock()
	r.removals, r.gone, r.moves = b.removals, b.gone, b.moves
	b.mu.Unlock()
	var err error
	if r.snap, err = b.snaps.Read(ctx, since, r.in.Rule.Assist); err != nil {
		return nil, err
	}
	if err := plan.Check(r.snap, r.in); err != nil {
		return nil, err
	}
	stored, err := b.storedKeys(ctx)
	if err != nil {
		return nil, err
	}
	r.in.Own, r.stale = plan.OwnFrom(r.snap, stored)
	if r.in.Overrides != nil {
		r.in.Overrides.Follow(plan.Registry(r.snap))
	}
	r.in = r.in.On(r.snap)
	r.verdicts, r.groups = plan.Assess(r.snap, r.in)
	return r, nil
}

// storedKeys are the keys the node holds an endpoint number for: the served
// endpoints', and those of an earlier run or of an endpoint taken off
// (node.Aggregator.Retained, which before a start's first batch lists all of
// them: go-fabric node/reserve.go:526-577 at v0.52.0).
func (b *Bridge) storedKeys(ctx context.Context) ([]plan.StoredKey, error) {
	agg := b.n.Aggregator()
	retained, err := agg.Retained(ctx)
	if err != nil {
		return nil, fmt.Errorf("the stored endpoint numbers: %w", err)
	}
	var out []plan.StoredKey
	for _, ep := range agg.Endpoints() {
		if k := ep.Spec().StableKey; k != nil {
			out = append(out, plan.StoredKey{Key: k, Served: true})
		}
	}
	for _, r := range retained {
		out = append(out, plan.StoredKey{Key: r.Key, Number: r.EndpointID})
	}
	return out, nil
}

// maxReads bounds the reads of one sync while the entity ids move under them
// ([Bridge.torn]): the last one counts as it is, so a stream of renames
// cannot hold a sync up for good.
const maxReads = 3

// torn reports whether r lacks a served entity although entity ids moved
// during the read: its states and its registry are then of different
// moments, and an entity renamed between them has no state under its new id.
func (b *Bridge) torn(r *reading) bool {
	b.mu.Lock()
	moved := b.movedAt.After(r.snap.Began)
	b.mu.Unlock()
	if !moved {
		return false
	}
	planned := map[string]bool{}
	for _, g := range r.groups {
		for _, e := range g.Entities {
			planned[registryKey(g.Regs, e.Key())] = true
		}
	}
	for _, g := range b.groups {
		for _, e := range g.Entities {
			if !planned[registryKey(g.Regs, e.Key())] {
				return true
			}
		}
	}
	return false
}

// registryKey is the id of entity id that a rename keeps: its registry
// entry's, or the entity id without one.
func registryKey(regs map[string]*ha.EntityEntry, id string) string {
	if reg := registryID(regs, id); reg != "" {
		return reg
	}
	return id
}

// prime is a call of Options.Primed, on the worker, which sets the time of
// the next one when the host asks for it.
func (b *Bridge) prime(ctx context.Context) {
	if again := b.opts.Primed(ctx); again > 0 {
		b.primeAgain.Reset(again)
	}
}

// batchCallErrors joins each entry of err's *node.BatchError Calls into
// errs at every operation of ops of the entry's kind and key. Calls
// carries no call index (go-fabric node/batch_error.go:60-64, :113-136 at
// v0.52.0), and that no two operations of a diff share kind and key is
// not established, so an entry marks each such operation, never the n-th.
// An entry no operation matches, and an err that is no *node.BatchError,
// change nothing.
func batchCallErrors(ops []plan.Op[*device.Device], errs []error, err error) {
	be, ok := errors.AsType[*node.BatchError](err)
	if !ok {
		return
	}
	for _, c := range be.Calls {
		if c == nil || c.Key == nil {
			continue
		}
		kind, ok := batchKinds[c.Op]
		if !ok {
			continue
		}
		for i, op := range ops {
			if op.Kind == kind && op.Key != nil && op.Key.String() == c.Key.String() {
				errs[i] = errors.Join(errs[i], c) //nolint:gosec // G602: errs has one entry per operation (the sync's opErrs)
			}
		}
	}
}

// batchKinds are the plan's operations by go-fabric's batch call.
var batchKinds = map[node.BatchOp]plan.OpKind{
	node.BatchAdd: plan.Add, node.BatchReplace: plan.Replace, node.BatchRemove: plan.Remove, node.BatchForget: plan.Forget,
}

// endpointsDone records a sync's change of the endpoints (changed, from
// its diff) as owed and reports whether this sync hands the owed change
// on: only when its batch returned nil (err), and then once. After a
// batch refused in part the node serves only some of the change, and
// after a failed reassembly the set holds the batch's changes while the
// node still serves the topology before; the next batch, an empty one
// too, reassembles (go-fabric node/batch_error.go:71-82,
// node/aggregator.go:680-687 at v0.52.0). So a healing sync with an empty
// diff hands on what an earlier one owed. A batch that keeps returning an
// error — an Add go-fabric refuses at every sync, an erasure skipped each
// time — keeps the change owed and the notice up, also when its
// reassembly succeeded: the event says the stored selection is in effect,
// and the page's own reassemble is this sync and answers with the same
// error (Resync). Worker-owned.
func (b *Bridge) endpointsDone(changed bool, err error) bool {
	b.endpointsOwed = b.endpointsOwed || changed
	if err != nil || !b.endpointsOwed {
		return false
	}
	b.endpointsOwed = false
	return true
}

// settle takes back what the batch did not apply, so the next sync tries it
// again. What applied is the node's set after the batch, not the calls' answers:
// go-fabric (since v0.26.0) holds a call whose key another endpoint serves,
// answers it nil and may refuse it at the commit (node.Partition.Batch). An Add
// or a Replace applied when the set serves its very endpoint under its key; a
// refused Add's key is not served, so it leaves its group's keys and endpoints;
// a group with a refused Add or Replace keeps no signature, so the next sync
// rebuilds it and plan.Diff adds or replaces its keys again; until then a
// refused Replace's entities stay on the plan whose device the node still serves
// (keepStale). A Forget applied unless its call failed — at the call, or after
// fn as an entry of the batch's *node.BatchError (batchCallErrors), a skipped
// erasure among them — or an endpoint still serves its key, itself or as a part
// (the node's refusal); a Forget not applied is recorded again for the next
// sync. A failed Remove needs nothing: the node refuses it for a key it does not
// serve.
//
// The set is the default partition's: go-fabric judges a key against
// every partition, but this daemon creates no other (each node of the
// registry is a node of its own, cmd/ha2fabric/nodes.go). go-fabric lets
// a Forget pass whose key a device the same batch added serves; that
// cannot come from this bridge, since plan.Diff drops a forget whose key
// a planned group serves and go-hamapping's part keys (<key>#n) are no
// entity's key, so every endpoint that serves the key is the refusal.
func (b *Bridge) settle(ops []plan.Op[*device.Device], errs []error, next map[string]*group) {
	set := b.n.Aggregator().Endpoints()
	byKey := make(map[string]node.Endpoint, len(set))
	for _, ep := range set {
		if k := ep.Spec().StableKey; k != nil {
			byKey[k.String()] = ep
		}
	}
	// By the very device: an endpoint of a type that is not comparable
	// (another host's) is never compared with ==.
	applied := func(op plan.Op[*device.Device]) bool {
		d, ok := byKey[op.Key.String()].(*device.Device)
		return ok && d != nil && d == op.Endpoint
	}
	// The keys the set serves: a Forget of one of them is the node's
	// refusal.
	served := map[string]bool{}
	for _, ep := range set {
		servedKeys(ep, served)
	}
	refused := map[string]plan.OpKind{}
	for i, op := range ops {
		switch op.Kind {
		case plan.Add, plan.Replace:
			if !applied(op) {
				refused[op.Key.String()] = op.Kind
			}
		case plan.Forget:
			if errs[i] == nil && !served[op.Key.String()] { //nolint:gosec // G602: errs has one entry per operation (the sync's opErrs)
				continue
			}
			b.mu.Lock()
			if _, newer := b.forget[op.Entity]; !newer {
				b.forget[op.Entity] = op.Key
			}
			b.mu.Unlock()
		case plan.Remove:
		}
	}
	if len(refused) == 0 {
		return
	}
	for _, g := range next {
		failed := false
		keys, devs := g.keys[:0:0], g.devices[:0:0]
		for i, k := range g.keys {
			kind, ok := refused[k.String()]
			failed = failed || ok
			if kind == plan.Add {
				continue
			}
			keys, devs = append(keys, k), append(devs, g.devices[i])
		}
		if !failed {
			continue
		}
		cp := *g.Group
		cp.Sig = ""
		g.Group, g.keys, g.devices = &cp, keys, devs
		for _, k := range keys {
			if refused[k.String()] == plan.Replace {
				b.keepStale(g, k.String(), byKey[k.String()])
			}
		}
	}
}

// keepStale keeps the plan live that serves the endpoint the node still
// serves under key, whose Replace by g's device it refused: the earlier
// group of g's device, or the group it kept stale after an earlier
// refusal. Its entities on that endpoint — the endpoint's own and its
// riders — go to that plan, and a camera's host back to the served
// device's provider.
func (b *Bridge) keepStale(g *group, key string, ep node.Endpoint) {
	d, ok := ep.(*device.Device)
	old := b.groups[g.Key]
	if !ok || d == nil || old == nil {
		return
	}
	for _, c := range append([]*group{old}, slices.Collect(maps.Values(old.stale))...) {
		if !slices.Contains(c.devices, d) {
			continue
		}
		for i := range c.plan.Endpoints {
			ep := &c.plan.Endpoints[i]
			if ep.Options.StableKey == nil || ep.Options.StableKey.String() != key {
				continue
			}
			if g.stale == nil {
				g.stale = map[string]*group{}
			}
			for _, id := range append([]string{ep.Key}, ep.Riders...) {
				g.stale[id] = c
				if h := b.hosts[id]; h != nil && c.cameras[id] {
					if err := h.AttachDevice(d); err != nil {
						b.log.Error("bridge.camera_unattached", slog.String("entity", id), slog.String("error", err.Error()))
					}
				}
			}
			g.served = append(g.served, d)
			b.log.Warn("bridge.replace_refused", slog.String("key", key), slog.String("entity", ep.Key),
				slog.String("hint", "the endpoint served stays live on its earlier plan until a sync replaces it"))
			return
		}
	}
}

// closePlan is (*hamapping.Plan).Close; a test counts the closes.
var closePlan = (*hamapping.Plan).Close

// buildPlan is (*hamapping.Plan).Build; a test stands between the build
// and the bridge.
var buildPlan = (*hamapping.Plan).Build

// closePlans closes the plans of the groups in b.groups, and of the groups
// they keep stale, that no group of next uses any more, as its own or kept
// stale. It runs after settle, which reads the node's set: in the set
// every endpoint of such a plan is removed or replaced, since one whose
// Replace go-fabric refused is kept stale by a group of next until a later
// batch applies it, and a Remove fails only for a key the node does not
// serve. The set is not always what the node serves: after a failed
// reassembly the node still serves the topology before until the next
// batch reassembles (endpointsDone), and a closed plan's device served
// meanwhile refuses a command, but answers a level with success without
// handing it on (go-hamapping plan.go:912-917 at v0.23.0).
func (b *Bridge) closePlans(next map[string]*group) {
	used := map[*hamapping.Plan]bool{}
	for _, g := range next {
		used[g.plan] = true
		for _, s := range g.stale {
			used[s.plan] = true
		}
	}
	for _, g := range b.groups {
		for _, c := range append([]*group{g}, slices.Collect(maps.Values(g.stale))...) {
			if c.plan != nil && !used[c.plan] {
				used[c.plan] = true
				closePlan(c.plan)
			}
		}
	}
}

// servedKeys adds the key ep serves and each of its parts' keys, at any
// depth, to keys.
func servedKeys(ep node.Endpoint, keys map[string]bool) {
	spec := ep.Spec()
	stack := spec.Parts[:0:0]
	stack = append(stack, spec)
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if s.StableKey != nil {
			keys[s.StableKey.String()] = true
		}
		stack = append(stack, s.Parts...)
	}
}

// opName is a batch operation's name in an error.
func opName(k plan.OpKind) string {
	switch k {
	case plan.Remove:
		return "remove"
	case plan.Forget:
		return "forget"
	case plan.Replace:
		return "replace"
	default:
		return "add"
	}
}

// Warning is a configuration finding of the last sync and when an
// unbroken run of syncs first saw it.
type Warning struct {
	// Code is the web UI's code and the log's event name after "bridge."
	// (plan.WarnLabelUnresolved and so on).
	Code    string
	Message string
	Since   time.Time
}

// View is what the last sync left for readers: the web UI's exposure
// provider (internal/exposure) reads it.
type View struct {
	// Snapshot is what the sync read; nil before the first sync.
	Snapshot *ha.Snapshot
	// Verdicts are the candidates' verdicts, as [Bridge.Plan] returns them.
	Verdicts []plan.Verdict
	// All are the sync's plan.Candidates: each entity's verdict as if the
	// rule exposed it.
	All map[string]*plan.Verdict
	// Warnings are the sync's findings (plan.Warnings) with their age.
	Warnings []Warning
	// LabelIDs are the label ids the rule's label values resolved to
	// (expose.Rule.LabelIDs), for a reader's own assessment.
	LabelIDs map[string][]string
	// SyncFailure, when set, is a sync that keeps failing while Home
	// Assistant is connected, whatever the cause: the last error, since
	// the first failure of the run. Nil after a sync that succeeded and
	// while only one sync failed (its retry may still succeed).
	SyncFailure *Warning
	// Waiting, when set, is a Home Assistant that is connected and not ready
	// ([WaitStarting], [WaitRecovery]), since the bridge first found it so:
	// the devices stay, unreachable, and a node that has not started waits.
	// Its message is the whole reason, fit for a user without rights.
	Waiting *Warning
}

// View returns the last sync's read model.
func (b *Bridge) View() View {
	b.mu.Lock()
	defer b.mu.Unlock()
	v := View{Snapshot: b.last, Verdicts: slices.Clone(b.verdicts), All: b.all, Warnings: slices.Clone(b.warnings), LabelIDs: maps.Clone(b.viewLabelIDs)}
	if b.waiting != nil {
		w := *b.waiting
		v.Waiting = &w
	}
	if b.failures >= 2 {
		v.SyncFailure = &Warning{Message: b.failure, Since: b.failedSince}
	}
	return v
}

// warn logs the configuration's warnings (plan.Warnings) when they
// change. The second result is the same warnings, each with the time it
// was first seen in an unbroken run of syncs.
func (b *Bridge) warn(found []plan.Warning) ([]string, []Warning) {
	out, ui := make([]string, 0, len(found)), make([]Warning, 0, len(found))
	since := map[string]time.Time{}
	now := time.Now()
	for _, w := range found {
		at, ok := b.since[w.Message]
		if !ok {
			at = now
		}
		since[w.Message] = at
		out = append(out, w.Message)
		ui = append(ui, Warning{Code: w.Code, Message: w.Message, Since: at})
	}
	b.since = since
	if len(out) == 0 {
		out, ui = nil, nil
	}
	if key := fmt.Sprint(out); key != b.warned {
		b.warned = key
		for _, w := range found {
			b.log.Warn("bridge."+w.Code, slog.String("warning", w.Message))
		}
	}
	return out, ui
}

// Resync reads Home Assistant again and brings the endpoints to it, and
// returns when that sync has run: the web UI's reassemble. Its error is
// the sync's, errNotConnected when Home Assistant went away before the
// sync ran, errEnded when the bridge has ended or ends meanwhile.
func (b *Bridge) Resync(ctx context.Context) error {
	if !b.up.Connected() {
		return errNotConnected
	}
	done := make(chan struct{})
	var err error
	since := time.Now()
	select {
	case b.work <- func(ctx context.Context) {
		defer close(done)
		err = b.sync(ctx, since)
	}:
	case <-b.ended:
		return errEnded
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-done:
	case <-b.ended:
		// The sync may have been the worker's last work.
		select {
		case <-done:
		default:
			return errEnded
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	if errors.Is(err, errNotConnected) {
		return err
	}
	if err != nil {
		return fmt.Errorf("bridge: %w", err)
	}
	return nil
}

// buildRefused leads the verdict reason of an entity go-fabric refused
// at the build.
const buildRefused = "go-fabric refused the device: "

// build maps and builds one device's plan. An endpoint go-fabric refuses
// (go-hamapping's *BuildError) costs only the entity whose declarations it
// refused (BuildError.Owner, the primary or one of its riders): it is
// unmappable with the refusal as its reason, and the device is mapped and
// built again without it, at most once per entity. Any other build failure
// leaves the device without endpoints and says why in its verdicts.
func (b *Bridge) build(ctx context.Context, p *plan.Group) (*group, []hamapping.Verdict) {
	entities := p.Entities
	var refused []hamapping.Verdict
	for {
		hp, mv, err := plan.Map(p, entities, b.ports)
		if err != nil {
			b.log.Warn("bridge.build_failed", slog.String("device", p.Device.Name.Default), slog.String("error", err.Error()))
			mv = append(mv, refused...)
			return &group{Group: p, verdicts: mv}, mv
		}
		// The command functions before Build, so no built device ever takes a
		// controller's command without them: a command is refused and a level
		// reaches no one while none is set (go-hamapping plan.go:857-865 at
		// v0.23.0).
		hp.OnChange(b.onCommand(p.Regs))
		hp.OnDiscard(b.onDiscard)
		g := &group{Group: p, plan: hp}
		devs, err := buildPlan(hp, ctx)
		if err == nil {
			mv = append(mv, refused...)
			g.verdicts = mv
			g.devices = devs
			for i := range hp.Endpoints {
				g.keys = append(g.keys, hp.Endpoints[i].Options.StableKey)
			}
			b.attachCameras(g, hp, devs)
			return g, mv
		}
		reason := buildRefused + err.Error()
		var be *hamapping.BuildError
		if errors.As(err, &be) {
			drop := map[string]bool{be.Owner: true}
			rest := slices.DeleteFunc(slices.Clone(entities), func(e model.Entity) bool { return drop[e.Key()] })
			if len(rest) < len(entities) {
				b.log.Warn("bridge.build_refused", slog.String("device", p.Device.Name.Default), slog.String("entity", be.Owner),
					slog.String("endpoint", be.Key), slog.String("error", err.Error()))
				for i := range mv {
					if drop[mv[i].Key] {
						mv[i].State = contract.EligibilityUnmappable
						mv[i].Reason = reason
						refused = append(refused, mv[i])
					}
				}
				closePlan(hp)
				entities = rest
				continue
			}
		}
		b.log.Warn("bridge.build_failed", slog.String("device", p.Device.Name.Default), slog.String("error", err.Error()))
		// A plan builds once and a failed one serves nothing (go-hamapping
		// plan.go:624-628 at v0.23.0): closed here, with its command functions,
		// and not kept on the group.
		closePlan(hp)
		g.plan = nil
		for i := range mv {
			if mv[i].State != contract.EligibilityUnmappable {
				mv[i].State = contract.EligibilityUnmappable
				mv[i].Reason = reason
			}
		}
		mv = append(mv, refused...)
		g.verdicts = mv
		return g, mv
	}
}

// applyNew carries the states onto the devices of next's groups that the node
// does not serve yet.
func (b *Bridge) applyNew(ctx context.Context, next map[string]*group, states []ha.State) {
	fresh := map[string]*group{}
	for k, g := range next {
		if b.groups[k] != g {
			for _, e := range g.Entities {
				fresh[e.Key()] = g
			}
		}
	}
	for i := range states {
		if g := fresh[states[i].EntityID]; g != nil && g.plan != nil {
			b.carry(ctx, g, states[i].EntityID, &states[i])
		}
	}
}

// apply carries one entity's current state onto its device.
func (b *Bridge) apply(ctx context.Context, g *group, id string) {
	g = g.live(id)
	if len(g.devices) == 0 {
		return
	}
	b.mu.Lock()
	st := b.states[id]
	b.mu.Unlock()
	if st == nil {
		return
	}
	b.carry(ctx, g, id, st)
}

// carry sets st on the device of entity id in g's own plan.
func (b *Bridge) carry(ctx context.Context, g *group, id string, st *ha.State) {
	for _, p := range g.plan.Apply(ctx, id, adapt.State(st)) {
		if p.Err != nil {
			b.log.Debug("bridge.apply", slog.String("entity", id), slog.String("cluster", p.Cluster), slog.String("error", p.Err.Error()))
		}
	}
}

// logOversized logs a state_changed's state that came over
// ha.MaxStateBytes without its attributes, as the client logs
// get_states': at Warn the first time for the entity, at Debug after.
func (b *Bridge) logOversized(ctx context.Context, st *ha.State) {
	level := slog.LevelDebug
	if !b.oversized[st.EntityID] {
		if b.oversized == nil {
			b.oversized = map[string]bool{}
		}
		b.oversized[st.EntityID] = true
		level = slog.LevelWarn
	}
	b.log.Log(ctx, level, "ha.state_oversized", slog.String("entity_id", st.EntityID), slog.Int("bytes", st.Oversized),
		slog.Int("max", ha.MaxStateBytes), slog.String("hint", "the entity's attributes were dropped"))
}

// maxHeld bounds the bytes of the state_changed events waiting for the
// worker: the queue is bounded by their number, and one state may be as large
// as ha.MaxStateBytes. This module's judgement: a full queue of ordinary
// states is a tenth of it.
const maxHeld = 16 << 20

// stateEvent queues a state_changed as it came, without its old state; the
// worker decodes it. An event that would hold too much waits for the sync
// that is owed instead, as one that does not fit the queue does.
func (b *Bridge) stateEvent(data json.RawMessage) error {
	var ev struct {
		EntityID string          `json:"entity_id"`
		NewState json.RawMessage `json:"new_state"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return err
	}
	n := int64(len(ev.NewState))
	if b.held.Load()+n > maxHeld {
		b.owe()
		b.drops.work.drop()
		return nil
	}
	b.held.Add(n)
	if !b.enqueue(func(ctx context.Context) {
		b.held.Add(-n)
		b.stateRaw(ctx, ev.EntityID, ev.NewState)
	}) {
		b.held.Add(-n)
	}
	return nil
}

// stateRaw decodes a state_changed's new state where the bridge needs it —
// an entity it serves, does not know, or left out for its size — and applies
// it.
func (b *Bridge) stateRaw(ctx context.Context, id string, raw json.RawMessage) {
	sc := ha.StateChanged{EntityID: id}
	if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if b.owner[id] == nil && b.known[id] && !b.hollow[id] {
			return
		}
		sc.NewState = new(ha.State)
		if err := json.Unmarshal(raw, sc.NewState); err != nil {
			level := slog.LevelDebug
			if !b.undecoded[id] {
				if b.undecoded == nil {
					b.undecoded = map[string]bool{}
				}
				b.undecoded[id] = true
				level = slog.LevelWarn
			}
			b.log.Log(ctx, level, "bridge.event_refused", slog.String("event", ha.EventStateChanged), slog.String("entity", id), slog.String("error", err.Error()))
			return
		}
	}
	b.stateChanged(ctx, sc)
}

// asked is the last sync an entity that is not known asked for: the wait
// that followed it, and when it may ask again.
type asked struct {
	wait time.Duration
	next time.Time
}

// resyncFor schedules the sync that reads entity id, whose state the last
// one did not have. An entity whose state no sync finds — get_states leaves
// it out, or its entry does not decode — would ask at each of its states for
// good, so each entity asks at once and then after Options.Retry, doubling to
// maxRetry, until a sync has it.
func (b *Bridge) resyncFor(id string) {
	a, now := b.asked[id], time.Now()
	if now.Before(a.next) {
		return
	}
	a.wait = min(max(2*a.wait, b.opts.Retry), max(maxRetry, b.opts.Retry))
	a.next = now.Add(a.wait)
	if b.asked == nil {
		b.asked = map[string]asked{}
	}
	b.asked[id] = a
	b.resyncSoon()
}

// stateChanged applies one state_changed: the value onto the device, or a
// re-sync when the entity's description moved (a capability attribute
// appeared), the entity is new, or its state crossed ha.MaxStateBytes (an
// oversized entity is unmappable). A value whose description moved is the
// sync's to apply: the plan would read it by the earlier one, a temperature
// in the earlier unit. A state that is gone or came without its attributes
// makes the endpoint unreachable at once, since the sync that takes it away
// can fail. Only a served entity's state is kept: the next sync reads every
// other one again. While the endpoints are down for an outage a state is the
// sync's to apply too, which ends the outage for all of them at once and
// reads every state.
func (b *Bridge) stateChanged(ctx context.Context, sc ha.StateChanged) {
	if b.down || b.outage.Load() {
		b.skipped = time.Now()
		return
	}
	if sc.NewState != nil && sc.NewState.Oversized > 0 {
		b.logOversized(ctx, sc.NewState)
	}
	g := b.owner[sc.EntityID]
	b.mu.Lock()
	if b.moved[sc.EntityID] != 0 && sc.NewState != nil {
		// It may be another entity's state than the endpoint's (noteMoved);
		// the sync that is due reads it.
		b.mu.Unlock()
		return
	}
	switch {
	case sc.NewState == nil:
		delete(b.states, sc.EntityID)
	case g != nil:
		b.states[sc.EntityID] = sc.NewState
	}
	b.mu.Unlock()
	if g != nil && (sc.NewState == nil || sc.NewState.Oversized > 0) {
		b.applyDown(ctx, g, sc.EntityID)
	}
	switch {
	case sc.NewState == nil:
		b.resyncSoon()
	case !b.known[sc.EntityID]:
		b.resyncFor(sc.EntityID)
	case g == nil:
		if b.hollow[sc.EntityID] && sc.NewState.Oversized == 0 {
			b.resyncSoon()
		}
	case sc.NewState.Oversized > 0, g.Descs[sc.EntityID] != g.Describe(sc.EntityID, sc.NewState, b.unit):
		b.resyncSoon()
	default:
		b.apply(ctx, g, sc.EntityID)
	}
}
