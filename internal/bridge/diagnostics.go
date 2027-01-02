// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"sukramj.dev/go-hamapping"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// SectionSource is the source name of the daemon's own sections of
// go-fabric's diagnostic reports ([diagreport.Section].Source).
const SectionSource = "ha2fabric"

// maxOutcomes is how many commands of an entity the record keeps.
const maxOutcomes = 8

// maxRefusedListed bounds the build refusals a composition section lists.
const maxRefusedListed = 64

// The results of an [outcome].
const (
	// resultDone: Home Assistant answered the service call.
	resultDone = "done"
	// resultFailed: the service call failed (Home Assistant refused it,
	// timed out or was not connected).
	resultFailed = "failed"
	// resultUnmapped: the command has no service call (adapt.Service).
	resultUnmapped = "unmapped"
	// resultUnserved: the entity left the bridge, or its id went to another
	// entity, while its command was queued.
	resultUnserved = "unserved"
	// resultAway: Home Assistant was not connected; no call was made.
	resultAway = "away"
	// resultUnread: Home Assistant was back after an outage and not read
	// again yet; no call was made.
	resultUnread = "unread"
	// resultExpired: the command waited longer than it may (maxAge); no
	// call was made.
	resultExpired = "expired"
	// resultQueueFull: too many commands of the entity were waiting; the
	// oldest was dropped.
	resultQueueFull = "queue-full"
)

// outcome is what became of one command go-hamapping handed the daemon. It
// holds no text of Home Assistant's or of the command's: an error message
// can echo the call's data (a number's refusal names the value), and an
// adapt error quotes the payload; both stay in the log.
type outcome struct {
	at time.Time
	// service is the call's domain.service, or the command's method when
	// no call was made; never the call's data.
	service string
	result  string
	// code is the failure's class: Home Assistant's error code, or one
	// of the daemon's own ([failureCode], [unmappedCode]).
	code string
	took time.Duration
}

// haCode is the shape of a Home Assistant error code the record keeps
// (home_assistant_error, service_validation_error, …): anything else is
// recorded as "other", so no text of an integration's rides in it.
var haCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// failureCode is the class of a failed service call.
func failureCode(err error) string {
	var he *ha.Error
	switch {
	case errors.As(err, &he):
		if haCode.MatchString(he.Code) {
			return he.Code
		}
		return "other"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ha.ErrNotConnected), errors.Is(err, ha.ErrDisconnected):
		return "not-connected"
	}
	return "error"
}

// unmappedCode is the class of a command adapt could not turn into a
// service call.
func unmappedCode(err error) string {
	if errors.Is(err, adapt.ErrCommand) {
		return "no-service"
	}
	return "error"
}

// now is the clock of the outcome record; a test replaces it.
var now = time.Now

// note records o as entity id's newest outcome. The record holds the
// entities the last sync serves; one of another entity is dropped there.
func (b *Bridge) note(id string, o outcome) {
	o.at = now()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.outcomes == nil {
		b.outcomes = map[string][]outcome{}
	}
	if len(b.outcomes) > len(b.serving)+maxOutcomes {
		// Bounded by the entities served: the record of an entity that
		// left the bridge goes.
		maps.DeleteFunc(b.outcomes, func(k string, _ []outcome) bool { _, ok := b.serving[k]; return !ok })
	}
	l := b.outcomes[id]
	if len(l) == maxOutcomes {
		l = slices.Delete(l, 0, 1)
	}
	b.outcomes[id] = append(l, o)
}

// Plans returns the go-hamapping plans whose devices the node serves
// after the last sync: go-hamapping's diagnostic sections read them
// (hamapping.DiagnosticSection). Safe from any goroutine.
func (b *Bridge) Plans() []*hamapping.Plan {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.plans)
}

// livePlans are the plans of next's groups and of the stale groups they
// keep, each once.
func livePlans(next map[string]*group) []*hamapping.Plan {
	var out []*hamapping.Plan
	seen := map[*hamapping.Plan]bool{}
	add := func(p *hamapping.Plan) {
		if p != nil && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(next)) {
		g := next[k]
		add(g.plan)
		for _, sk := range slices.Sorted(maps.Keys(g.stale)) {
			add(g.stale[sk].plan)
		}
	}
	return out
}

// RegisterDiagnostics registers the sections of n's diagnostic reports
// the bridge supplies: go-hamapping's mapping sections on the bridge's
// plans, and the daemon's own ([Bridge.DiagnosticSection]). It returns
// the function that removes them.
func (b *Bridge) RegisterDiagnostics(n *node.Node) (remove func()) {
	kinds := hamapping.DiagnosticKinds()
	removes := make([]func(), 0, len(kinds)+2)
	for _, k := range kinds {
		removes = append(removes, n.AddDiagnosticSection(k, hamapping.DiagnosticSection(k, b.Plans)))
	}
	for _, k := range []node.DiagnosticReportKind{diagreport.KindCommand, diagreport.KindComposition} {
		removes = append(removes, n.AddDiagnosticSection(k, b.DiagnosticSection(k)))
	}
	return func() {
		for _, r := range removes {
			r()
		}
	}
}

// DiagnosticSection is the source of the daemon's own sections of
// go-fabric's diagnostic reports of kind, nil for a kind it has none for:
//
//   - command: per entity on the report's endpoint (a part's endpoint
//     names its owner's), the last commands go-hamapping handed the daemon
//     and what became of each — the Home Assistant service called (or the
//     command's method when no call was made), its result, the failure's
//     class (Home Assistant's error code, never its message), how long it
//     ran. An outcome is recorded when the call returns, so a report cut
//     while a call is still running (go-fabric's own after a host failure)
//     shows the calls before it; one cut on demand afterwards shows it.
//     go-fabric sees the controller's command answered as soon as
//     go-hamapping queued it; whether Home Assistant then took it is only
//     the daemon's to tell.
//   - composition: what the daemon decided before go-hamapping maps:
//     how many entities the exposure rule took and left out, by the
//     rule's layer, and the entities go-fabric refused at the build.
//
// Entity ids sit in the attribute "entity", which go-fabric hashes in the
// public variant (and scrubs from every text); a service call's data is
// never recorded.
func (b *Bridge) DiagnosticSection(kind node.DiagnosticReportKind) node.DiagnosticSectionSource {
	switch kind {
	case diagreport.KindCommand:
		return b.commandSections
	case diagreport.KindComposition:
		return b.compositionSections
	case diagreport.KindPairing, diagreport.KindReachability, diagreport.KindOTA, diagreport.KindCamera, diagreport.KindStartup:
	}
	return nil
}

// window is how far back a command report's window reaches, on the
// report's own clock: from Command.Since to the cut (End); 0 for the
// whole record. The outcomes are stamped on the daemon's clock, so one is
// compared by its age against this span, never by its time against
// Since.
func window(r *diagreport.Report) time.Duration {
	if r.Command.Since.IsZero() || r.End.IsZero() {
		return 0
	}
	return max(r.End.Sub(r.Command.Since), time.Nanosecond)
}

// entitiesAt are the entities whose built device, or one of whose parts,
// the node serves as endpoint n — the primary first, then its riders —
// from the first plan that serves it.
func entitiesAt(plans []*hamapping.Plan, n datatype.EndpointNumber) []string {
	for _, p := range plans {
		for i := range p.Endpoints {
			e := &p.Endpoints[i]
			d := p.DeviceFor(e.Key)
			if d == nil {
				continue
			}
			hit := false
			if m, ok := d.EndpointNumber(); ok && m == n {
				hit = true
			}
			for _, part := range d.Parts() {
				if m, ok := part.EndpointNumber(); ok && m == n {
					hit = true
				}
			}
			if hit {
				return append([]string{e.Key}, e.Riders...)
			}
		}
	}
	return nil
}

func (b *Bridge) commandSections(ctx context.Context, r *diagreport.Report) []diagreport.Section {
	if r == nil || r.Command == nil || ctx.Err() != nil {
		return nil
	}
	ids := entitiesAt(b.Plans(), datatype.EndpointNumber(r.Command.Endpoint))
	if len(ids) == 0 {
		return nil
	}
	b.mu.Lock()
	rec := make(map[string][]outcome, len(ids))
	for _, id := range ids {
		rec[id] = slices.Clone(b.outcomes[id])
	}
	b.mu.Unlock()
	within := window(r)
	at := now()
	out := make([]diagreport.Section, 0, len(ids))
	for _, id := range ids {
		s := diagreport.Section{
			Source: SectionSource,
			Title:  "Home Assistant calls of endpoint " + strconv.Itoa(int(r.Command.Endpoint)),
			Attrs:  []diagreport.Attr{{Key: "entity", Value: id}},
		}
		n := 0
		for _, o := range rec[id] {
			if within > 0 && at.Sub(o.at) > within {
				continue
			}
			n++
			pre := "call." + strconv.Itoa(n) + "."
			add := func(k, v string) {
				if v != "" {
					s.Attrs = append(s.Attrs, diagreport.Attr{Key: pre + k, Value: v})
				}
			}
			add("command", o.service)
			add("result", o.result)
			add("code", o.code)
			if o.took > 0 {
				add("took", o.took.Round(time.Millisecond).String())
			}
			add("age", at.Sub(o.at).Round(time.Millisecond).String())
		}
		if n == 0 {
			s.Text = "No command of this entity reached the daemon in the report's window."
		}
		out = append(out, s)
	}
	return out
}

func (b *Bridge) compositionSections(_ context.Context, r *diagreport.Report) []diagreport.Section {
	if r == nil {
		return nil
	}
	vs := b.Plan()
	if len(vs) == 0 {
		return nil
	}
	exposed, served := 0, 0
	bySource := map[string]int{}
	var refused []plan.Verdict
	for i := range vs {
		v := &vs[i]
		if !v.Exposed {
			bySource[v.Source]++
			continue
		}
		exposed++
		if v.Endpoint != 0 {
			served++
		}
		if strings.HasPrefix(v.Reason, buildRefused) {
			refused = append(refused, *v)
		}
	}
	s := diagreport.Section{
		Source: SectionSource,
		Title:  "Exposure",
		Attrs: []diagreport.Attr{
			{Key: "candidates", Value: strconv.Itoa(len(vs))},
			{Key: "exposed", Value: strconv.Itoa(exposed)},
			{Key: "served", Value: strconv.Itoa(served)},
			{Key: "refused", Value: strconv.Itoa(len(refused))},
		},
		Text: "Candidates are the Home Assistant entities the exposure rule judged; exposed ones are handed to the mapping, " +
			"served ones hold an endpoint. not_exposed.<layer> counts the entities each layer of the rule left out.",
	}
	for _, src := range slices.Sorted(maps.Keys(bySource)) {
		s.Attrs = append(s.Attrs, diagreport.Attr{Key: "not_exposed." + src, Value: strconv.Itoa(bySource[src])})
	}
	for i := range refused {
		if i == maxRefusedListed {
			break
		}
		v := &refused[i]
		pre := "refused." + strconv.Itoa(i+1) + "."
		s.Attrs = append(s.Attrs,
			diagreport.Attr{Key: pre + "entity", Value: v.EntityID},
			diagreport.Attr{Key: pre + "reason", Value: v.Reason},
		)
	}
	return []diagreport.Section{s}
}
