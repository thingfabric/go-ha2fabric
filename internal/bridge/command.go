// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// commandTimeout bounds one call_service; Home Assistant answers a
// service call when the service has run (websocket_api/commands.py:362-371
// at 2026.12.2, blocking=True).
const commandTimeout = 30 * time.Second

// How long after the controller's request a command may still reach Home
// Assistant (maxAge). A controller has its success when the command is queued,
// so a command that waited goes out without anyone expecting it any more. The
// figures are this module's judgement: neither Matter nor Home Assistant
// names one.
const (
	// accessAge is for what opens, moves or triggers something: a door
	// unlocked minutes after the request opens for whoever stands there then.
	accessAge = 10 * time.Second
	// commandAge is for every other command: as long as the one call before
	// it may take.
	commandAge = commandTimeout
)

// maxAge is how old the command of sc may be when it is sent, 0 for any
// age. What locks, shuts off or stops has no limit: late, it still leaves
// the entity as the controller was told it is, and dropped it would leave
// a door open.
func maxAge(sc ha.ServiceCall) time.Duration {
	switch sc.Domain + "." + sc.Service {
	case "lock.lock", "valve.close_valve", "cover.stop_cover", "cover.stop_cover_tilt":
		return 0
	}
	switch sc.Domain {
	case "lock", "cover", "valve", "button", "script", "scene", "automation":
		return accessAge
	}
	return commandAge
}

// maxWaiting is how many commands of one entity wait behind the one that
// runs. Those that set something replace each other ([lane.supersede]), so
// only commands that count, toggle or trigger, or settings of different kinds
// in turn, can fill it. This module's
// judgement: a button held for a few seconds.
const maxWaiting = 16

// queuedCommand is a controller's command waiting for its call_service.
type queuedCommand struct {
	// ctx is the context go-hamapping's OnChange handed the bridge.
	ctx context.Context
	c   model.Command
	// sets is what the command sets of its entity (adapt.Sets).
	sets []string
	// reg is the registry entry id of the entity the endpoint was built
	// for, empty for an entity without an entry: the entity id alone may
	// belong to another entity when the command runs.
	reg string
	// at is when the controller's request arrived.
	at time.Time
	// n numbers the commands ([lanes].newest).
	n uint64
}

// lane is one entity's commands: at most one call runs, and a stop beside it.
type lane struct {
	waiting []queuedCommand
	// stop is the stop that waits for the one before it; no other command
	// starts while there is one.
	stop *queuedCommand
	// running and stopping are the calls in flight.
	running, stopping bool
}

// idle reports a lane with nothing to do.
func (l *lane) idle() bool {
	return len(l.waiting) == 0 && l.stop == nil && !l.running && !l.stopping
}

// next takes the command that may start now: a stop beside whatever runs,
// any other one when nothing runs, so none overtakes a stop asked for
// before it.
func (l *lane) next() (q queuedCommand, stop, ok bool) {
	switch {
	case l.stop != nil && !l.stopping:
		q, l.stop, l.stopping = *l.stop, nil, true
		return q, true, true
	case l.stop == nil && !l.stopping && !l.running && len(l.waiting) > 0:
		q = l.waiting[0]
		l.waiting = slices.Delete(l.waiting, 0, 1)
		l.running = true
		return q, false, true
	}
	return q, false, false
}

// supersede takes out the waiting commands q leaves nothing of, and returns
// them: the last ones, as far back as they set only what q sets. One before a
// command of another kind stays, since that command may depend on it or change
// what it means: a climate's setpoint is the heating or the cooling one by the
// mode it is set in.
func (l *lane) supersede(q queuedCommand) []queuedCommand {
	i := len(l.waiting)
	for i > 0 && covers(q.sets, l.waiting[i-1].sets) {
		i--
	}
	gone := slices.Clone(l.waiting[i:])
	l.waiting = slices.Delete(l.waiting, i, len(l.waiting))
	return gone
}

// covers reports whether a command that sets later leaves nothing of one that
// sets earlier; a command that sets nothing has an effect of its own.
func covers(later, earlier []string) bool {
	return len(earlier) > 0 && !slices.ContainsFunc(earlier, func(s string) bool { return !slices.Contains(later, s) })
}

// overflow takes one command out of a full lane: the oldest that sets
// nothing, since what an entity was set to is what the controller shows.
func (l *lane) overflow() queuedCommand {
	i := max(slices.IndexFunc(l.waiting, func(w queuedCommand) bool { return len(w.sets) == 0 }), 0)
	q := l.waiting[i]
	l.waiting = slices.Delete(l.waiting, i, i+1)
	return q
}

// left takes everything that waits.
func (l *lane) left() []queuedCommand {
	out := l.waiting
	if l.stop != nil {
		out = append(out, *l.stop)
	}
	l.waiting, l.stop = nil, nil
	return out
}

// lanes are the commands by entity id. An entity's commands run one after
// the other in their order, but for a cover's stop, which does not wait for
// the movement it ends; an entity whose service hangs holds up no other: at
// most two call_service are pending per entity, and Home Assistant runs the
// calls of one connection side by side (websocket_api/commands.py:355-374,
// decorators.py:31-51 at 2026.12.2, a task per command).
type lanes struct {
	mu sync.Mutex
	// ctx is the bridge's run; nil before it and after it, when no
	// goroutine starts.
	ctx context.Context
	// ended says that the run is over: a command that comes now is never
	// sent.
	ended bool
	wg    sync.WaitGroup
	lane  map[string]*lane
	n     uint64
	// newest is the number of each entity's newest command.
	newest map[string]uint64
}

// add queues q for entity id; false once the run has ended. gone are the waiting commands that q makes
// pointless; full reports that oldest went for want of room.
func (l *lanes) add(id string, q queuedCommand, run func(context.Context, queuedCommand)) (gone []queuedCommand, oldest queuedCommand, full, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended {
		return nil, oldest, false, false
	}
	if l.lane == nil {
		l.lane, l.newest = map[string]*lane{}, map[string]uint64{}
	}
	e := l.lane[id]
	if e == nil {
		e = &lane{}
		l.lane[id] = e
	}
	l.n++
	q.n = l.n
	l.newest[id] = q.n
	if adapt.Stops(q.c) {
		gone = e.left()
		e.stop = &q
	} else {
		gone = e.supersede(q)
		if len(e.waiting) >= maxWaiting {
			oldest, full = e.overflow(), true
		}
		e.waiting = append(e.waiting, q)
	}
	l.start(id, e, run)
	return gone, oldest, full, true
}

// start runs what may start of entity id's lane e, each call on a goroutine
// of its own; the end of a call starts the next. Called with mu held.
func (l *lanes) start(id string, e *lane, run func(context.Context, queuedCommand)) {
	if l.ctx == nil || l.ctx.Err() != nil {
		return
	}
	ctx := l.ctx
	for {
		q, stop, ok := e.next()
		if !ok {
			break
		}
		l.wg.Go(func() {
			run(ctx, q)
			l.mu.Lock()
			defer l.mu.Unlock()
			if stop {
				e.stopping = false
			} else {
				e.running = false
			}
			l.start(id, e, run) //nolint:contextcheck // l.ctx is ctx while the run lasts, nil after it
		})
	}
	if e.idle() {
		delete(l.lane, id)
	}
}

// isNewest reports whether q is still its entity's newest command, and
// forgets it then.
func (l *lanes) isNewest(id string, q queuedCommand) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.newest[id] != q.n {
		return false
	}
	delete(l.newest, id)
	return true
}

// end ends the run: no call starts any more. It returns when the last call
// has ended, with the commands by entity id that were never sent.
func (l *lanes) end() map[string][]queuedCommand {
	l.mu.Lock()
	l.ctx, l.ended = nil, true
	l.mu.Unlock()
	l.wg.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string][]queuedCommand{}
	for id, e := range l.lane {
		if left := e.left(); len(left) > 0 {
			out[id] = left
		}
	}
	l.lane = nil
	return out
}

// commandLoop runs the entities' commands until ctx ends, and returns when
// the last call has.
func (b *Bridge) commandLoop(ctx context.Context) {
	l := &b.cmds
	l.mu.Lock()
	l.ctx = ctx
	for id, e := range l.lane {
		l.start(id, e, b.command) //nolint:contextcheck // l.ctx is ctx, set above
	}
	l.mu.Unlock()
	<-ctx.Done()
	left := l.end()
	for _, id := range slices.Sorted(maps.Keys(left)) {
		b.unsent(id, left[id])
	}
}

// unsent logs the commands of entity id that a stop, an erase or a delete of
// the node left unsent: the controller had its success for them.
func (b *Bridge) unsent(id string, left []queuedCommand) {
	b.mu.Lock()
	cur := b.states[id]
	b.mu.Unlock()
	var services []string
	for i := range left {
		name := left[i].c.Method
		if sc, err := adapt.Service(left[i].c, cur); err == nil {
			name = sc.Domain + "." + sc.Service
		}
		if !slices.Contains(services, name) {
			services = append(services, name)
		}
	}
	b.log.Warn("bridge.commands_unsent", slog.String("entity", id), slog.Int("commands", len(left)), slog.String("services", strings.Join(services, ", ")),
		slog.String("hint", "the node stopped before these commands were sent to Home Assistant"))
}

// onCommand is the OnChange of the plan of regs: it runs inline in the
// controller's request, so it only queues (go-hamapping plan.go OnChange). Its
// error is the controller's answer, FAILURE, to a command that cannot reach
// Home Assistant as things stand ([Bridge.refusal]).
// ctx goes along, so the call_service runs with the request's values (the
// node's HandlerContext values, a tracing span) under the command loop's
// lifetime (requestValues).
func (b *Bridge) onCommand(regs map[string]*ha.EntityEntry) func(context.Context, model.Command) error {
	return func(ctx context.Context, c model.Command) error {
		id := c.Entity.Key()
		q := queuedCommand{ctx: ctx, c: c, sets: adapt.Sets(c), reg: registryID(regs, id), at: time.Now()}
		if reason, result, _ := b.refusal(id, q); reason != "" {
			b.drops.refused.drop(slog.String("entity", id), slog.String("reason", reason))
			b.refused(id, c, reason, result)
			return errors.New("bridge: " + reason)
		}
		gone, oldest, full, ok := b.cmds.add(id, q, b.command) //nolint:contextcheck // the command runs under the run's context with the request's values (requestValues)
		if !ok {
			b.unsent(id, []queuedCommand{q})
			return errEnded
		}
		if len(gone) > 0 {
			b.log.Debug("bridge.command_superseded", slog.String("entity", id), slog.Int("commands", len(gone)))
		}
		if full {
			b.drops.cmds.drop(slog.String("entity", id))
			b.setStatus(func(s *Status) { s.CommandErrs++; s.LastCommand = "queue full" })
			b.note(id, outcome{service: oldest.c.Method, result: resultQueueFull})
		}
		return nil
	}
}

// refused counts and records a command that [Bridge.refusal] keeps from Home
// Assistant, and carries the entity's state onto its device again.
func (b *Bridge) refused(id string, c model.Command, reason, result string) {
	b.setStatus(func(s *Status) { s.CommandErrs++; s.LastCommand = id + ": " + reason })
	b.note(id, outcome{service: c.Method, result: result})
	b.restore(id)
}

// registryID is the id of entity id's registry entry in regs, or "".
func registryID(regs map[string]*ha.EntityEntry, id string) string {
	if r := regs[id]; r != nil {
		return r.ID
	}
	return ""
}

// restoreAgain is how long after a failed command its device takes Home
// Assistant's state a second time ([Bridge.restore]): long enough for the
// controller's request to have ended.
const restoreAgain = 500 * time.Millisecond

// restore carries Home Assistant's state of id onto its device again: a
// command that did not reach Home Assistant, or failed there, left the
// controller's value on the device. It does so twice. go-hamapping's OnChange
// runs after the change for a level, but before it for an On or an Off of a
// switch or a light, a colour, a setpoint and a fan's write: the device stores the
// controller's value when OnChange has returned, over a state applied until
// then, so a command that fails at once needs the second time. A newer command
// that succeeded in between can be shown undone until Home Assistant reports
// its state. A full queue leaves a sync owed instead, which applies every
// state. While Home Assistant is away (the command failed for want of a
// connection), or back but not read again (Bridge.outage), the held state
// is the one before the outage: applied, it would make the device
// reachable again and give an event entity back its earlier value as the
// baseline, so a timestamp moved during the outage would fire a late
// press. The unavailable state is applied instead, as unreachable does.
func (b *Bridge) restore(id string) {
	b.enqueueRestore(id)
	time.AfterFunc(restoreAgain, func() { b.enqueueRestore(id) })
}

func (b *Bridge) enqueueRestore(id string) {
	b.enqueue(func(ctx context.Context) {
		g := b.owner[id]
		switch {
		case g == nil:
		case b.down || b.outage.Load() || !b.up.Connected():
			b.applyDown(ctx, g, id)
		default:
			b.apply(ctx, g, id)
		}
	})
}

// onDiscard is the plans' OnDiscard: a controller's command the row
// answered with the cluster's success and the entity has no action for
// (an Off on a scene's plug, a Toggle of a mute). It is logged, so a
// controller's "done" that changed nothing can be traced (#51); nothing
// is called.
func (b *Bridge) onDiscard(ctx context.Context, d hamapping.Discard) {
	b.log.InfoContext(ctx, "bridge.command_discarded", slog.String("entity", d.Entity.Key()), slog.String("cluster", d.Cluster), slog.String("command", d.Command))
	b.setStatus(func(s *Status) { s.Discards++ })
}

// refusal is why a command does not reach Home Assistant, empty when it
// may: the reason for the status, and the outcome's result. It is asked when
// the command comes and again when its turn has come.
func (b *Bridge) refusal(id string, q queuedCommand) (reason, result string, cur *ha.State) {
	connected := b.up.Connected()
	b.mu.Lock()
	defer b.mu.Unlock()
	reg, served := b.serving[id]
	switch {
	case !connected:
		return "Home Assistant is not connected", resultAway, nil
	case !served || reg != q.reg:
		// The command waited; a sync before it ran took its entity off the
		// bridge, or serves another entity under the same id.
		return "no longer exposed", resultUnserved, nil
	case b.servedGone != b.gone || b.outage.Load():
		// Back after an outage and not read again: what is exposed may have
		// changed meanwhile.
		return "Home Assistant is not read again yet", resultUnread, nil
	case b.moved[id] != 0:
		// The registry named the id in a change of an entity's id, and the
		// sync that follows has not run: the id may be another entity's.
		return "the entity id changed hands", resultUnserved, nil
	}
	return "", "", b.states[id]
}

// command runs one queued command: the call_service it stands for, while
// its entity is still the one served and the command is not too old
// (maxAge).
func (b *Bridge) command(run context.Context, q queuedCommand) {
	ctx, c := requestValues(run, q.ctx), q.c
	id := c.Entity.Key()
	reason, result, cur := b.refusal(id, q)
	if reason != "" {
		b.log.Warn("bridge.command_unserved", slog.String("entity", id), slog.String("reason", reason))
		b.refused(id, c, reason, result)
		return
	}
	sc, err := adapt.Service(c, cur)
	if err != nil {
		b.log.Warn("bridge.command_unmapped", slog.String("entity", id), slog.String("error", err.Error()))
		b.setStatus(func(s *Status) { s.CommandErrs++; s.LastCommand = err.Error() })
		b.note(id, outcome{service: c.Method, result: resultUnmapped, code: unmappedCode(err)})
		b.restore(id)
		return
	}
	if age := maxAge(sc); age > 0 {
		sc.NotAfter = q.at.Add(age)
	}
	cctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	started := time.Now()
	if !sc.NotAfter.IsZero() && started.After(sc.NotAfter) {
		err = ha.ErrExpired
	} else {
		err = b.up.CallService(cctx, sc)
	}
	if err != nil && ctx.Err() != nil {
		// The worker stops: no failure to count.
		b.log.Debug("bridge.call_service_cancelled", slog.String("call", sc.String()), slog.String("error", err.Error()))
		return
	}
	if errors.Is(err, ha.ErrExpired) {
		waited := time.Since(q.at).Round(time.Millisecond)
		b.log.Warn("bridge.command_expired", slog.String("call", sc.String()), slog.Duration("waited", waited), slog.Duration("max", maxAge(sc)), slog.String("error", err.Error()),
			slog.String("hint", "the entity's earlier commands took too long, or Home Assistant did not answer; the command was not sent, and the device shows Home Assistant's state again"))
		b.setStatus(func(s *Status) { s.CommandErrs++; s.LastCommand = sc.String() + ": expired" })
		b.note(id, outcome{service: sc.Domain + "." + sc.Service, result: resultExpired})
		b.restore(id)
		return
	}
	b.setStatus(func(s *Status) {
		s.Commands++
		if err != nil {
			s.CommandErrs++
			s.LastCommand = sc.String() + ": " + err.Error()
		}
	})
	o := outcome{service: sc.Domain + "." + sc.Service, result: resultDone, took: time.Since(started)}
	if err != nil {
		o.result, o.code = resultFailed, failureCode(err)
	}
	b.note(id, o)
	if err != nil {
		b.log.Warn("bridge.call_service_failed", slog.String("call", sc.String()), slog.String("error", err.Error()))
		// The controller already saw its change applied; Home Assistant's
		// state is the truth, so it is carried onto the device again.
		b.restore(id)
		return
	}
	b.log.Debug("bridge.call_service", slog.String("call", sc.String()))
	b.confirm(id, q)
}

// DefaultConfirm is how long after a call_service that succeeded the
// device takes Home Assistant's state again ([Bridge.confirm]): this
// module's judgement, long enough for a device to report what it did.
const DefaultConfirm = 10 * time.Second

// confirm carries Home Assistant's state of id onto its device some time
// after a command that succeeded, unless a newer command of the entity came
// meanwhile, whose own confirmation follows. Home Assistant answers a service
// call that changed nothing — the device did not react, the integration
// swallowed the error — with success too, and sends no state_changed then:
// the device would serve the controller's value until the entity's next
// change. A state that did change is applied already, and once more is no
// change. An entity that reports later than this shows its earlier state in
// between, as Home Assistant itself does.
func (b *Bridge) confirm(id string, q queuedCommand) {
	time.AfterFunc(b.opts.confirm, func() {
		if b.cmds.isNewest(id, q) {
			b.enqueueRestore(id)
		}
	})
}

// requestValues is run with the values of req: its Done, Err and
// Deadline stay run's, so the command loop's end, not the controller's
// finished request, ends a queued call_service, as before the request's
// context went along. A key req does not carry is looked up in run.
func requestValues(run, req context.Context) context.Context {
	if req == nil {
		return run
	}
	return valuesFrom{Context: run, req: req}
}

type valuesFrom struct {
	context.Context
	req context.Context
}

func (v valuesFrom) Value(key any) any {
	if x := v.req.Value(key); x != nil {
		return x
	}
	return v.Context.Value(key)
}

var _ ha.Handler = (*Bridge)(nil)
