// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package exposure is the web UI's exposure provider and warnings
// (go-fabric-ui's fabricui.ExposureProvider and Options.Warnings) on the
// bridge's read model: every candidate entity of the last sync with
// go-hamapping's verdict, whether the rule exposes it and which layer
// decided; a change is an override in the node's [selection.Store], and a
// preview is plan.Dry with the change applied. It decides nothing of its
// own: the verdicts are internal/plan's, the sync internal/bridge's.
package exposure

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	fabricui "thingfabric.dev/go-fabric-ui/fabricui"
	"thingfabric.dev/go-fabric/contract"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
	"thingfabric.dev/go-ha2fabric/internal/selection"
	"thingfabric.dev/go-ha2fabric/internal/text"
)

// Model is the read model the provider shows: the last sync's;
// *bridge.Bridge is the daemon's.
type Model interface {
	View() bridge.View
}

// Options configure a [Provider].
type Options struct {
	// Input is the node's plan input, the same closure its bridge gets:
	// the provider reads the current names and previews on it.
	Input func() plan.Input
	// Selection is the node's overrides store, which Apply writes; nil
	// refuses Apply.
	Selection *selection.Store
	// Logger is the provider's logger; nil is slog.Default().
	Logger *slog.Logger
}

// Provider is the web UI's selection over one node's bridge
// (go-fabric-ui docs/provider.md at v0.37.0). The handler calls the
// bridge's Resync (fabricui.Options.Reassemble) after every apply, so the
// endpoints follow before the response.
type Provider struct {
	m    Model
	opts Options
	log  *slog.Logger
}

// New returns the provider over m.
func New(m Model, opts Options) *Provider {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Provider{m: m, opts: opts, log: log}
}

var _ fabricui.ExposureProvider = (*Provider)(nil)

// The item fields: the schema's columns and the fixed filters.
const (
	fieldEntityID = "entity_id"
	fieldName     = "name"
	fieldDomain   = "domain"
	fieldDevice   = "device"
	fieldArea     = "area"
	fieldLabels   = "labels"
	fieldAssist   = "assist"
	fieldPlatform = "platform"
	fieldVerdict  = "verdict"
	fieldSource   = "source"
)

var schema = fabricui.Schema{
	Columns: []fabricui.Column{
		{Key: fieldEntityID, Label: "Entity"},
		{Key: fieldName, Label: "Name"},
		{Key: fieldDomain, Label: "Domain", Filter: true},
		{Key: fieldDevice, Label: "Device"},
		{Key: fieldArea, Label: "Area", Filter: true},
		// Multi: an entity's labels are a list (Item.Lists); the UI filters by one
		// label, not by the combination (go-fabric-ui v0.1.1, list fields v0.1.3).
		{Key: fieldLabels, Label: "Labels", Filter: true, Multi: true},
		{Key: fieldAssist, Label: "Exposed to Assist"},
		{Key: fieldPlatform, Label: "Integration"},
	},
	Groups: true,
	Filters: []fabricui.Filter{
		{Field: fieldVerdict, Label: "Verdict", Options: []fabricui.FilterOption{
			{Value: contract.EligibilityMappable.String(), Label: "Mappable"},
			{Value: contract.EligibilityPartial.String(), Label: "Partially mappable"},
			{Value: contract.EligibilityUnmappable.String(), Label: "Unmappable"},
		}},
		{Field: fieldSource, Label: "Decided by", Options: []fabricui.FilterOption{
			{Value: expose.SourceAssist, Label: "Assist"},
			{Value: expose.SourceInclude, Label: "Include list"},
			{Value: expose.SourceLabel, Label: "Label"},
			{Value: expose.SourceExclude, Label: "Exclude list"},
			{Value: expose.SourceOverrideOn, Label: "Turned on here"},
			{Value: expose.SourceOverrideOff, Label: "Turned off here"},
			{Value: expose.SourceDisabled, Label: "Disabled in Home Assistant"},
			{Value: expose.SourceHidden, Label: "Hidden in Home Assistant"},
		}},
	},
}

// Schema implements fabricui.ExposureProvider.
func (*Provider) Schema(context.Context) (fabricui.Schema, error) { return schema, nil }

// view is the last sync as the provider reads it.
type view struct {
	snap     *ha.Snapshot
	verdicts []plan.Verdict
	all      map[string]*plan.Verdict
	reg      map[string]*ha.EntityEntry
	devs     map[string]*ha.DeviceEntry
	areas    map[string]string
	names    map[string]string
	// labelIDs are the bridge's label memory (bridge.View.LabelIDs).
	labelIDs map[string][]string
	// registry are the snapshot's registry entry ids ([plan.Registry]).
	registry map[string]string
}

func (p *Provider) view() *view {
	m := p.m.View()
	v := &view{snap: m.Snapshot, verdicts: m.Verdicts, all: m.All, labelIDs: m.LabelIDs}
	v.reg, v.devs, v.areas = map[string]*ha.EntityEntry{}, map[string]*ha.DeviceEntry{}, map[string]string{}
	if v.snap != nil {
		for i := range v.snap.Entities {
			v.reg[v.snap.Entities[i].EntityID] = &v.snap.Entities[i]
		}
		for i := range v.snap.Devices {
			v.devs[v.snap.Devices[i].ID] = &v.snap.Devices[i]
		}
		for _, a := range v.snap.Areas {
			v.areas[a.AreaID] = text.Clean(a.Name)
		}
	}
	if v.snap != nil {
		v.registry = plan.Registry(v.snap)
		in := p.input(v)
		v.names = in.Names
		v.verdicts = v.decided(in)
	}
	return v
}

// decided are the last sync's verdicts with each entity's exposure as in
// decides it now: an update is stored when Apply returns, and the page then
// lists what is stored, also while no sync can follow. go-fabric-ui compares
// the next update of an item with it (its ExposureProvider.List, which says
// so from v0.38.0 on). An entity the sync decided otherwise shows the verdict
// it has with every entity exposed, as an entity that is off does.
func (v *view) decided(in plan.Input) []plan.Verdict {
	now := plan.Decide(v.snap, in)
	out := slices.Clone(v.verdicts)
	for i := range out {
		c := &out[i]
		d, ok := now[c.EntityID]
		if !ok || d.Exposed == c.Exposed {
			if ok {
				c.Source, c.ExposeReason = d.Source, d.ExposeReason
			}
			continue
		}
		c.Exposed, c.Source, c.ExposeReason = d.Exposed, d.Source, d.ExposeReason
		c.Full = contract.EligibilityVerdict{}
		if a := v.all[c.EntityID]; a != nil && a.Exposed {
			c.Full = a.Full
		}
	}
	return out
}

// item is one candidate as the page shows it.
func (v *view) item(c *plan.Verdict) fabricui.Item {
	id := c.EntityID
	it := fabricui.Item{Key: plan.ItemKey(v.registry, id), Name: c.Name, Group: c.Device, Enabled: c.Exposed, Source: c.Source}
	if n := v.names[id]; n != "" {
		it.Name = n
	}
	if it.Name == "" {
		it.Name = id
	}
	switch {
	case c.Exposed:
		it.Verdict = c.Full
	case v.all[id] != nil && v.all[id].Exposed:
		it.Verdict = v.all[id].Full
	default:
		// Disabled, hidden or without a state: nothing go-hamapping could
		// map now.
		var reason string
		if v.all[id] != nil {
			reason = v.all[id].ExposeReason
		}
		if reason == "" {
			reason = c.ExposeReason
		}
		it.Verdict = contract.EligibilityVerdict{State: contract.EligibilityUnmappable, Reason: reason}
	}
	var platform, area string
	if r := v.reg[id]; r != nil {
		platform, area = r.Platform, v.areas[r.AreaID]
		if d := v.devs[r.DeviceID]; d != nil && area == "" {
			area = v.areas[d.AreaID]
		}
	}
	assist := "no"
	if v.snap != nil && v.snap.Exposed.Entities[id][ha.AssistantConversation] {
		assist = "yes"
	}
	it.Fields = map[string]string{
		fieldEntityID: id, fieldName: it.Name, fieldDomain: ha.Domain(id), fieldDevice: c.Device,
		fieldArea: area, fieldLabels: strings.Join(c.Labels, ", "), fieldAssist: assist,
		fieldPlatform: platform, fieldVerdict: it.Verdict.State.String(), fieldSource: c.Source,
	}
	// The labels column is Multi: its values are a list, so a label name with
	// a comma stays one value (go-fabric-ui v0.1.3 Item.Lists). Fields keeps
	// the display string.
	it.Lists = map[string][]string{fieldLabels: append([]string{}, c.Labels...)}
	return it
}

// List implements fabricui.ExposureProvider: one item per candidate of
// the last sync, with the exposure and the name the selection has now.
func (p *Provider) List(context.Context) ([]fabricui.Item, error) {
	v := p.view()
	out := make([]fabricui.Item, 0, len(v.verdicts))
	for i := range v.verdicts {
		out = append(out, v.item(&v.verdicts[i]))
	}
	return out, nil
}

// change is an update of the entity its key names.
type change struct {
	fabricui.Update
	entity string
}

// check finds the updates' entities and refuses an update the provider cannot
// apply: of an unknown item or of one whose registry entry could not be read,
// or enabling one go-hamapping cannot map (disabled, hidden or without a state
// included). items are the current ones by entity id.
func (v *view) check(updates []fabricui.Update) (changes []change, items map[string]fabricui.Item, err error) {
	if v.snap == nil {
		return nil, nil, errors.New("bridge: Home Assistant is not read yet")
	}
	items = map[string]fabricui.Item{}
	entities := map[string]string{}
	for i := range v.verdicts {
		id := v.verdicts[i].EntityID
		items[id] = v.item(&v.verdicts[i])
		entities[items[id].Key] = id
	}
	for _, u := range updates {
		id, ok := entities[u.Key]
		if !ok {
			return nil, nil, fmt.Errorf("%w: %q", fabricui.ErrUnknownItem, u.Key)
		}
		if reg, registered := v.registry[id]; registered && reg == "" {
			return nil, nil, fmt.Errorf("%w: %q cannot be changed: %s", fabricui.ErrInvalidUpdate, id, plan.UnreadEntity)
		}
		if it := items[id]; u.Enabled && it.Verdict.State == contract.EligibilityUnmappable {
			return nil, nil, fmt.Errorf("%w: %q cannot be exposed: %s", fabricui.ErrInvalidUpdate, id, it.Verdict.Reason)
		}
		changes = append(changes, change{u, id})
	}
	return changes, items, nil
}

// input is the node's plan input as the bridge's last sync read it: with
// the overrides on the entities of its snapshot, and the label ids its label
// values resolved to before (a renamed label).
func (p *Provider) input(v *view) plan.Input {
	in := p.opts.Input().On(v.snap)
	in.Rule.LabelIDs = v.labelIDs
	return in
}

// proposed is the current input with the updates applied: each one's
// exposure as an override, and its name when it carries one.
func (p *Provider) proposed(v *view, updates []change) plan.Input {
	enabled, names := map[string]bool{}, map[string]string{}
	for _, u := range updates {
		enabled[u.entity] = u.Enabled
		if u.Name != nil {
			names[u.entity] = strings.TrimSpace(*u.Name)
		}
	}
	return p.input(v).With(enabled, names)
}

// Preview is the plan with the updates as overrides, through
// go-hamapping's Map without Build: the updated items and every item
// whose exposure or verdict the change moves (a battery that rides on
// another entity's endpoint).
func (p *Provider) Preview(_ context.Context, updates []fabricui.Update) ([]fabricui.Item, error) {
	v := p.view()
	changes, before, err := v.check(updates)
	if err != nil {
		return nil, err
	}
	in := p.proposed(v, changes)
	after := &view{snap: v.snap, verdicts: plan.Dry(v.snap, in), all: v.all, reg: v.reg, devs: v.devs, areas: v.areas, names: in.Names, registry: v.registry}
	touched := map[string]bool{}
	for _, u := range changes {
		touched[u.entity] = true
	}
	var out []fabricui.Item
	for i := range after.verdicts {
		c := &after.verdicts[i]
		it := after.item(c)
		old := before[c.EntityID]
		if touched[c.EntityID] || old.Enabled != it.Enabled || old.Verdict.State != it.Verdict.State || old.Verdict.DeviceType != it.Verdict.DeviceType {
			out = append(out, it)
		}
	}
	return out, nil
}

// Apply stores the updates as overrides. An update that asks for what
// the rule itself says about the entity (plan.OwnRule), and names nothing,
// removes the entity's override: it follows the rule again. An entity the
// rule exposes and that is off for another reason now — disabled, hidden,
// without a state — keeps an "off", which holds when that reason is gone. The endpoints follow on
// the handler's Reassemble (the bridge's Resync).
func (p *Provider) Apply(_ context.Context, updates []fabricui.Update) (int, error) {
	if p.opts.Selection == nil {
		return 0, errors.New("bridge: no selection store")
	}
	v := p.view()
	changes, _, err := v.check(updates)
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, len(changes))
	for _, u := range changes {
		ids = append(ids, u.entity)
	}
	in := p.input(v)
	plain := plan.OwnRule(v.snap, in, ids...)
	set := map[string]selection.Entry{}
	var remove []string
	for _, u := range changes {
		name := in.Names[u.entity]
		if u.Name != nil {
			name = strings.TrimSpace(*u.Name)
		}
		if u.Enabled == plain[u.entity] && name == "" {
			remove = append(remove, u.entity)
			delete(set, u.entity)
			continue
		}
		set[u.entity] = selection.Entry{Enabled: u.Enabled, Name: name}
		remove = slices.DeleteFunc(remove, func(id string) bool { return id == u.entity })
	}
	if err := p.opts.Selection.Set(v.registry, set, remove); err != nil {
		return 0, err
	}
	p.log.Info("bridge.selection_applied", "set", len(set), "removed", len(remove))
	return len(updates), nil
}

// WarningSelectionCorrupt is the web UI's code of an overrides file that
// did not parse and was moved aside at start (the log's
// selection.corrupt).
const WarningSelectionCorrupt = "selection_corrupt"

// WarningSyncFailed is the web UI's code of a sync with Home Assistant
// that keeps failing, from its retry on: Home Assistant not read (the
// log's bridge.sync_failed) or a batch go-fabric refused in part (the
// log's bridge.batch). The endpoints stay as the last sync left them.
const WarningSyncFailed = "sync_failed"

// WarningNodeEraseFailed is the web UI's code of a node that did not
// come back after an erase (the log's ha2fabric.node_lost); the daemon
// sets it, the provider never does.
const WarningNodeEraseFailed = "node_erase_failed"

// startingGrace is how long Home Assistant may take to start before the
// status page names it: a restart is no finding. This module's judgement;
// the log's bridge.waiting says it at once.
const startingGrace = 5 * time.Minute

// Warnings are the configuration's half-valid parts for the web UI's
// status (fabricui.Options.Warnings): the last sync's findings
// (plan.Warnings), each under its code since its first sighting in an unbroken
// run of syncs, a sync that keeps failing, a Home Assistant in recovery mode
// or one that does not finish its start (bridge.View.Waiting), and an overrides file that was
// recovered at start (selection.Recovery says how). The log carries the same
// findings.
func (p *Provider) Warnings(context.Context) []fabricui.Warning {
	var out []fabricui.Warning
	v := p.m.View()
	for _, w := range v.Warnings {
		out = append(out, fabricui.Warning{Code: w.Code, Message: w.Message, Since: w.Since})
	}
	if w := v.Waiting; w != nil && (w.Code != bridge.WaitStarting || time.Since(w.Since) > startingGrace) {
		out = append(out, fabricui.Warning{
			Code:    w.Code,
			Message: w.Message + "; until then every device stays and is unreachable",
			Since:   w.Since,
		})
	}
	if f := v.SyncFailure; f != nil {
		out = append(out, fabricui.Warning{
			Code:    WarningSyncFailed,
			Message: "the sync with Home Assistant keeps failing: " + f.Message + "; the endpoints stay as the last sync left them, and what failed is tried again",
			Since:   f.Since,
		})
	}
	if p.opts.Selection != nil {
		if r, ok := p.opts.Selection.Recovered(); ok {
			out = append(out, fabricui.Warning{
				Code:    WarningSelectionCorrupt,
				Message: r.Message(),
				Since:   r.At,
			})
		}
	}
	return out
}
