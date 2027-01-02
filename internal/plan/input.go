// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package plan

import (
	"fmt"
	"maps"
	"slices"

	"sukramj.dev/go-hamqtt/model"

	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// Input is what every assessment takes besides the snapshot: the
// effective exposure rule, the web UI's names, the camera option and
// the camera ports.
type Input struct {
	// Rule is the configured rule.
	Rule expose.Rule
	// Overrides are the web UI's overrides; nil is none, or that they are
	// in the rule and in Names already ([Input.On]).
	Overrides Overrides
	// Names are the web UI's name overrides by entity id; nil is none.
	Names map[string]string
	// Cameras is the camera option (config.Config.Camera). Off, Assess
	// gives an exposed camera the verdict CameraOff and plans it not.
	Cameras bool
	// Ports is go-hamapping's Options.Ports (go-hamapping plan.go:189-201
	// at v0.23.0): a camera entity's host object, asked once per entity
	// during Map. The composition root sets camera.DryPorts for
	// --dump-plan and the web UI's previews; the bridge maps with its
	// live hosts. MapOptions hands it through unchanged.
	Ports func(model.Entity) any
	// Own are the identities of the entities without a device ([OwnFrom]).
	// They name endpoints only: a plan without a node has none.
	Own Own
}

// Overrides are the web UI's overrides; *selection.Store implements it.
type Overrides interface {
	// Choices are the overrides by the entity ids of registry ([Registry]):
	// each overridden entity's exposure and each named entity's name.
	Choices(registry map[string]string) (enabled map[string]bool, names map[string]string)
	// Follow takes over what registry says about the overrides' entities: a
	// renamed one's entity id.
	Follow(registry map[string]string)
}

// Effective is the configured rule with the overrides o, which take the place
// of the rule's own Overrides and of the names once a snapshot says which
// entities they are for ([Input.On]). A nil o is none, and the rule's own
// Overrides stay; pass a literal nil, not a nil *selection.Store, which an
// interface does not hold as nil.
func Effective(rule expose.Rule, o Overrides, cameras bool, ports func(model.Entity) any) Input {
	return Input{Rule: rule, Overrides: o, Cameras: cameras, Ports: ports}
}

// On is in for snapshot s: its overrides by the entity ids of s, in the
// rule's Overrides and the names. An input without Overrides is itself.
func (in Input) On(s *ha.Snapshot) Input {
	if in.Overrides != nil {
		in.Rule.Overrides, in.Names = in.Overrides.Choices(Registry(s))
		in.Overrides = nil
	}
	return in
}

// Registry is the ids of the snapshot's registry entries by entity id; empty
// for an entry that did not decode. An entity without an entry is not in it.
func Registry(s *ha.Snapshot) map[string]string {
	out := make(map[string]string, len(s.Entities)+len(s.Skipped.Entities))
	for i := range s.Entities {
		out[s.Entities[i].EntityID] = s.Entities[i].ID
	}
	for _, id := range s.Skipped.Entities {
		out[id] = ""
	}
	return out
}

// ItemKey is the web UI's key of entity id: its registry entry's id, which a
// rename keeps, or the entity id of one without an entry. A page loaded before
// a rename then still means the same entity.
func ItemKey(registry map[string]string, id string) string {
	if reg := registry[id]; reg != "" {
		return reg
	}
	return id
}

// With is in, after [Input.On], with the proposed overrides on top: enabled into the rule's
// Overrides, names into the names. Neither of in's maps is written.
func (in Input) With(enabled map[string]bool, names map[string]string) Input {
	out := in.clone()
	maps.Copy(out.Rule.Overrides, enabled)
	maps.Copy(out.Names, names)
	return out
}

// clone is in with maps of its own.
func (in Input) clone() Input {
	out := in
	out.Rule.Overrides = maps.Clone(in.Rule.Overrides)
	if out.Rule.Overrides == nil {
		out.Rule.Overrides = map[string]bool{}
	}
	out.Names = maps.Clone(in.Names)
	if out.Names == nil {
		out.Names = map[string]string{}
	}
	return out
}

// The codes of a [Warning].
const (
	// WarnLabelUnresolved: a label value names no Home Assistant label, or
	// follows one that was renamed.
	WarnLabelUnresolved = "label_unresolved"
	// WarnLabelAmbiguous: an exclude label value can name several labels.
	WarnLabelAmbiguous = "label_ambiguous"
	// WarnExcludeUnmatched: an EXCLUDE entry matches no entity.
	WarnExcludeUnmatched = "exclude_unmatched"
	// WarnPatternNotNegated: an INCLUDE or EXCLUDE pattern has a class that
	// looks negated ("[!a]") and is not.
	WarnPatternNotNegated = "pattern_not_negated"
)

// Warning is one finding of the configuration against what Home Assistant
// holds.
type Warning struct{ Code, Message string }

// Warnings are the input's findings against the snapshot: each label value
// that names no Home Assistant label, which is used as a label_id and
// matches once such a label exists (an exclude label then excludes
// nothing); each value that follows the label it named before a rename
// (expose.Rule.LabelIDs); each exclude label that can name several labels;
// each exclude pattern that matches no entity; and each pattern with a class
// that looks negated and is not. nil is none.
func Warnings(in Input, s *ha.Snapshot) []Warning {
	labels := Labels(s)
	var out []Warning
	add := func(code, format string, args ...any) { out = append(out, Warning{code, fmt.Sprintf(format, args...)}) }
	for _, v := range in.Rule.Unresolved(labels) {
		if in.Rule.Excludes(v) {
			add(WarnLabelUnresolved, "exclude label %q names no Home Assistant label; it excludes nothing now, and matches a label with that id once one exists", v)
			continue
		}
		add(WarnLabelUnresolved, "label %q names no Home Assistant label; it matches a label with that id once one exists", v)
	}
	followed := in.Rule.Followed(labels)
	for _, v := range slices.Sorted(maps.Keys(followed)) {
		id := followed[v]
		add(WarnLabelUnresolved, "label %q names no Home Assistant label now; it follows the label id %q it named before (now named %q) until this daemon restarts: configure the id or the new name", v, id, labels[id])
	}
	ambiguous := in.Rule.Ambiguous(labels)
	for _, v := range slices.Sorted(maps.Keys(ambiguous)) {
		add(WarnLabelAmbiguous, "exclude label %q can name the labels with the ids %q; each of them excludes: configure the id of the one that is meant", v, ambiguous[v])
	}
	if len(in.Rule.Exclude) > 0 {
		for _, p := range in.Rule.Unmatched(candidates(s)) {
			add(WarnExcludeUnmatched, "EXCLUDE entry %q matches no entity; it excludes nothing now", p)
		}
	}
	for _, p := range in.Rule.ShellNegated() {
		add(WarnPatternNotNegated, "the pattern %q does not negate with \"!\": its class matches the characters it lists; to match every other character write [^a], not [!a]", p)
	}
	return out
}

// candidates are the entity ids of s: every entity with a state or a
// registry entry, one that did not decode included, sorted.
func candidates(s *ha.Snapshot) []string {
	ids := make([]string, 0, len(s.States)+len(s.Entities)+len(s.Skipped.Entities))
	for i := range s.States {
		ids = append(ids, s.States[i].EntityID)
	}
	for i := range s.Entities {
		ids = append(ids, s.Entities[i].EntityID)
	}
	ids = append(ids, s.Skipped.Entities...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

// OwnRule is what the configured rule itself says about each entity of ids
// (expose.Rule.Own): without the web UI's overrides, and whether or not the
// entity is disabled, hidden, or without a state now.
func OwnRule(s *ha.Snapshot, in Input, ids ...string) map[string]bool {
	reg, devs := registries(s)
	labels := Labels(s)
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = in.Rule.Own(ruleEntity(s, id, reg[id], devs), labels)
	}
	return out
}
