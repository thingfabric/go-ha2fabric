// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	fabricui "thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/camera"
	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/exposure"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/nodes"
	"thingfabric.dev/go-ha2fabric/internal/plan"
	"thingfabric.dev/go-ha2fabric/internal/selection"
)

// served is one node the daemon serves, the owner that outlives its run:
// what serve was given, the web UI's exposure provider and events, made
// once over the owner, and the switch the web UI reads the node through
// (fabricui.NodeSwitch). The run is the go-fabric node and its bridge on
// the one Home Assistant connection; an erase ends it and starts a new
// one (a Go node is single-use, go-fabric node/node.go:51-55 at v0.52.0),
// so the web UI's handler, which keeps the values it was given, follows
// the new node through the switch: one value, pending until the run's
// node started, running, and pending again after an erase (go-fabric-ui
// fabricui/nodeswitch.go:20-42 at v0.37.0).
type served struct {
	base   context.Context
	client *ha.Client
	fan    *ha.Fanout
	ncfg   node.Config
	in     func() plan.Input
	sel    *selection.Store
	log    *slog.Logger
	events *fabricui.Events
	prov   *exposure.Provider
	sw     *fabricui.NodeSwitch
	// store is the node's store file (ncfg's node.StorePath), whose
	// hot-backup snapshot an erase deletes.
	store string
	// built is a registry node's, called with each node built for it, before
	// anything else uses that node; nil for the configured node. A registry
	// node is listed not enabled once it failed, so the web UI offers it a
	// Delete and no Erase, which the configured node keeps.
	built func(*node.Node)

	// op serialises erase, rebuild and close; closed is set by close,
	// unstopped when a stop of close failed, so a second close retries it.
	op        sync.Mutex
	closed    bool
	unstopped bool
	// builds counts the runs begun: a rebuild belongs to the one that was not
	// built, and does nothing once another began. unbuilt are the tries in a
	// row that built no node. op guards both.
	builds, unbuilt int

	// mu guards the current run's parts; nil without a run.
	mu     sync.RWMutex
	n      *node.Node
	br     *bridge.Bridge
	cancel context.CancelFunc
	done   chan struct{}
	// stale is a node an erase's reset did not stop (and a stop did not
	// either): it keeps its port and store, so it is kept — the next
	// erase resets it again, close stops it.
	stale *node.Node
	// erased is the node the last erase reset, which the switch reads when the
	// come-back fails for good; op guards it.
	erased *node.Node
	// discarded is the discards of the runs an erase ended, so Discards
	// counts since the daemon started (go-fabric-ui contract 0.8.0,
	// Counter.Value).
	discarded uint64

	// ph guards the current run's phase and the start's trouble. It is a
	// lock of its own: close holds mu while it waits for the worker, and
	// the worker's primed takes ph, so the two never wait on each other.
	ph sync.Mutex
	// cur is the current run, nil between an erase's take-out and its
	// come-back and after a come-back that did not build its node.
	cur *nodeRun
	// shut is set by close: the switch is no registry node's Source
	// from then on.
	shut bool
	// trouble is what the last run's start ran into, or the building of its
	// node; the next run that is built, and one that starts, clear it.
	trouble trouble
}

// newNode is node.New; startNode, factoryReset and stopNode are the
// node's Start, FactoryReset and Stop. The daemon tests swap them to fail
// a come-back, a reset or a stop, and to see what a node holds when it
// starts.
var (
	newNode      = node.New
	startNode    = (*node.Node).Start
	factoryReset = (*node.Node).FactoryReset
	stopNode     = (*node.Node).Stop
)

// eraseTimeout bounds an erase: the reset and the come-back's build. The
// come-back is pending when the erase returns.
const eraseTimeout = 30 * time.Second

// createWait bounds a Create's wait for its node to run; a node still
// pending then is answered pending. The request's own end bounds it too.
const createWait = 10 * time.Second

// pendingNotice is how long a run may stay pending before the log says so
// again, at warn; pendingPoll is how often a pending run's reason is read
// again for the web UI. Both change nothing but what is shown; the daemon
// tests shorten them.
var (
	pendingNotice = 2 * time.Minute
	pendingPoll   = time.Second
)

// rollbackContext is the context of Create's rollback: the request's
// values, not its end — the node must be stopped also when the client left
// — bounded by the stop budget, so a bridge worker that does not end does
// not hold the fleet's lock.
func rollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), stopBudget)
}

// eraseGrace is how long a reset under way may still run once the daemon
// stops: four fifths of the stop budget, so close still stops the nodes
// inside it.
func eraseGrace() time.Duration { return stopBudget * 4 / 5 }

// graceful calls cancel eraseGrace after base ends, until the returned func
// runs: an erase or a delete under way hears the daemon's stop and leaves it
// time for the node.
func graceful(base context.Context, cancel context.CancelFunc) (done func()) {
	ended := make(chan struct{})
	stop := context.AfterFunc(base, func() {
		t := time.NewTimer(eraseGrace())
		defer t.Stop()
		select {
		case <-t.C:
			cancel()
		case <-ended:
		}
	})
	return func() {
		stop()
		close(ended)
	}
}

// serve builds the owner of a node and begins its first run on base,
// pending until the bridge applied Home Assistant's first list. in is the
// node's plan input, the bridge's and the provider's; sel its overrides
// store, which the provider writes; built is served.built. Only
// building the node is an error here: the owner is returned with it, without
// a run, for a caller that lets it try again (served.notBuilt).
func serve(base context.Context, client *ha.Client, fan *ha.Fanout, ncfg node.Config, in func() plan.Input, sel *selection.Store, log *slog.Logger, built func(*node.Node)) (*served, error) {
	s := &served{base: base, client: client, fan: fan, ncfg: ncfg, in: in, sel: sel, log: log, events: fabricui.NewEvents(), built: built}
	s.sw = fabricui.NewPendingNodeSwitch(fabricui.NodePending{Reason: "the node is being built"})
	if sp, ok := ncfg.Store.(node.StorePath); ok {
		s.store = sp.Path
	}
	s.prov = exposure.New(s, exposure.Options{Input: in, Selection: sel, Logger: log})
	r, err := s.prepare(false)
	if err != nil {
		return s, err
	}
	s.install(r)
	return s, nil
}

// runPhase is where a run stands; go-fabric-server's
// internal/daemon/nodes.go (bdec17e) has the same phases after these.
type runPhase uint8

const (
	// phasePending: the node is built and not started; the bridge's worker
	// waits for Home Assistant's first list.
	phasePending runPhase = iota
	// phaseRunning: the node started after the first batch.
	phaseRunning
	// phaseFailed: the node's Start failed for good; it is stopped.
	phaseFailed
	// phaseEnded: an erase took the run out, or close stopped it.
	phaseEnded
)

// nodeRun is one node and its bridge's worker. served.ph guards phase,
// reason and answered. left is closed when the run leaves pending, for
// whichever phase; tried already when its first Start failed, also for a
// reason that can pass and leaves the run pending.
type nodeRun struct {
	n        *node.Node
	br       *bridge.Bridge
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	began    time.Time
	comeback bool
	phase    runPhase
	left     chan struct{}
	tried    chan struct{}
	answered bool
	// reason is why the run is pending, as the switch shows it.
	reason string
	// failures counts the Starts that failed; the worker's.
	failures int
}

// answer closes r.tried; s.ph is held.
func (r *nodeRun) answer() {
	if !r.answered {
		r.answered = true
		close(r.tried)
	}
}

// enter moves r to p; s.ph is held.
func (r *nodeRun) enter(p runPhase) {
	if r.phase == phasePending && p != phasePending {
		close(r.left)
		r.answer()
	}
	r.phase = p
}

// prepare builds a run: node.New and the bridge on the unstarted node, whose
// Primed starts it (go-fabric's cookbook "Embed in a daemon", §4 and §6 at
// v0.52.0, go-fabric PR #756: a batch before Start only changes the set, and
// Start re-establishes the controllers' former subscriptions, whose priming
// reports read the tree present then — a node started before its first batch
// tells every controller that the bridge has no devices, #99). comeback marks
// an erase's. Only s.ncfg of s's state can change; s.op guards it.
func (s *served) prepare(comeback bool) (*nodeRun, error) {
	n, err := newNode(s.base, s.ncfg)
	if err != nil {
		return nil, fmt.Errorf("node: %w", err)
	}
	if s.built != nil {
		s.built(n)
	}
	r := &nodeRun{n: n, comeback: comeback, left: make(chan struct{}), tried: make(chan struct{})}
	// The web UI's event stream observes the node itself (Node.Observe,
	// go-fabric-ui v0.1.2); s.events carries the bridge's own.
	r.br = bridge.New(n, s.client, bridge.Options{
		Input: s.in, Logger: s.log, CameraUpstream: camera.HA(s.client), Snapshots: s.fan.Snapshots(s.client),
		OnChange: func(ctx context.Context, exposure []string, endpoints bool) {
			if len(exposure) > 0 {
				s.events.Publish(ctx, fabricui.Event{Type: fabricui.EventExposureChanged, Data: fabricui.ExposureEvent{Keys: exposure}})
			}
			if endpoints {
				s.events.Publish(ctx, fabricui.Event{Type: fabricui.EventEndpointsChanged, Data: struct{}{}})
			}
		},
		Primed: func(ctx context.Context) time.Duration { return s.primed(ctx, r) },
	})
	// The node's diagnostic reports carry the mapping's and the bridge's
	// sections; they live as long as the node.
	r.br.RegisterDiagnostics(n)
	return r, nil
}

// install makes r s's run, pending: its worker on base, the switch pending
// with the reason, the bridge on the connection's fan-out, which hands it
// Connected at once when Home Assistant is up. It does not wait: the
// worker starts the node after its first batch (primed), and a pending
// run never starts without Home Assistant. s.mu is held, or s is not
// shared yet.
func (s *served) install(r *nodeRun) {
	r.ctx, r.cancel = context.WithCancel(s.base)
	r.done = make(chan struct{})
	r.began = time.Now()
	r.reason = s.pendingReason(r.br)
	// The watcher ends with the worker's context and is joined with the
	// worker, so a run's done covers every goroutine of it.
	go func() {
		defer close(r.done)
		var wg sync.WaitGroup
		wg.Go(func() { s.watchPending(r) })
		_ = r.br.Run(r.ctx)
		wg.Wait()
	}()
	s.n, s.br, s.cancel, s.done = r.n, r.br, r.cancel, r.done
	s.ph.Lock()
	s.cur, s.trouble = r, trouble{}
	s.sw.SetPending(fabricui.NodePending{Reason: r.reason, Since: r.began})
	reason := r.reason
	s.ph.Unlock()
	s.log.Info("ha2fabric.node_pending", slog.String("reason", reason))
	s.fan.Add(r.br)
}

// pendingReason is why a pending run of br has not started, as the web
// UI shows it: the token refused, Home Assistant not connected or not ready
// (the bridge's Waiting), its list not read for a while (its SyncFailure), or
// the read under way.
func (s *served) pendingReason(br *bridge.Bridge) string {
	_, refused := s.client.TokenRefused()
	return pendingText(refused, s.client.Connected(), br.View())
}

// pendingText is [served.pendingReason]'s text.
func pendingText(refused, connected bool, v bridge.View) string {
	const then = "; the node starts once Home Assistant's device list is applied"
	switch {
	case refused:
		return "Home Assistant refuses the access token" + then
	case !connected:
		return "waiting for Home Assistant, which is not connected" + then
	case v.Waiting != nil:
		return v.Waiting.Message + then
	case v.SyncFailure != nil:
		// The fact only: this reason is shown to a user without rights too, and
		// the error's text is Home Assistant's.
		return "Home Assistant's device list could not be read (the log says why: bridge.sync_failed), retrying" + then
	}
	return "reading Home Assistant's device list" + then
}

// watchPending follows a pending run until it leaves pending or ends: it
// reads the reason again every pendingPoll and hands a changed one to the
// switch, and once the run is pending for pendingNotice it logs so at
// warn. A run whose Start failed and is tried again shows that reason, which
// is startLater's.
func (s *served) watchPending(r *nodeRun) {
	poll := time.NewTicker(pendingPoll)
	defer poll.Stop()
	notice := time.NewTimer(pendingNotice)
	defer notice.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-r.left:
			return
		case <-notice.C:
			s.ph.Lock()
			reason, waits := r.reason, s.trouble.state != startRetrying
			s.ph.Unlock()
			if waits {
				s.log.Warn("ha2fabric.node_pending", slog.String("reason", reason), slog.Duration("waited", time.Since(r.began).Round(time.Second)),
					slog.String("hint", "the node stays offline until Home Assistant's device list is applied, so no controller is told the bridge has no devices (#99); the web UI's status page shows the reason"))
			}
		case <-poll.C:
			reason := s.pendingReason(r.br)
			s.ph.Lock()
			if s.cur == r && s.trouble.state != startRetrying {
				s.show(r, reason)
			}
			s.ph.Unlock()
		}
	}
}

// show gives the switch r's reason when it is another than the one shown: each
// SetPending ends the open event streams. s.ph is held.
func (s *served) show(r *nodeRun, reason string) {
	if r.phase != phasePending || r.reason == reason {
		return
	}
	r.reason = reason
	s.sw.SetPending(fabricui.NodePending{Reason: reason, Since: r.began})
}

// primed is the run's bridge.Options.Primed: on the worker, after the
// first batch, so no batch runs beside Start. It starts the node and makes
// the run running — the switch on the node, the fabrics, the pairing codes
// and the mDNS findings to the log — or failed. A Start that failed for a
// reason that can pass leaves the node startable (go-fabric
// node/node.go:1650-1655 at v0.52.0), so the run stays pending and primed
// answers when the worker calls it again; the batches in between only change
// the set. One that is incomplete runs (node/node.go:57-67 at v0.52.0). A run that is no
// longer the current pending one, or whose worker ends, does not start; a stop
// that overtakes a Start under way (its context, go-fabric's ErrStopped)
// is a stop, and its stopper stops the node.
func (s *served) primed(ctx context.Context, r *nodeRun) (again time.Duration) {
	s.ph.Lock()
	pending := s.cur == r && r.phase == phasePending
	s.ph.Unlock()
	if !pending || ctx.Err() != nil {
		return 0
	}
	s.stopStale(ctx)
	err := startNode(r.n, ctx)
	incomplete := errors.Is(err, node.ErrStartIncomplete)
	switch {
	case err == nil || incomplete:
	case ctx.Err() != nil || errors.Is(err, node.ErrStopped):
		return 0
	case passing(err):
		return s.startLater(r, fmt.Errorf("node start: %w", err))
	default:
		s.startFailed(ctx, r, fmt.Errorf("node start: %w", err))
		return 0
	}
	// The start's lines before the switch: a node the web UI shows
	// running has written them.
	s.log.Info("ha2fabric.node_started", slog.Duration("waited", time.Since(r.began).Round(time.Millisecond)))
	if incomplete {
		s.log.Warn("ha2fabric.node_start_incomplete", slog.String("error", err.Error()),
			slog.String("hint", "the node runs, without what the error names; a restart of the daemon tries it again"))
	}
	fabrics := logFabrics(ctx, r.n, s.log)
	logPairing(r.n, fabrics, s.ncfg.Commissioning.WindowOnDemand, s.log)
	logMDNSInterfaces(r.n, mdnsInterfaces(s.ncfg.Network), s.log)
	s.ph.Lock()
	defer s.ph.Unlock()
	if s.cur != r || r.phase != phasePending {
		return 0
	}
	s.trouble = trouble{}
	if incomplete {
		s.trouble, _ = s.trouble.next(startIncomplete, err, r.comeback)
	}
	r.enter(phaseRunning)
	s.sw.Set(r.n)
	return 0
}

// stopStale stops a node an erase kept (stale), which holds the port and the
// store the run's node needs. It does not wait for an erase or a close, which
// see to the stale node themselves and may wait for this worker.
func (s *served) stopStale(ctx context.Context) {
	if !s.op.TryLock() {
		return
	}
	defer s.op.Unlock()
	s.mu.RLock()
	stale := s.stale
	s.mu.RUnlock()
	if stale == nil {
		return
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := stopNode(stale, sctx); err != nil {
		s.log.Warn("ha2fabric.node_stop", slog.String("error", err.Error()),
			slog.String("hint", "a node an erase could not stop still holds the port; it is stopped again before the next try"))
		return
	}
	s.mu.Lock()
	s.stale = nil
	s.mu.Unlock()
}

// startLater keeps a run pending whose Start failed for a reason that can
// pass, and answers the pause before the next one.
func (s *served) startLater(r *nodeRun, err error) time.Duration {
	pause := retryPause(r.failures)
	r.failures++
	s.ph.Lock()
	if s.cur != r || r.phase != phasePending {
		s.ph.Unlock()
		return 0
	}
	t, fresh := s.trouble.next(startRetrying, err, r.comeback)
	s.trouble = t
	s.show(r, retryReason(err))
	r.answer()
	s.ph.Unlock()
	if fresh {
		s.logRetry(err)
	}
	return pause
}

// retryReason is why a node is pending whose start is tried again.
func retryReason(err error) string {
	return "the node does not start: " + err.Error() + "; " + retryHint
}

func (s *served) logRetry(err error) {
	s.log.Warn("ha2fabric.node_retry", slog.String("listen", s.ncfg.Network.Listen), slog.String("error", err.Error()), slog.String("hint", retryHint))
}

// startFailed undoes a run whose Start failed for good, on its worker: the
// bridge leaves the connection, the worker ends after primed returns, the node
// stops. The switch leaves pending for the stopped node, as after a come-back
// whose node was not built: the pages read what a stopped node answers
// (go-fabric-ui fabricui/nodeswitch.go:22-29 at v0.37.0), and the configured
// node's Erase, the way back, is not refused as a pending node's. The daemon
// and the other nodes go on.
func (s *served) startFailed(ctx context.Context, r *nodeRun, err error) {
	s.fan.Remove(r.br)
	r.cancel()
	// The worker's ctx is cancelled above: the stop keeps its values, not
	// its end, bounded by the stop budget.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopBudget)
	if serr := r.n.Stop(sctx); serr != nil {
		err = errors.Join(err, fmt.Errorf("stop: %w", serr))
	}
	cancel()
	s.ph.Lock()
	current := s.cur == r && r.phase == phasePending
	if current {
		r.enter(phaseFailed)
		s.trouble, _ = s.trouble.next(startFailed, err, r.comeback)
		s.sw.Set(r.n)
	}
	s.ph.Unlock()
	if current {
		s.logFailed(err, r.comeback)
	}
}

// notBuilt records that no run began because its node was not built. A reason
// that can pass keeps the node pending and builds it again after a growing
// pause; any other leaves it off. s.op is held, or s is not shared yet.
func (s *served) notBuilt(err error, comeback bool) {
	again := passing(err)
	state := startFailed
	if again {
		state = startRetrying
	}
	s.ph.Lock()
	t, fresh := s.trouble.next(state, err, comeback)
	s.trouble = t
	switch {
	case !fresh:
	case again:
		s.sw.SetPending(fabricui.NodePending{Reason: retryReason(err), Since: t.since})
	case s.erased != nil:
		s.sw.Set(s.erased)
	}
	s.ph.Unlock()
	if !again {
		s.logFailed(err, comeback)
		return
	}
	if fresh {
		s.logRetry(err)
	}
	build, pause := s.builds, retryPause(s.unbuilt)
	s.unbuilt++
	// Last: the rebuild may run before this returns, and a caller that has not
	// shared s yet holds no lock.
	time.AfterFunc(pause, func() { s.rebuild(build, comeback) })
}

// rebuild tries again to begin the run that notBuilt recorded, unless an erase
// began another one meanwhile or the node was closed.
func (s *served) rebuild(build int, comeback bool) {
	if !lockBy(s.base, &s.op) {
		return
	}
	defer s.op.Unlock()
	if s.closed || s.base.Err() != nil || s.builds != build {
		return
	}
	if err := s.begin(comeback); err != nil && s.base.Err() == nil {
		s.notBuilt(err, comeback)
	}
}

// begin builds a run and makes it s's; s.op is held.
func (s *served) begin(comeback bool) error {
	s.builds++
	r, err := s.prepare(comeback)
	if err != nil {
		return err
	}
	s.unbuilt, s.erased = 0, nil
	s.mu.Lock()
	s.install(r)
	s.mu.Unlock()
	return nil
}

func (s *served) logFailed(err error, comeback bool) {
	if comeback {
		s.log.Error("ha2fabric.node_lost", slog.String("error", err.Error()),
			slog.String("hint", "the node did not come back after the erase; the daemon and its other nodes keep running: "+s.wayBack(err, comeback)))
		return
	}
	s.log.Error("ha2fabric.node_start", slog.String("listen", s.ncfg.Network.Listen), slog.String("error", err.Error()),
		slog.String("hint", "the node is off; the daemon and its other nodes keep running: "+s.wayBack(err, comeback)))
}

// wayBack is what to do about a node that failed for good. After an erase the
// configured node's page still offers one, which begins the node again; a
// registry node is listed not enabled, whose Erase is refused.
func (s *served) wayBack(err error, comeback bool) string {
	switch {
	case !comeback:
		return wayOut(err)
	case s.built != nil:
		return wayOut(err) + ", which comes up on the erased store, or delete the node"
	}
	return "Erase again, or restart the daemon, which comes up on the erased store"
}

// awaitStart waits until the current run's first Start was answered or ctx
// ends.
func (s *served) awaitStart(ctx context.Context) {
	s.ph.Lock()
	r := s.cur
	s.ph.Unlock()
	if r == nil {
		return
	}
	select {
	case <-r.tried:
	case <-ctx.Done():
	}
}

// failure is why the last run does not run, nil while nothing failed.
func (s *served) failure() error {
	if t := s.start(); t.down() != "" {
		return t.err
	}
	return nil
}

// start is what the last run's start ran into.
func (s *served) start() trouble {
	s.ph.Lock()
	defer s.ph.Unlock()
	return s.trouble
}

// listed reports whether the registry lists s's switch as the node's
// Source: pending, running and during an erase; not after a start or a
// come-back that failed for good, nor after close.
func (s *served) listed() bool {
	s.ph.Lock()
	defer s.ph.Unlock()
	return !s.shut && s.trouble.state != startFailed
}

// runningNode is the current run's node while it runs, nil otherwise.
func (s *served) runningNode() *node.Node {
	s.ph.Lock()
	defer s.ph.Unlock()
	if s.cur == nil || s.cur.phase != phaseRunning {
		return nil
	}
	return s.cur.n
}

// pending reports whether the current run is pending.
func (s *served) pending() bool {
	s.ph.Lock()
	defer s.ph.Unlock()
	return s.cur != nil && s.cur.phase == phasePending
}

// snapshotNode is the node a hot backup snapshots through go-fabric: the
// run's, pending or running (SnapshotStore runs on a built node, started
// or not, go-fabric node/snapshot.go:43-44 at v0.52.0), nil when it
// failed — a stopped node has closed its file, which is copied instead.
// s.op is held.
func (s *served) snapshotNode() *node.Node {
	s.mu.RLock()
	n := s.n
	s.mu.RUnlock()
	s.ph.Lock()
	defer s.ph.Unlock()
	if s.cur != nil && s.cur.phase == phaseFailed {
		return nil
	}
	return n
}

// errNotRunning is a reassemble's answer while a node has no run: between
// an erase and its come-back, or after a come-back that failed.
var errNotRunning = errors.New("the node is not running; its next start applies the selection")

// errPending is an erase's answer while the node is pending: its fabrics, which
// a node paired before the restart holds, leave only from a started node, and
// go-fabric's FactoryReset is not read for an unstarted one.
var errPending = errors.New("the node has not started yet: it waits for Home Assistant's device list; erase it once it runs")

// leave takes the bridge off the connection and cancels its worker, and
// returns the worker's end. s.mu is held and a run exists.
func (s *served) leave() <-chan struct{} {
	s.fan.Remove(s.br)
	s.cancel()
	return s.done
}

// join waits for a worker leave cancelled until ctx ends: a worker held by
// a camera's sessions of controllers that went away does not hold the stop
// or an erase past its budget. The overrun is logged; the worker ends on
// its own.
func (s *served) join(ctx context.Context, done <-chan struct{}) {
	select {
	case <-done:
	case <-ctx.Done():
		s.log.Warn("ha2fabric.bridge_stop_overrun", slog.String("hint", "the bridge's worker did not end within the budget; the node is stopped without waiting for it"))
	}
}

// View implements [exposure.Model]: the current bridge's, a zero view
// without a run.
func (s *served) View() bridge.View {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.br == nil {
		return bridge.View{}
	}
	return s.br.View()
}

// Resync is the web UI's reassemble on the current bridge. Without a run
// there is nothing to rebuild, and it says so: the next run's first sync
// applies the stored selection. It waits for Home Assistant outside s.mu, so an
// erase does not wait for it; a bridge that leaves meanwhile ends it.
func (s *served) Resync(ctx context.Context) error {
	s.mu.RLock()
	br := s.br
	s.mu.RUnlock()
	if br == nil {
		return errNotRunning
	}
	return br.Resync(ctx)
}

// errNoNode is a rename's answer while no node is built.
var errNoNode = errors.New("the node is not built")

// rename hands label to the node (Node.SetNodeLabel, go-fabric
// node/node_label.go:39 at v0.52.0: a host write, persisted, reported to the
// controllers' subscriptions) and to every node built after it, whose store an
// erase emptied.
func (s *served) rename(ctx context.Context, label string) error {
	if !lockBy(ctx, &s.op) {
		return fmt.Errorf("an erase or a delete still runs: %w", ctx.Err())
	}
	defer s.op.Unlock()
	s.ncfg.BasicInformation.NodeLabel = label
	n := s.node()
	if n == nil {
		return errNoNode
	}
	return n.SetNodeLabel(ctx, label)
}

// node is the current node, nil without a run.
func (s *served) node() *node.Node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.n
}

// Discards is how many controller commands this node's bridges answered
// with success and acted on nothing (bridge.Status.Discards), since the
// daemon started: the current run's and those an erase ended.
func (s *served) Discards() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := s.discarded
	if s.br != nil {
		n += s.br.Status().Discards
	}
	return n
}

// Warnings are the provider's and what the last run's start ran into. A run
// that waits for Home Assistant is the status's own state, not a warning.
func (s *served) Warnings(ctx context.Context) []fabricui.Warning {
	out := s.prov.Warnings(ctx)
	t := s.start()
	w := fabricui.Warning{Since: t.since}
	switch {
	case t.state == startFine:
		return out
	case t.state == startIncomplete:
		w.Code = warningNodeStartIncomplete
		w.Message = "the node runs, but its start was incomplete: " + t.err.Error() + "; a restart of the daemon tries it again"
	case t.state == startRetrying:
		w.Code, w.Message = warningNodeStartRetrying, retryReason(t.err)
	case t.comeback:
		w.Code = exposure.WarningNodeEraseFailed
		w.Message = "the node did not come back after the erase: " + t.err.Error() + "; " + s.wayBack(t.err, true)
	default:
		w.Code = warningNodeStartFailed
		w.Message = "the node did not start: " + t.err.Error() + "; " + s.wayBack(t.err, false)
	}
	return append(out, w)
}

// erase is the web UI's Erase (go-fabric-ui contract 0.7.0): the run's bridge
// leaves the connection, the node is reset (go-fabric Node.FactoryReset at
// v0.18.0: its fabrics leave through RemoveFabric — only on a started node, so
// no Stop before it —, it stops, its store and endpoint records are erased),
// and a new run starts from the same configuration on the erased store,
// pending until its first batch: the erase does not wait for it. A pending
// node is not erased (errPending). A run whose Start failed is stopped
// already: its store is erased without the fabrics' removal. Without a run — a
// come-back whose node was not built — it only starts, after resetting a node
// an earlier reset did not stop (stale). A reset that fails may leave the node
// running (go-fabric node/factory_reset.go:55-59 at v0.52.0: "the node is not
// stopped and keeps its store"): it is stopped before the come-back, and kept
// as stale when that fails too: the come-back stops it before its Start
// (stopStale). A come-back whose node is not built leaves s without a run
// (notBuilt); the daemon keeps running.
// It runs detached from the request, bounded by eraseTimeout. A stop of the
// daemon (s.base ends) does not cut the reset at once — one cut between its
// fabrics' removal and the store's reset leaves the erase half done — but
// gives it eraseGrace of the stop budget; a reset that fails then keeps its
// node as stale for close, and no new run starts. s.mu is held only to take
// the run out and to put the new one in, so a status read does not wait for
// the reset (op serialises erase and close).
func (s *served) erase(context.Context) error { //nolint:contextcheck // detached from the request on purpose, below
	s.op.Lock()
	defer s.op.Unlock()
	if s.closed || s.base.Err() != nil {
		return errStopping
	}
	if s.pending() {
		return errPending
	}
	// Detached from the request and, for eraseGrace, from the daemon's
	// base on purpose (contextcheck below).
	ectx, cancel := context.WithTimeout(context.WithoutCancel(s.base), eraseTimeout)
	defer cancel()
	defer graceful(s.base, cancel)() //nolint:contextcheck // the daemon's stop starts the grace
	s.mu.Lock()
	if s.n != nil && s.stale != nil {
		// A node an earlier erase kept: stopped before this run is reset, so the
		// run's reset does not drop it unstopped.
		old := s.stale
		s.mu.Unlock()
		sctx, scancel := context.WithTimeout(ectx, 10*time.Second)
		err := stopNode(old, sctx) //nolint:contextcheck // the daemon's base, above
		scancel()
		if err != nil {
			s.log.Warn("ha2fabric.node_erased", slog.String("error", err.Error()),
				slog.String("hint", "a node an earlier erase kept did not stop; the node is not erased"))
			return fmt.Errorf("an earlier node did not stop: %w", err)
		}
		s.mu.Lock()
		s.stale = nil
	}
	n := s.n
	var done <-chan struct{}
	if n != nil {
		done = s.leave()
		s.discarded += s.br.Status().Discards
		s.n, s.br, s.cancel, s.done = nil, nil, nil, nil
		s.ph.Lock()
		if s.cur != nil {
			s.cur.enter(phaseEnded)
		}
		s.cur = nil
		s.ph.Unlock()
	} else {
		n = s.stale
	}
	s.mu.Unlock()
	if done != nil {
		// Outside s.mu, so the status pages keep answering while the worker ends.
		s.join(ectx, done) //nolint:contextcheck // the daemon's base, above
	}
	var rerr error
	if n != nil {
		// Logged before the come-back, whose fabrics line (count=0) and
		// pairing codes it explains.
		began := time.Now()
		removed := 0
		if infos, err := n.FabricInfos(ectx); err == nil { //nolint:contextcheck // the daemon's base, above
			removed = len(infos)
		}
		rerr = factoryReset(n, ectx) //nolint:contextcheck // the daemon's base, above
		s.erased = n
		var stale *node.Node
		switch {
		case rerr != nil && s.base.Err() != nil:
			// The daemon stops: close stops the node inside its budget.
			stale = n
		case rerr != nil:
			sctx, scancel := context.WithTimeout(context.WithoutCancel(ectx), 10*time.Second)
			err := stopNode(n, sctx) //nolint:contextcheck // the daemon's base, above
			scancel()
			if err != nil {
				stale, rerr = n, errors.Join(rerr, fmt.Errorf("stop: %w", err))
			}
		}
		s.mu.Lock()
		s.stale = stale
		s.mu.Unlock()
		if rerr == nil && s.store != "" {
			// The hot backup's snapshot is a copy of the keys outside
			// FactoryReset's erase (go-fabric docs/guides/persistence.md,
			// "Hot backup of a running node", at v0.52.0: the host deletes
			// it).
			if err := os.Remove(nodes.SnapshotName(s.store)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				rerr = fmt.Errorf("the store's backup snapshot: %w", err)
			}
		}
		attrs := []any{slog.Int("fabrics_removed", removed), slog.Duration("elapsed", time.Since(began))}
		if rerr != nil {
			s.log.Warn("ha2fabric.node_erased", append(attrs, slog.String("error", rerr.Error()))...)
		} else {
			s.log.Info("ha2fabric.node_erased", attrs...)
		}
	}
	if s.base.Err() != nil {
		return errors.Join(rerr, errStopping)
	}
	// The new run lives on the daemon's base, as the first one, and is
	// pending when the erase returns.
	serr := s.begin(true)
	if serr != nil {
		s.notBuilt(serr, true)
	}
	return errors.Join(rerr, serr)
}

// logFabrics writes the fabrics the store holds at start — their count, and
// per fabric the index, the vendor and the label — so an empty or lost
// store is visible in the log itself and not only through the commissioning
// window it opens. With no fabric the line says what that means and how a
// store comes back. It returns the count, -1 when it cannot be read.
func logFabrics(ctx context.Context, n *node.Node, logger *slog.Logger) int {
	infos, err := n.FabricInfos(ctx)
	if err != nil {
		logger.Warn("ha2fabric.fabrics", slog.String("error", err.Error()))
		return -1
	}
	attrs := []any{slog.Int("count", len(infos))}
	for _, f := range infos {
		attrs = append(attrs, slog.Group(fmt.Sprintf("fabric_%d", f.FabricIndex),
			slog.Int("vendor_id", int(f.VendorID)), slog.String("label", f.Label)))
	}
	if len(infos) == 0 {
		attrs = append(attrs, slog.String("hint", "no controller has paired, so the commissioning window opens; a store lost with its fabrics comes back from the add-on's backup (docs/operations.md, Files)"))
	}
	logger.Info("ha2fabric.fabrics", attrs...)
	return len(infos)
}

// mdnsInterfaces are the interfaces the node's own responder is restricted
// to: config.Node configures a node.MDNSResponder; any other variant names
// none.
func mdnsInterfaces(c node.Network) []string {
	r, _ := c.MDNS.(node.MDNSResponder)
	return r.Interfaces
}

// logMDNSInterfaces writes, at start, what go-fabric's diagnosis finds
// about the configured mDNS interfaces (MDNS_INTERFACES): a name the host
// does not have, a named bridge the default filter keeps out, a named
// interface without an advertised address (Node.DiagnoseMDNS, the
// interface_* codes, at v0.19.1). Warnings carry no mDNS finding, so the
// start-up log is where an operator who set the list reads it; the web
// UI's mDNS page shows the whole diagnosis. Without the list nothing is
// written.
// openccu-loom's logMatterMDNSInterfaces (cmd/openccu-loom/daemon_matter.go,
// 5f10630f) follows this function, which was written first (6b4b19e).
func logMDNSInterfaces(n *node.Node, names []string, logger *slog.Logger) {
	if len(names) == 0 {
		return
	}
	for _, f := range n.DiagnoseMDNS() {
		if !strings.HasPrefix(f.Code, "interface_") {
			continue
		}
		logger.Warn("ha2fabric.mdns_interface", slog.String("code", f.Code), slog.String("severity", string(f.Severity)), slog.String("message", f.Message))
	}
}

// logPairing writes the pairing codes to the log (cookbook §7) only while
// the node has no fabric and opens its own window, when the codes are what
// a first controller needs. A node with a fabric, or whose fabrics could
// not be read (fabrics < 0), and one that leaves its window to the pairing
// page (onDemand), whose window gets codes of its own, log only where the
// codes are: that page. The log is also the ring behind
// go-fabric-ui's Operations port, which states that nothing it returns
// carries a passcode (fabricui/ operations.go:26-27 at v0.37.0): the codes
// reach it only before the first pairing.
func logPairing(n *node.Node, fabrics int, onDemand bool, logger *slog.Logger) {
	if fabrics != 0 {
		logger.Info("ha2fabric.pairing", slog.Int("fabrics", fabrics),
			slog.String("hint", "the node is paired, so the pairing codes are not logged; an administrator finds them, and opens a window for another controller, on the web UI's pairing page"))
		return
	}
	if onDemand {
		logger.Info("ha2fabric.pairing", slog.Int("fabrics", 0),
			slog.String("hint", "no controller has paired and the commissioning window is closed: an administrator opens it on the web UI's pairing page, which shows the codes; WINDOW_WHILE_UNPAIRED=true keeps it open instead"))
		return
	}
	payload, err := n.SetupPayload()
	if err != nil {
		logger.Warn("ha2fabric.pairing_codes", slog.String("error", err.Error()))
		return
	}
	logger.Info("ha2fabric.pairing",
		slog.String("manual_code", payload.Manual), slog.String("qr_payload", payload.QR),
		slog.String("hint", "pair from a Matter controller with the manual code or the QR code in the web UI; the commissioning window is open while no controller has paired"))
}

// close takes the bridge off the connection, ends its worker and stops the
// node, and a node an erase kept (stale); an erase running meanwhile ends
// first — its reset within eraseGrace of the daemon's stop —, and a later
// one answers errStopping. It waits for the erase until ctx ends. The node
// is listed not enabled from then on. A second call does nothing, unless a
// stop failed: then it stops what did not stop again, so a second Delete
// of a registry node retries.
func (s *served) close(ctx context.Context) error {
	if !lockBy(ctx, &s.op) {
		return fmt.Errorf("an erase or a delete still runs: %w", ctx.Err())
	}
	defer s.op.Unlock()
	if s.closed && !s.unstopped {
		return nil
	}
	retry := s.closed
	s.closed, s.unstopped = true, false
	// Before the worker's join: a primed whose Start is under way then
	// leaves the switch and the run alone, and the stop below stops its
	// node.
	s.ph.Lock()
	s.shut = true
	if s.cur != nil {
		s.cur.enter(phaseEnded)
	}
	s.ph.Unlock()
	// The status pages read under s.mu, so the join and the stops are
	// outside it.
	s.mu.Lock()
	n, stale := s.n, s.stale
	var done <-chan struct{}
	if n != nil && !retry {
		done = s.leave()
	}
	s.mu.Unlock()
	var errs []error
	if stale != nil {
		if err := stopNode(stale, ctx); err != nil {
			errs = append(errs, err)
			s.unstopped = true
		} else {
			s.mu.Lock()
			s.stale = nil
			s.mu.Unlock()
		}
	}
	if done != nil {
		s.join(ctx, done)
	}
	if n != nil {
		if err := stopNode(n, ctx); err != nil {
			errs = append(errs, err)
			s.unstopped = true
		}
	}
	return errors.Join(errs...)
}

// lockBy takes mu, or gives up when ctx ends: the stop's one deadline also
// bounds the wait for an operation that holds it.
func lockBy(ctx context.Context, mu *sync.Mutex) bool {
	t := time.NewTicker(10 * time.Millisecond)
	defer t.Stop()
	for !mu.TryLock() {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
		}
	}
	return true
}

// member is one registry node: its record and its served node, which is
// without a run while its node is not built; nil when its selection could not
// be read, for the reason in trouble, and once a delete stopped it. undeleted
// is why the delete of a node did not end, which the web UI or the next start
// repeats.
type member struct {
	rec       nodes.Node
	s         *served
	trouble   trouble
	undeleted trouble
}

// start is what the node's start ran into.
func (m *member) start() trouble {
	if m.s == nil {
		return m.trouble
	}
	return m.s.start()
}

// fleet is the daemon's [fabricui.NodeRegistry] (go-fabric-ui contract 0.6.0):
// the nodes beside the configured one, each a node of its own with its own
// store, selection and bridge, all on the daemon's one Home Assistant
// connection. A registry node begins with the daemon and in Create, pending
// until its first batch; Erase resets it and starts it again on its erased
// store; Delete stops it, removes its fabrics, its files and its record. The
// record is written before the first file and goes after the last one, and says
// what is under way (nodes.State), so the next start finishes what a power
// failure or a kill cut short.
//
// A registry node's exposure is its selection alone: its rule exposes
// nothing by itself (no Assist, no lists), so a new node serves nothing
// until the operator picks its entities — the configured lists are the
// configured node's.
type fleet struct {
	base   context.Context
	cfg    *config.Config
	client *ha.Client
	fan    *ha.Fanout
	reg    *nodes.Registry
	log    *slog.Logger

	// op serialises Create, Rename, Erase, Delete and Close; mu guards
	// the list List reads.
	op      sync.Mutex
	mu      sync.RWMutex
	members []*member
	closed  bool
	// busy is the store file a Create, Erase or Delete under way works on,
	// for the stop, which does not wait for op past its budget (working).
	busy atomic.Pointer[string]
}

// work marks store as the one the operation under way works on, until the
// returned func runs; f.op is held.
func (f *fleet) work(store string) (done func()) {
	f.busy.Store(&store)
	return func() { f.busy.Store(nil) }
}

// working is the store file of the operation under way, "" without one.
func (f *fleet) working() string {
	if p := f.busy.Load(); p != nil {
		return *p
	}
	return ""
}

// ending reports whether the daemon stops: no node is created, erased or
// deleted any more, also by a request that waited for op and got it after
// Close gave up waiting. f.op is held.
func (f *fleet) ending() bool { return f.closed || f.base.Err() != nil }

// newFleet ends the deletes that were cut short and begins every other node of
// reg on base, pending, without waiting; a node that is not built is tried
// again or off (served.notBuilt), and its reason is on the status pages.
// NODE_LIMIT bounds what the web UI creates: more nodes in the registry than it
// allows all start, with a warning.
func newFleet(base context.Context, cfg *config.Config, client *ha.Client, fan *ha.Fanout, reg *nodes.Registry, log *slog.Logger) *fleet {
	f := &fleet{base: base, cfg: cfg, client: client, fan: fan, reg: reg, log: log}
	for _, rec := range reg.Nodes() {
		m := &member{rec: rec}
		if rec.State != nodes.Deleting || f.finish(m) != nil {
			f.members = append(f.members, m)
		}
	}
	if n := reg.Len(); n > cfg.NodeLimit {
		log.Warn("ha2fabric.node_limit", slog.Int("nodes", n), slog.Int("limit", cfg.NodeLimit),
			slog.String("hint", "nodes.json holds more nodes than NODE_LIMIT allows; all of them start, and the web UI creates no more until enough are deleted"))
	}
	for _, m := range f.members {
		rec := &m.rec
		if rec.State == nodes.Deleting {
			continue
		}
		s, err := f.start(rec)
		m.s = s
		switch {
		case err == nil:
		case base.Err() != nil:
			// A stop during the start: Close stops the members that
			// began.
			log.Info("ha2fabric.stopping", slog.String("during", "start"), slog.String("node", rec.Key), slog.String("error", err.Error()))
		default:
			f.notBegun(m, err)
		}
	}
	return f
}

// notBegun records that start began no run for m: a node that was not built is
// tried again or off (served.notBuilt), one without a selection is off. m is not
// shared yet.
func (f *fleet) notBegun(m *member, err error) {
	if m.s != nil {
		m.s.notBuilt(err, false)
		return
	}
	m.trouble, _ = m.trouble.next(startFailed, err, false)
	f.log.Error("ha2fabric.node_start", slog.String("node", m.rec.Key), slog.String("listen", m.rec.Listen), slog.String("error", err.Error()),
		slog.String("hint", "the node is off; the daemon and its other nodes keep running: "+wayOut(err)))
}

// nodeLabel is a registry label as the node's NodeLabel: at most 32 bytes
// (go-fabric cluster/core/basic_information.go:609 at v0.52.0, as config's
// LABEL), cut
// at a character boundary.
func nodeLabel(label string) string {
	for len(label) > 32 {
		_, size := utf8.DecodeLastRuneInString(label)
		label = label[:len(label)-size]
	}
	return label
}

// start serves rec: the daemon's configuration with the node's listen
// address, commissioning values, label and store, its selection file. Its
// run is pending when it returns; one whose node was not built is returned
// with the error (serve), one whose selection could not be read is nil.
func (f *fleet) start(rec *nodes.Node) (*served, error) {
	c := *f.cfg
	c.Listen, c.Passcode, c.Discriminator = rec.Listen, rec.Passcode, rec.Discriminator
	c.Label = nodeLabel(rec.Label)
	c.StorePath = f.reg.Path(rec.StoreFile())
	log := f.log.With(slog.String("node", rec.Key))
	sel, err := selection.Open(f.reg.Path(rec.SelectionFile()), log)
	if err != nil {
		return nil, err
	}
	in := func() plan.Input { return plan.Effective(expose.Rule{}, sel, c.Camera, camera.DryPorts) }
	ncfg := c.Node(log)
	ncfg.BasicInformation.SerialNumber = rec.Serial
	key := rec.Key
	return serve(f.base, f.client, f.fan, ncfg, in, sel, log, func(n *node.Node) { f.built(key, n) })
}

// built brings a node that was just built and its record together: the label it
// has not taken yet is handed over, and a record that is being created holds a
// store from now on. What fails is logged and done at the next build.
func (f *fleet) built(key string, n *node.Node) {
	rec, ok := f.reg.Node(key)
	if !ok {
		return
	}
	var err error
	if rec.LabelPending {
		if err = n.SetNodeLabel(f.base, nodeLabel(rec.Label)); err == nil {
			err = f.reg.Labelled(key, rec.Label)
		}
	}
	if rec.State == nodes.Creating {
		err = errors.Join(err, f.reg.Created(key))
	}
	if err != nil {
		f.log.Warn("ha2fabric.node_record", slog.String("node", key), slog.String("error", err.Error()),
			slog.String("hint", "the node runs; its label or its record is brought up to date when it is built next"))
	}
}

// List implements [fabricui.NodeRegistry]: from memory.
func (f *fleet) List() []fabricui.NodeEntry {
	f.mu.RLock()
	defer f.mu.RUnlock()
	out := make([]fabricui.NodeEntry, 0, len(f.members))
	for _, m := range f.members {
		out = append(out, f.entry(m))
	}
	return out
}

// entry is m as the node selector and its pages see it; f.mu is held.
func (f *fleet) entry(m *member) fabricui.NodeEntry {
	e := fabricui.NodeEntry{
		Key: m.rec.Key, Label: m.rec.Label, Kind: "bridge",
		Config: &fabricui.NodeConfigView{
			Source: fabricui.NodeConfigSourceRegistry, Label: m.rec.Label,
			Listen: m.rec.Listen, Discriminator: m.rec.Discriminator,
			VendorID: f.cfg.VendorID, VendorName: config.VendorName,
			ProductID: f.cfg.ProductID, ProductName: config.ProductName,
			Store: m.rec.StoreFile(),
		},
	}
	if s := m.s; s != nil {
		// The switch, the provider and the events are the owner's, the
		// same values across pending, running and an erase, so the node
		// keeps its handler (go-fabric-ui fabricui/registry.go:172-200 at
		// v0.37.0). After a failed Start or come-back, and after close,
		// Source is nil: listed not enabled, its routes answer as without
		// a node.
		if s.listed() {
			e.Source = s.sw
		}
		e.Exposure = s.prov
		e.Reassemble = s.Resync
		e.Events = s.events
		key := m.rec.Key
		e.Erase = func(ctx context.Context) error { return f.Erase(ctx, key) }
	}
	return e
}

// errStopping answers a write while the daemon stops.
var errStopping = errors.New("the daemon is stopping")

// Create implements [fabricui.NodeRegistry]: allocate, record, begin, wait up
// to createWait for the node to run. A node still pending then —
// Home Assistant away or slow — is answered pending, never started
// without its first batch; a first Start that failed in that time rolls back,
// also for a reason that can pass: the port was free a moment ago, and whoever
// creates the node is there to try again. The record comes before the node's
// first file, so a create cut short leaves a listed node that the next start
// begins. A rollback is a delete; one that does not end leaves the node listed.
func (f *fleet) Create(ctx context.Context, spec fabricui.NodeSpec) (fabricui.NodeEntry, error) {
	f.op.Lock()
	defer f.op.Unlock()
	if f.ending() {
		return fabricui.NodeEntry{}, errStopping
	}
	if f.reg.Len() >= f.cfg.NodeLimit {
		return fabricui.NodeEntry{}, fmt.Errorf("%w: at most %d nodes beside the configured one (NODE_LIMIT)", fabricui.ErrNodeLimit, f.cfg.NodeLimit)
	}
	rec, err := f.reg.Allocate(spec.Label, nodes.Configured{Listen: f.cfg.Listen, Discriminator: f.cfg.Discriminator, TCP: f.cfg.Camera})
	if err != nil {
		return fabricui.NodeEntry{}, err
	}
	defer f.work(rec.StoreFile())()
	if err := f.reg.Add(rec); err != nil {
		return fabricui.NodeEntry{}, err
	}
	m := &member{rec: rec}
	m.s, err = f.start(&rec)
	begun := err == nil
	if begun {
		wctx, wcancel := context.WithTimeout(ctx, createWait)
		m.s.awaitStart(wctx)
		wcancel()
		err = m.s.failure()
	}
	if err != nil {
		err = fmt.Errorf("node %s: %w", rec.Key, err)
		rctx, cancel := rollbackContext(ctx)
		defer cancel()
		if _, derr := f.remove(rctx, m); derr != nil {
			if !begun && m.undeleted.err == nil {
				// Not even the delete is recorded: the node is there, as after a
				// restart.
				f.notBegun(m, err)
			}
			f.mu.Lock()
			f.members = append(f.members, m)
			f.mu.Unlock()
			return fabricui.NodeEntry{}, errors.Join(err, derr)
		}
		return fabricui.NodeEntry{}, err
	}
	f.mu.Lock()
	f.members = append(f.members, m)
	e := f.entry(m)
	f.mu.Unlock()
	f.log.Info("ha2fabric.node_created", slog.String("node", rec.Key), slog.String("listen", rec.Listen), slog.Int("discriminator", int(rec.Discriminator)))
	return e, nil
}

// find is the member of key; f.mu or f.op is held.
func (f *fleet) find(key string) *member {
	i := slices.IndexFunc(f.members, func(m *member) bool { return m.rec.Key == key })
	if i < 0 {
		return nil
	}
	return f.members[i]
}

// Rename implements [fabricui.NodeRegistry]: the label in the registry
// and the selector, then the node's own NodeLabel (served.rename), cut as
// at start (nodeLabel). A node that does not take it — it is off, or refuses —
// leaves the registry's rename standing: the record says that the label is
// still to be handed over, which the node's next build does (built). A label a
// controller writes after the node took this one stays.
func (f *fleet) Rename(ctx context.Context, key, label string) error {
	f.op.Lock()
	defer f.op.Unlock()
	if f.closed {
		return errStopping
	}
	if err := f.reg.Rename(key, label); err != nil {
		return err
	}
	f.mu.Lock()
	m := f.find(key)
	if m != nil {
		m.rec.Label = label
	}
	f.mu.Unlock()
	err := errNoNode
	if m != nil && m.s != nil {
		err = m.s.rename(ctx, nodeLabel(label))
	}
	if err == nil {
		err = f.reg.Labelled(key, label)
	}
	if err != nil {
		f.log.Warn("ha2fabric.node_renamed", slog.String("node", key), slog.String("error", err.Error()),
			slog.String("hint", "the web UI has the new name; the node gets it when it starts next"))
		return nil
	}
	f.log.Info("ha2fabric.node_renamed", slog.String("node", key))
	return nil
}

// Delete implements [fabricui.NodeRegistry], finally: the record says that the
// node leaves, then a running node leaves every fabric it holds
// (node.RemoveFabric: the Leave event, the sessions and subscriptions go, so
// the controllers lose it), stops, and its store, selection and record are
// removed. Without the first write nothing of the node changes. A node whose
// stop fails, or a file that cannot be removed, leaves the node listed, not
// enabled, for a second Delete or the next start: a node that did not stop
// keeps its files and its place in the fleet, whose Close stops it again. A stop
// of the daemon gives a delete under way eraseGrace, as an erase.
func (f *fleet) Delete(ctx context.Context, key string) error {
	f.op.Lock()
	defer f.op.Unlock()
	if f.ending() {
		return errStopping
	}
	m := f.find(key)
	if m == nil {
		return fmt.Errorf("%w: %s", nodes.ErrNotFound, key)
	}
	defer f.work(m.rec.StoreFile())()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer graceful(f.base, cancel)() //nolint:contextcheck // the daemon's stop starts the grace
	left, err := f.remove(ctx, m)
	if err != nil {
		return fmt.Errorf("node %s: %w", key, err)
	}
	f.mu.Lock()
	f.members = slices.DeleteFunc(f.members, func(x *member) bool { return x == m })
	f.mu.Unlock()
	f.log.Info("ha2fabric.node_deleted", slog.String("node", key), slog.Int("fabrics_removed", left))
	return nil
}

// remove takes m away, its record first and last, and answers how many fabrics
// it left. f.op is held.
func (f *fleet) remove(ctx context.Context, m *member) (left int, err error) {
	if err := f.reg.Delete(m.rec.Key); err != nil {
		return 0, err
	}
	if s := m.s; s != nil {
		// A node that does not run cannot tell its controllers: they keep a
		// bridge that no longer answers.
		if n := s.runningNode(); n != nil {
			left = leave(ctx, n, f.log.With(slog.String("node", m.rec.Key)))
		}
		if err := s.close(ctx); err != nil {
			f.log.Warn("ha2fabric.node_stop", slog.String("node", m.rec.Key), slog.String("error", err.Error()),
				slog.String("hint", "the node is kept, listed not enabled; delete it again"))
			err = fmt.Errorf("stop: %w", err)
			f.stays(m, err)
			return left, err
		}
		// An exposure apply that took the node before the delete writes no
		// selection file after its removal.
		s.sel.Close()
		f.mu.Lock()
		m.s = nil
		f.mu.Unlock()
	}
	return left, f.clear(m)
}

// clear removes the files of a node that does not run, and its record.
func (f *fleet) clear(m *member) error {
	err := f.reg.RemoveFiles(&m.rec)
	if err == nil {
		err = f.reg.Remove(m.rec.Key)
	}
	if err != nil {
		f.stays(m, err)
	}
	return err
}

// stays records why m's delete did not end.
func (f *fleet) stays(m *member, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m.undeleted, _ = m.undeleted.next(startFailed, err, false)
}

// finish ends, at the start, the delete of m that was cut short.
func (f *fleet) finish(m *member) error {
	if err := f.clear(m); err != nil {
		f.log.Error("ha2fabric.node_delete", slog.String("node", m.rec.Key), slog.String("error", err.Error()),
			slog.String("hint", "the node was being deleted and something of it stays; it does not start: "+undeletedHint))
		return err
	}
	f.log.Warn("ha2fabric.node_deleted", slog.String("node", m.rec.Key),
		slog.String("hint", "its delete was cut short and is finished now; a controller that still lists the bridge has to remove it there"))
	return nil
}

// undeletedHint is what to do about a delete that did not end.
const undeletedHint = "delete it again in the web UI, or restart the daemon, which tries it again"

// Erase is a registry node's Erase (fabricui.NodeEntry.Erase): served's
// erase on the member of key.
func (f *fleet) Erase(ctx context.Context, key string) error {
	f.op.Lock()
	defer f.op.Unlock()
	if f.ending() {
		return errStopping
	}
	f.mu.RLock()
	m := f.find(key)
	f.mu.RUnlock()
	if m == nil {
		return fmt.Errorf("%w: %s", nodes.ErrNotFound, key)
	}
	if m.s == nil {
		return fmt.Errorf("node %s: not started", key)
	}
	defer f.work(m.rec.StoreFile())()
	return m.s.erase(ctx)
}

// Warnings are every registry node's findings, each message under its
// key: a registry node's handler reports the default's Warnings
// (go-fabric-ui fabricui/handler.go:682-693 at v0.37.0), so every status page
// shows them.
func (f *fleet) Warnings(ctx context.Context) []fabricui.Warning {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []fabricui.Warning
	for _, m := range f.members {
		var of []fabricui.Warning
		if t := m.undeleted; t.err != nil {
			of = []fabricui.Warning{{Code: warningNodeDeleteUnfinished, Message: "the node was not deleted completely: " + t.err.Error() + "; " + undeletedHint, Since: t.since}}
		} else if m.s != nil {
			of = m.s.Warnings(ctx)
		} else if t := m.trouble; t.err != nil {
			of = []fabricui.Warning{{Code: warningNodeStartFailed, Message: "the node did not start: " + t.err.Error() + "; " + wayOut(t.err), Since: t.since}}
		}
		for _, w := range of {
			w.Message = "node " + m.rec.Key + ": " + w.Message
			out = append(out, w)
		}
	}
	return out
}

// Discards is the sum of every registry node's [served.Discards]; a
// deleted node's leave with it.
func (f *fleet) Discards() uint64 {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var n uint64
	for _, m := range f.members {
		if m.s != nil {
			n += m.s.Discards()
		}
	}
	return n
}

// leave removes every fabric of n and returns how many it removed.
func leave(ctx context.Context, n *node.Node, log *slog.Logger) int {
	infos, err := n.FabricInfos(ctx)
	if err != nil {
		log.Warn("ha2fabric.node_fabrics", slog.String("error", err.Error()))
		return 0
	}
	removed := 0
	for _, fi := range infos {
		if err := n.RemoveFabric(ctx, fi.FabricIndex); err != nil {
			log.Warn("ha2fabric.node_remove_fabric", slog.Int("fabric_index", int(fi.FabricIndex)), slog.String("error", err.Error()))
			continue
		}
		removed++
	}
	return removed
}

// down names the registry nodes that do not run, for /healthz.
func (f *fleet) down() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	var out []string
	for _, m := range f.members {
		t := m.start()
		if d := t.down(); d != "" {
			out = append(out, "node "+m.rec.Key+": "+d)
		}
	}
	return out
}

// Close stops every registry node, in parallel, until ctx ends; Create,
// Rename and Delete fail after it. The node a Create, Erase or Delete under
// way works on is stopped once that ends, which the daemon's stop cuts short
// (graceful); the others do not wait for it. base has ended, so no further
// operation begins.
func (f *fleet) Close(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	closed := map[*served]bool{}
	stop := func(s *served, attrs ...any) {
		if s == nil || closed[s] {
			return
		}
		closed[s] = true
		wg.Go(func() {
			if err := s.close(ctx); err != nil {
				f.log.Warn("ha2fabric.node_stop", append(attrs, slog.String("error", err.Error()))...)
			}
		})
	}
	members := func(but string) {
		f.mu.RLock()
		defer f.mu.RUnlock()
		for _, m := range f.members {
			if but == "" || m.rec.StoreFile() != but {
				stop(m.s, slog.String("node", m.rec.Key))
			}
		}
	}
	if !f.op.TryLock() {
		if busy := f.working(); busy != "" {
			members(busy)
		}
		if !lockBy(ctx, &f.op) {
			f.log.Warn("ha2fabric.node_stop", slog.String("error", "a create, rename, erase or delete still runs: "+ctx.Err().Error()))
			return
		}
	}
	defer f.op.Unlock()
	f.closed = true
	members("")
}
