// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridge

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"sukramj.dev/go-hamapping"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/node"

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
	// resultUnserved: the entity left the bridge while its command was
	// queued.
	resultUnserved = "unserved"
	// resultQueueFull: the command queue was full; the command was
	// dropped.
	resultQueueFull = "queue-full"
)

// outcome is what became of one command go-hamapping handed the daemon.
type outcome struct {
	at      time.Time
	service string // domain.service, never the call's data
	result  string
	err     string
	took    time.Duration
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
		maps.DeleteFunc(b.outcomes, func(k string, _ []outcome) bool { return !b.serving[k] })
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
//   - command: per entity on the report's endpoint, the last commands
//     go-hamapping handed the daemon and what became of each — the Home
//     Assistant service called, its result and error, how long it ran.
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

func (b *Bridge) commandSections(_ context.Context, r *diagreport.Report) []diagreport.Section {
	if r == nil || r.Command == nil || r.Command.Endpoint == 0 {
		return nil
	}
	b.mu.Lock()
	var ids []string
	for i := range b.verdicts {
		if v := &b.verdicts[i]; v.Exposed && uint16(v.Endpoint) == r.Command.Endpoint {
			ids = append(ids, v.EntityID)
		}
	}
	rec := make(map[string][]outcome, len(ids))
	for _, id := range ids {
		rec[id] = slices.Clone(b.outcomes[id])
	}
	b.mu.Unlock()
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
			if !r.Command.Since.IsZero() && o.at.Before(r.Command.Since) {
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
			add("error", o.err)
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
