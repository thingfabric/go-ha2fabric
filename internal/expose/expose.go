// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package expose is the daemon's exposure rule (CONCEPT.md, Exposure):
// which Home Assistant entities are candidates for the bridge.
//
// An entity is exposed when it is exposed to Assist ("conversation") in
// homeassistant/expose_entity/list, or named in the include list (entity
// ids or globs) or carries an include label, and it is not named in the
// exclude list and carries no exclude label; a disabled or hidden
// registry entry never is. An override the web UI stored sits above the
// lists and below disabled and hidden. The daemon never writes Home
// Assistant's exposure settings.
//
// A label value matches a Home Assistant label by its name,
// case-insensitively, else as its label_id; an entity's labels are its own
// and its device's. An exclude value that can name several labels excludes
// by each of them.
package expose

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
)

// Rule is the configured rule.
type Rule struct {
	// Assist follows Home Assistant's "expose to Assist" setting.
	Assist bool
	// Include and Exclude are entity ids or globs (path.Match syntax,
	// "light.*", "sensor.*_temperature"), in either case: Home Assistant's
	// entity ids are lower-case (homeassistant/core.py:186-204 at 2026.12.2).
	Include, Exclude []string
	// IncludeLabels and ExcludeLabels are Home Assistant labels, by name
	// or label_id ([Labels.Resolve]).
	IncludeLabels, ExcludeLabels []string
	// Overrides are the web UI's per-entity choices, by entity id: true
	// exposes, false hides, absent leaves the entity to the lists.
	Overrides map[string]bool
	// LabelIDs are the label ids the label values resolved to before, by
	// value ([Rule.Resolutions] of an earlier registry; the bridge keeps
	// them from sync to sync). A value that names no label now follows
	// its id while a label with that id exists: Home Assistant keeps a
	// label's label_id when it is renamed, so a rename neither lifts an
	// exclusion nor drops an inclusion configured by the label's name.
	LabelIDs map[string][]string
}

// Entity is what the rule reads about one entity.
type Entity struct {
	EntityID string
	// Registered is whether the entity has a registry entry.
	Registered bool
	// DisabledBy and HiddenBy are the registry entry's
	// (homeassistant/helpers/entity_registry.py:140-147, :172-176 at 2026.12.2).
	DisabledBy, HiddenBy string
	// ExposedToAssist is the entity's Assist exposure from
	// homeassistant/expose_entity/list.
	ExposedToAssist bool
	// Labels are the label ids of the entity's registry entry and of its
	// device's (helpers/entity_registry.py:289, helpers/device_registry.py:639).
	Labels []string
}

// Sources say which layer of the rule decided ([Decision].Source).
const (
	SourceDisabled    = "disabled"
	SourceHidden      = "hidden"
	SourceOverrideOn  = "override:on"
	SourceOverrideOff = "override:off"
	SourceExclude     = "rule:exclude"
	SourceInclude     = "rule:include"
	SourceLabel       = "rule:label"
	SourceAssist      = "rule:assist"
)

// Decision is the rule's verdict with a reason an operator reads and the
// layer that decided.
type Decision struct {
	Exposed bool
	Reason  string
	Source  string
}

// Labels is the label registry: label_id to name
// (config/label_registry/list).
type Labels map[string]string

// Resolve is the label_id a configured value names: the label whose name
// equals it case-insensitively, else the label whose id it is. known is
// false when neither exists; id is then the value as given, so a label
// created later matches by that id. home-assistant-matter-hub makes a slug
// of an unknown name instead (docs/by_design.md, Unresolved label names).
func (l Labels) Resolve(value string) (id string, known bool) {
	value = strings.TrimSpace(value)
	for _, k := range slices.Sorted(maps.Keys(l)) {
		if strings.EqualFold(l[k], value) {
			return k, true
		}
	}
	_, known = l[value]
	return value, known
}

// name is a label's display name: the registry's, else the id.
func (l Labels) name(id string) string {
	if n := l[id]; n != "" {
		return n
	}
	return id
}

// Validate refuses a malformed pattern.
func (r Rule) Validate() error {
	for _, p := range append(append([]string(nil), r.Include...), r.Exclude...) {
		if _, err := path.Match(p, ""); err != nil {
			return fmt.Errorf("pattern %q: %w", p, err)
		}
	}
	return nil
}

// ShellNegated are the patterns with a class negated the shell's way
// ("[!a]"), includes first: path.Match negates with "^" and reads the "!" as
// one of the characters the class matches, so such a pattern matches the
// opposite of what it looks like.
func (r Rule) ShellNegated() []string {
	var out []string
	for _, p := range append(append([]string(nil), r.Include...), r.Exclude...) {
		if strings.Contains(p, "[!") && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// resolve is the label id value names in l ([Labels.Resolve]), else an
// id it resolved to before ([Rule.LabelIDs]) while l still has that
// label; followed says the second.
func (r Rule) resolve(value string, l Labels) (id string, known, followed bool) {
	if id, known = l.Resolve(value); known {
		return id, true, false
	}
	for _, prev := range r.LabelIDs[strings.TrimSpace(value)] {
		if _, live := l[prev]; live {
			return prev, true, true
		}
	}
	return id, false, false
}

// resolveAll is every label id value can name in l: the labels whose name
// equals it, the label whose id it is, and those it resolved to before while
// l still has them.
func (r Rule) resolveAll(value string, l Labels) []string {
	value = strings.TrimSpace(value)
	var out []string
	add := func(id string) {
		if _, live := l[id]; live && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if id, known, _ := r.resolve(value, l); known {
		add(id)
	}
	for _, k := range slices.Sorted(maps.Keys(l)) {
		if strings.EqualFold(l[k], value) {
			add(k)
		}
	}
	add(value)
	for _, prev := range r.LabelIDs[value] {
		add(prev)
	}
	return out
}

// values are the rule's non-empty label values, includes first.
func (r Rule) values() []string {
	var out []string
	for _, v := range append(append([]string(nil), r.IncludeLabels...), r.ExcludeLabels...) {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

// Unresolved are the rule's label values that name no label of l and
// follow no earlier one ([Rule.LabelIDs]): a warning for the operator,
// not an error (a label may be created later).
func (r Rule) Unresolved(l Labels) []string {
	var out []string
	for _, v := range r.values() {
		if _, ok, _ := r.resolve(v, l); !ok {
			out = append(out, v)
		}
	}
	return out
}

// Followed are the rule's label values that name no label of l now and
// follow the label id they named before, by value: a renamed label.
func (r Rule) Followed(l Labels) map[string]string {
	out := map[string]string{}
	for _, v := range r.values() {
		if id, _, followed := r.resolve(v, l); followed {
			out[v] = id
		}
	}
	return out
}

// Ambiguous are the rule's exclude label values that can name more than one
// label of l, with those labels' ids: each of them excludes.
func (r Rule) Ambiguous(l Labels) map[string][]string {
	out := map[string][]string{}
	for _, v := range r.ExcludeLabels {
		if ids := r.resolveAll(v, l); strings.TrimSpace(v) != "" && len(ids) > 1 {
			out[v] = ids
		}
	}
	return out
}

// Resolutions are the label ids the rule's label values can name in l, by
// trimmed value, the one in force first, followed ones included: the next
// [Rule.LabelIDs].
func (r Rule) Resolutions(l Labels) map[string][]string {
	out := map[string][]string{}
	for _, v := range r.values() {
		if ids := r.resolveAll(v, l); len(ids) > 0 {
			out[strings.TrimSpace(v)] = ids
		}
	}
	return out
}

// Unmatched are the rule's exclude patterns that match none of ids: a typo,
// or an entity that is gone.
func (r Rule) Unmatched(ids []string) []string {
	var out []string
	for _, p := range r.Exclude {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if !slices.ContainsFunc(ids, func(id string) bool { _, ok := match([]string{p}, id); return ok }) {
			out = append(out, p)
		}
	}
	return out
}

// Own is what the rule itself says about e: without the overrides, and
// whether or not Home Assistant disabled or hid the entity.
func (r Rule) Own(e Entity, l Labels) bool {
	r.Overrides = nil
	e.DisabledBy, e.HiddenBy = "", ""
	return r.Decide(e, l).Exposed
}

// Excludes says whether value is one of the rule's exclude labels.
func (r Rule) Excludes(value string) bool { return slices.Contains(r.ExcludeLabels, value) }

// Decide applies the rule to one entity: disabled, hidden, the override,
// exclude (ids, globs, labels), include (ids, globs, labels), Assist.
func (r Rule) Decide(e Entity, l Labels) Decision {
	switch {
	case e.DisabledBy != "":
		return Decision{Reason: "disabled in Home Assistant (by " + e.DisabledBy + ")", Source: SourceDisabled}
	case e.HiddenBy != "":
		return Decision{Reason: "hidden in Home Assistant (by " + e.HiddenBy + ")", Source: SourceHidden}
	}
	if on, ok := r.Overrides[e.EntityID]; ok {
		if on {
			return Decision{Exposed: true, Reason: "turned on in the web UI", Source: SourceOverrideOn}
		}
		return Decision{Reason: "turned off in the web UI", Source: SourceOverrideOff}
	}
	if p, ok := match(r.Exclude, e.EntityID); ok {
		return Decision{Reason: "excluded by " + p, Source: SourceExclude}
	}
	if id, ok := r.excluded(e.Labels, l); ok {
		return Decision{Reason: "excluded by label '" + l.name(id) + "'", Source: SourceExclude}
	}
	if p, ok := match(r.Include, e.EntityID); ok {
		return Decision{Exposed: true, Reason: "included by " + p, Source: SourceInclude}
	}
	if id, ok := r.label(r.IncludeLabels, e.Labels, l); ok {
		return Decision{Exposed: true, Reason: "included by label '" + l.name(id) + "'", Source: SourceLabel}
	}
	if r.Assist && e.ExposedToAssist {
		return Decision{Exposed: true, Reason: "exposed to Assist", Source: SourceAssist}
	}
	if r.Assist {
		return Decision{Reason: "not exposed to Assist and not included", Source: SourceAssist}
	}
	return Decision{Reason: "not included (Assist exposure is not followed)", Source: SourceInclude}
}

// label is the first configured value whose label the entity carries.
func (r Rule) label(values, carried []string, l Labels) (string, bool) {
	for _, v := range values {
		if strings.TrimSpace(v) == "" {
			continue
		}
		if id, _, _ := r.resolve(v, l); slices.Contains(carried, id) {
			return id, true
		}
	}
	return "", false
}

// excluded is a label the entity carries that an exclude value can name; a
// value that names no label counts as an id.
func (r Rule) excluded(carried []string, l Labels) (string, bool) {
	for _, v := range r.ExcludeLabels {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		for _, id := range append(r.resolveAll(v, l), v) {
			if slices.Contains(carried, id) {
				return id, true
			}
		}
	}
	return "", false
}

func match(patterns []string, id string) (string, bool) {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		low := strings.ToLower(p)
		if low == id {
			return p, true
		}
		if ok, _ := path.Match(low, id); ok {
			return p, true
		}
	}
	return "", false
}

// Split reads a comma- or whitespace-separated list.
func Split(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
	out := f[:0]
	for _, x := range f {
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}
