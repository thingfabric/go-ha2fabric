// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package plan is the bridge's pure core. A snapshot of Home Assistant and
// the effective exposure rule ([Input]) become the candidates' verdicts
// and the device groups go-hamapping plans ([Assess], [Dry],
// [Candidates]); the groups the reconciler serves and the ones it is to
// serve become one batch of operations ([Diff]).
//
// Pure means: every function is a function of its arguments, nothing is
// started and nothing is stored. go-hamapping's Map is called here, its
// Build never, and no go-fabric node is reached (internal/arch holds
// that); internal/bridge reconciles a node with what this package
// decides.
package plan

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	gfsurface "thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/surface"
	"thingfabric.dev/go-ha2fabric/internal/text"
)

// Verdict is one candidate entity's line of the plan an operator reads:
// whether the exposure rule takes it and why, and go-hamapping's verdict.
type Verdict struct {
	EntityID     string `json:"entity_id"`
	Name         string `json:"name,omitempty"`
	Device       string `json:"device,omitempty"`
	Exposed      bool   `json:"exposed"`
	ExposeReason string `json:"expose_reason"`
	// Source is the exposure rule's layer that decided (expose.Source…).
	Source string `json:"source"`
	// Labels are the names of the entity's and its device's labels.
	Labels     []string                `json:"labels,omitempty"`
	Row        string                  `json:"row,omitempty"`
	State      string                  `json:"state,omitempty"`
	Reason     string                  `json:"reason,omitempty"`
	DeviceType datatype.DeviceTypeID   `json:"device_type,omitempty"`
	Endpoint   datatype.EndpointNumber `json:"endpoint,omitempty"`
	// Full is go-hamapping's verdict in full (with the clusters), as the
	// web UI shows it.
	Full contract.EligibilityVerdict `json:"-"`
	// NoState is an entity the rule exposes and that is left out only
	// because it has no state: its first state is a reason to sync.
	NoState bool `json:"-"`
}

// Group is one Home Assistant device's exposed entities, ready for
// go-hamapping: the device, its entities in entity id order, their
// registry entries, descriptions and web UI names by entity id, and the
// signature that any change of them moves.
type Group struct {
	Key      string
	Device   *model.Device
	Entities []model.Entity
	Regs     map[string]*ha.EntityEntry
	Descs    map[string]string
	Names    map[string]string
	Sig      string
}

// Describe is the description entity id of g would have with state st:
// a result other than g.Descs[id] means a new plan for the device.
func (g *Group) Describe(id string, st *ha.State, unit string) string {
	return Describe(adapt.Entity(adapt.Input{EntityID: id, Registry: g.Regs[id], State: st, Device: g.Device, TemperatureUnit: unit, Name: g.Names[id]}))
}

// CameraOff is the verdict of an exposed camera while the camera option
// is off.
const CameraOff = "the camera option is off (CAMERA, add-on option camera)"

// The expose reasons of an entity a snapshot cannot judge: its registry
// entry, or its device's, did not decode (ha.Snapshot.Skipped), so its
// hidden_by, disabled_by and labels are unknown.
const (
	UnreadEntity = "its entity registry entry could not be read; not exposed until it can (ha.entry_skipped)"
	UnreadDevice = "its device registry entry could not be read; not exposed until it can (ha.entry_skipped)"
)

// Check refuses a snapshot the rule cannot be applied to: a label registry
// entry that did not decode while the rule names labels, which would leave
// a label value unresolved — an exclude label excluding nothing.
func Check(s *ha.Snapshot, in Input) error {
	if len(s.Skipped.Labels) > 0 && len(in.Rule.IncludeLabels)+len(in.Rule.ExcludeLabels) > 0 {
		return fmt.Errorf("config/label_registry/list: %d entries could not be read (ha.entry_skipped) while INCLUDE_LABELS or EXCLUDE_LABELS name labels; the sync waits for a list that reads", len(s.Skipped.Labels))
	}
	return nil
}

// isCamera reports whether an entity id is of the camera domain.
func isCamera(id string) bool { return strings.HasPrefix(id, "camera.") }

// Labels is the snapshot's labels as the exposure rule resolves them.
func Labels(s *ha.Snapshot) expose.Labels {
	out := make(expose.Labels, len(s.Labels))
	for _, l := range s.Labels {
		out[l.LabelID] = l.Name
	}
	return out
}

// Assess applies the exposure rule and groups the exposed entities by
// device: the candidates' verdicts (go-hamapping's verdict left to the
// caller) and the devices to plan. A candidate is every entity with a
// state or a registry entry. Without in.Cameras, an exposed camera is not
// planned; its verdict is unmappable with [CameraOff].
func Assess(s *ha.Snapshot, in Input) ([]Verdict, []*Group) {
	in = in.On(s)
	reg, devs := registries(s)
	areas := map[string]string{}
	for _, a := range s.Areas {
		areas[a.AreaID] = a.Name
	}
	states := statesByID(s)
	unit := s.Config.TemperatureUnit()
	names := in.Names
	groups := map[string]*Group{}
	var keys []string
	verdicts := decide(s, in, reg, devs, states)
	for i := range verdicts {
		v := &verdicts[i]
		id := v.EntityID
		r, st := reg[id], states[id]
		if !v.Exposed {
			continue
		}
		if !in.Cameras && isCamera(id) {
			v.unmappable(CameraOff)
			continue
		}
		// A state over ha.MaxStateBytes came without the attributes its
		// description is read from: mapped, it would be another device type.
		if st.Oversized > 0 {
			v.unmappable(OversizedReason(st.Oversized))
			continue
		}
		var md *model.Device
		var key string
		if r != nil && r.DeviceID != "" && devs[r.DeviceID] != nil {
			md = adapt.Device(devs[r.DeviceID], areas)
		} else {
			name, _ := st.Attributes["friendly_name"].(string)
			if name == "" {
				name = id
			}
			md = adapt.OwnDevice(id, name)
		}
		key = md.UID()
		v.Device = md.Name.Default
		g := groups[key]
		if g == nil {
			g = &Group{Key: key, Device: md, Descs: map[string]string{}, Regs: map[string]*ha.EntityEntry{}, Names: map[string]string{}}
			groups[key] = g
			keys = append(keys, key)
		}
		ent := adapt.Entity(adapt.Input{EntityID: id, Registry: r, State: st, Device: md, TemperatureUnit: unit, Name: names[id]})
		g.Entities = append(g.Entities, ent)
		g.Regs[id] = r
		if names[id] != "" {
			g.Names[id] = names[id]
		}
		g.Descs[id] = Describe(ent)
	}
	out := make([]*Group, 0, len(keys))
	for _, k := range keys {
		g := groups[k]
		dev, _ := json.Marshal(g.Device)
		// One builder, grown once: concatenation copied the whole signature per
		// entity, quadratic in a device's entities.
		n := len(dev)
		for _, e := range g.Entities {
			n += 2 + len(e.Key()) + len(g.Descs[e.Key()])
		}
		var sig strings.Builder
		sig.Grow(n)
		sig.Write(dev)
		for _, e := range g.Entities {
			sig.WriteString("|")
			sig.WriteString(e.Key())
			sig.WriteString("=")
			sig.WriteString(g.Descs[e.Key()])
		}
		g.Sig = sig.String()
		out = append(out, g)
	}
	return verdicts, out
}

// Decide is the rule's decision alone for each entity of s, by entity id:
// [Assess]'s verdicts before anything is mapped.
func Decide(s *ha.Snapshot, in Input) map[string]Verdict {
	reg, devs := registries(s)
	vs := decide(s, in.On(s), reg, devs, statesByID(s))
	out := make(map[string]Verdict, len(vs))
	for i := range vs {
		out[vs[i].EntityID] = vs[i]
	}
	return out
}

func statesByID(s *ha.Snapshot) map[string]*ha.State {
	out := make(map[string]*ha.State, len(s.States))
	for i := range s.States {
		out[s.States[i].EntityID] = &s.States[i]
	}
	return out
}

// decide is the rule's decision for every candidate of s, in order.
func decide(s *ha.Snapshot, in Input, reg map[string]*ha.EntityEntry, devs map[string]*ha.DeviceEntry, states map[string]*ha.State) []Verdict {
	unreadEnt := map[string]bool{}
	for _, id := range s.Skipped.Entities {
		unreadEnt[id] = true
	}
	unreadDev := map[string]bool{}
	for _, id := range s.Skipped.Devices {
		unreadDev[id] = true
	}
	labels := Labels(s)
	order := candidates(s)
	verdicts := make([]Verdict, 0, len(order))
	for _, id := range order {
		r, st := reg[id], states[id]
		e := ruleEntity(s, id, r, devs)
		d := in.Rule.Decide(e, labels)
		v := Verdict{EntityID: id, Exposed: d.Exposed, ExposeReason: text.Clean(d.Reason), Source: d.Source}
		for _, l := range e.Labels {
			if n := labels[l]; n != "" {
				v.Labels = append(v.Labels, text.Clean(n))
			} else {
				v.Labels = append(v.Labels, l)
			}
		}
		if r != nil && r.DeviceID != "" && devs[r.DeviceID] != nil {
			v.Device = deviceName(devs[r.DeviceID])
		}
		if st != nil {
			name, _ := st.Attributes["friendly_name"].(string)
			v.Name = text.Clean(name)
		}
		if d.Exposed && st == nil {
			v.Exposed, v.NoState, v.ExposeReason = false, true, v.ExposeReason+"; no state yet"
		}
		switch {
		case unreadEnt[id]:
			v.Exposed, v.NoState, v.ExposeReason = false, false, UnreadEntity
		case r != nil && unreadDev[r.DeviceID]:
			v.Exposed, v.NoState, v.ExposeReason = false, false, UnreadDevice
		}
		verdicts = append(verdicts, v)
	}
	return verdicts
}

// unmappable makes v unmappable before go-hamapping for reason: the
// summary and the full verdict, which the web UI reads, both carry it.
func (v *Verdict) unmappable(reason string) {
	v.State, v.Reason = contract.EligibilityUnmappable.String(), reason
	v.Full = contract.EligibilityVerdict{State: contract.EligibilityUnmappable, Reason: reason}
}

// Describe is an entity's description as a comparable string: a change
// means a new plan for its device.
func Describe(e model.Entity) string {
	b, _ := json.Marshal(struct {
		P string
		D *model.Description
	}{string(e.Platform()), e.Desc()})
	return string(b)
}

// OversizedReason is the verdict reason of an exposed entity whose state
// of n bytes came without its attributes: over ha.MaxStateBytes, or among
// states too large altogether. The entity is unmappable until a whole state.
func OversizedReason(n int) string {
	if n <= ha.MaxStateBytes {
		return fmt.Sprintf("state of %d bytes among states that are too large altogether (ha.state_oversized names them): its attributes were dropped, so it is not mapped until they shrink", n)
	}
	return fmt.Sprintf("state over %d KiB (%d bytes): its attributes were dropped, so it is not mapped until a state under the cap", ha.MaxStateBytes>>10, n)
}

// MergeVerdicts merges go-hamapping's verdicts mv — of every planned
// group, in one call, since each one indexes all candidates — into the
// candidates'.
func MergeVerdicts(verdicts []Verdict, mv []hamapping.Verdict) {
	idx := map[string]int{}
	for i := range verdicts {
		idx[verdicts[i].EntityID] = i
	}
	for _, m := range mv {
		i, ok := idx[m.Key]
		if !ok {
			continue
		}
		verdicts[i].Row, verdicts[i].State, verdicts[i].Reason, verdicts[i].DeviceType = m.Row, m.State.String(), m.Reason, m.DeviceType
		verdicts[i].Full = m.EligibilityVerdict
	}
}

// deviceName is a registry device's name: the user's over the
// integration's (adapt.Device).
func deviceName(d *ha.DeviceEntry) string {
	if d.NameByUser != "" {
		return text.Clean(d.NameByUser)
	}
	return text.Clean(d.Name)
}

// registries are the snapshot's entity and device entries by id.
func registries(s *ha.Snapshot) (reg map[string]*ha.EntityEntry, devs map[string]*ha.DeviceEntry) {
	reg = make(map[string]*ha.EntityEntry, len(s.Entities))
	for i := range s.Entities {
		reg[s.Entities[i].EntityID] = &s.Entities[i]
	}
	devs = make(map[string]*ha.DeviceEntry, len(s.Devices))
	for i := range s.Devices {
		devs[s.Devices[i].ID] = &s.Devices[i]
	}
	return reg, devs
}

// ruleEntity is what the exposure rule reads about entity id, whose
// registry entry is r (nil without one).
func ruleEntity(s *ha.Snapshot, id string, r *ha.EntityEntry, devs map[string]*ha.DeviceEntry) expose.Entity {
	e := expose.Entity{EntityID: id, Registered: r != nil, ExposedToAssist: s.Exposed.Entities[id][ha.AssistantConversation]}
	if r == nil {
		return e
	}
	e.DisabledBy, e.HiddenBy = r.DisabledBy, r.HiddenBy
	e.Labels = slices.Clone(r.Labels)
	if dev := devs[r.DeviceID]; dev != nil {
		for _, l := range dev.Labels {
			if !slices.Contains(e.Labels, l) {
				e.Labels = append(e.Labels, l)
			}
		}
	}
	return e
}

// MapOptions are go-hamapping's options for one device: the stable key
// of an entity is its registry entry id (helpers/entity_registry.py:
// 286-288 at 2026.12.2), which a rename of the entity id keeps
// (:2150-2160, :2210),
// so a renamed entity keeps its endpoint number. An entity without a
// registry entry keeps go-hamapping's default, its entity id.
//
// names are the web UI's name overrides: an overridden entity's node label
// is the name as typed, without the device name (hamapping.Options.Name,
// verbatim): a name typed in a UI is final. ports is handed through as
// Options.Ports ([Input.Ports]).
func MapOptions(regs map[string]*ha.EntityEntry, names map[string]string, ports func(model.Entity) any) hamapping.Options {
	return hamapping.Options{
		Ports: ports,
		StableKey: func(e model.Entity) string {
			if r := regs[e.Key()]; r != nil {
				return r.ID
			}
			return ""
		},
		Name: func(e model.Entity) (string, bool) {
			n := names[e.Key()]
			return n, n != ""
		},
	}
}

// mapRefused leads the verdict reason of an entity whose device
// go-hamapping's Map refused.
const mapRefused = "go-fabric refused the surface policies: "

// Map is go-hamapping's Map for entities of g, under the daemon's surface
// policies and with [MapOptions]: the one call of it. entities are
// g.Entities, or what is left of them when go-fabric refused one at the
// build. Map's only error is policies go-fabric does not accept; then the
// plan is nil and every entity is unmappable with the error as its reason.
func Map(g *Group, entities []model.Entity, ports func(model.Entity) any) (*hamapping.Plan, []hamapping.Verdict, error) {
	return mapWith(surface.Policies(), g, entities, ports)
}

func mapWith(policies gfsurface.Policies, g *Group, entities []model.Entity, ports func(model.Entity) any) (*hamapping.Plan, []hamapping.Verdict, error) {
	p, mv, err := hamapping.Map(policies, g.Device, entities, MapOptions(g.Regs, g.Names, ports))
	if err == nil {
		return p, mv, nil
	}
	mv = make([]hamapping.Verdict, len(entities))
	for i, e := range entities {
		mv[i].Key = e.Key()
		mv[i].State, mv[i].Reason = contract.EligibilityUnmappable, mapRefused+err.Error()
	}
	return nil, mv, err
}

// Dry is the plan without a node: what --dump-plan prints and the web
// UI's preview shows. Every exposed group goes through go-hamapping's Map
// with in.Ports; nothing is built.
func Dry(s *ha.Snapshot, in Input) []Verdict {
	verdicts, groups := Assess(s, in)
	var all []hamapping.Verdict
	for _, g := range groups {
		_, mv, _ := Map(g, g.Entities, in.Ports) // an error is in the verdicts
		all = append(all, mv...)
	}
	MergeVerdicts(verdicts, all)
	return verdicts
}

// Candidates is every entity's verdict as if the lists exposed it: the
// verdict the web UI shows for an entity the rule leaves out. Disabled
// and hidden entities stay out. Of in, the names, the camera option and
// the ports count; the rule does not.
func Candidates(s *ha.Snapshot, in Input) map[string]*Verdict {
	out := map[string]*Verdict{}
	vs := Dry(s, Input{Rule: expose.Rule{Include: []string{"*"}}, Names: in.On(s).Names, Cameras: in.Cameras, Ports: in.Ports})
	for i := range vs {
		out[vs[i].EntityID] = &vs[i]
	}
	return out
}

// RemovedKey is the stable key go-hamapping gives entityID's endpoint
// (hamapping.StableKey with [MapOptions]), read from s, or nil when s is
// nil or has no registry entry for it.
func RemovedKey(s *ha.Snapshot, entityID string) device.SourceKey {
	if s == nil {
		return nil
	}
	for i := range s.Entities {
		r := &s.Entities[i]
		if r.EntityID != entityID || r.ID == "" {
			continue
		}
		md := adapt.OwnDevice(entityID, "")
		for j := range s.Devices {
			if r.DeviceID != "" && s.Devices[j].ID == r.DeviceID {
				areas := map[string]string{}
				for _, a := range s.Areas {
					areas[a.AreaID] = a.Name
				}
				md = adapt.Device(&s.Devices[j], areas)
			}
		}
		regs := map[string]*ha.EntityEntry{entityID: r}
		return hamapping.StableKey(md, &model.Basic{EntityKey: entityID}, MapOptions(regs, nil, nil))
	}
	return nil
}
