// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"log/slog"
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

// queuedCommand is a controller's command waiting for its call_service,
// with the context go-hamapping's OnChange handed it.
type queuedCommand struct {
	ctx context.Context
	c   model.Command
}

// onCommand is the plans' OnChange: it runs inline in the controller's
// request, so it only queues (go-hamapping plan.go OnChange). ctx goes
// along, so the call_service runs with the request's values (the node's
// HandlerContext values, a tracing span) under the command loop's
// lifetime (requestValues).
func (b *Bridge) onCommand(ctx context.Context, c model.Command) {
	select {
	case b.cmds <- queuedCommand{ctx: ctx, c: c}:
	default:
		b.drops.cmds.drop(slog.String("entity", c.Entity.Key()))
		b.setStatus(func(s *Status) { s.CommandErrs++; s.LastCommand = "queue full" })
		b.note(c.Entity.Key(), outcome{service: c.Method, result: resultQueueFull})
		b.restore(c.Entity.Key())
	}
}

// restoreAgain is how long after a failed command its device takes Home
// Assistant's state a second time ([Bridge.restore]): long enough for the
// controller's request to have ended.
const restoreAgain = 500 * time.Millisecond

// restore carries Home Assistant's state of id onto its device again: a
// command that did not reach Home Assistant, or failed there, left the
// controller's value on the device. It does so twice. go-hamapping's OnChange
// runs after the change for a level or a setpoint, but before it for an On or
// an Off of a switch or a light and for a fan's write: the device stores the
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

// commandLoop turns each queued command into its call_service, in order.
func (b *Bridge) commandLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case q := <-b.cmds:
			b.command(requestValues(ctx, q.ctx), q.c)
		}
	}
}

func (b *Bridge) command(ctx context.Context, c model.Command) {
	id := c.Entity.Key()
	b.mu.Lock()
	// A command waits in the queue; the sync before it runs may have taken its
	// entity off the bridge.
	if !b.serving[id] {
		b.mu.Unlock()
		b.log.Warn("bridge.command_unserved", slog.String("entity", id), slog.String("hint", "the entity left the bridge while its command was queued"))
		b.setStatus(func(s *Status) { s.CommandErrs++; s.LastCommand = id + ": no longer exposed" })
		b.note(id, outcome{service: c.Method, result: resultUnserved})
		return
	}
	cur := b.states[id]
	b.mu.Unlock()
	sc, err := adapt.Service(c, cur)
	if err != nil {
		b.log.Warn("bridge.command_unmapped", slog.String("entity", id), slog.String("error", err.Error()))
		b.setStatus(func(s *Status) { s.CommandErrs++; s.LastCommand = err.Error() })
		b.note(id, outcome{service: c.Method, result: resultUnmapped, code: unmappedCode(err)})
		b.restore(id)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	started := time.Now()
	err = b.up.CallService(cctx, sc)
	if err != nil && ctx.Err() != nil {
		// The worker stops: no failure to count.
		b.log.Debug("bridge.call_service_cancelled", slog.String("call", sc.String()), slog.String("error", err.Error()))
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
