// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package plan

import (
	"slices"
	"strings"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// Own is the identity of the device of each registered entity that has no
// Home Assistant device — a script, a scene, a helper —, by registry entry
// id. Such an entity is a device of its own (adapt.OwnDevice), whose identity
// leads its endpoint's stable key, and the key names the endpoint's number
// and its UniqueID: the identity must not change while the entity lives.
//
// A new entity's identity is its registry entry id. One the store already
// holds a key for keeps that key's identity ([OwnFrom]): a store of a version
// up to 0.22.0 names the entity id the entity had when it was served, and no
// endpoint moves for it. An entity that is not in Own is new.
type Own map[string]string

// identity is the identity of the device of entity id, whose registry entry
// is r: of one without an entry its entity id, the only id it has.
func (o Own) identity(id string, r *ha.EntityEntry) string {
	if r == nil || r.ID == "" {
		return id
	}
	if was := o[r.ID]; was != "" {
		return was
	}
	return r.ID
}

// StoredKey is a stable key the node holds an endpoint number for.
type StoredKey struct {
	Key device.SourceKey
	// Number is the endpoint number stored for a key no endpoint serves.
	Number datatype.EndpointNumber
	// Served is a key an endpoint of the node serves.
	Served bool
}

// Gone is a stable key whose stored number is to be freed, and the entity it
// was for.
type Gone struct {
	Entity string
	Key    device.SourceKey
}

// OwnFrom reads the identities of s's registered entities without a device
// from the keys the node holds, and names the keys no entity of them uses any
// more: a version up to 0.22.0 left one behind at each rename. Of several
// keys of one entity the served one counts, then the one with the entity's
// present entity id, which is what those versions served it under, then the
// one with the highest number, the last one given out; the store does not
// say which one a controller saw last.
func OwnFrom(s *ha.Snapshot, stored []StoredKey) (own Own, stale []Gone) {
	type candidate struct {
		StoredKey
		ownKeyParts
	}
	held := map[string][]candidate{}
	for _, k := range stored {
		if p, ok := splitOwnKey(k.Key.String()); ok {
			held[p.registryID] = append(held[p.registryID], candidate{k, p})
		}
	}
	own = Own{}
	if len(held) == 0 {
		return own, nil
	}
	_, devs := registries(s)
	for i := range s.Entities {
		r := &s.Entities[i]
		ks := held[r.ID]
		if r.ID == "" || len(ks) == 0 || onDevice(r, devs) {
			continue
		}
		rank := func(c candidate) int {
			switch {
			case c.Served:
				return 3
			case c.identity == r.EntityID:
				return 2
			case !c.part:
				return 1
			}
			return 0
		}
		best := slices.MaxFunc(ks, func(x, y candidate) int {
			if d := rank(x) - rank(y); d != 0 {
				return d
			}
			return int(x.Number) - int(y.Number)
		})
		own[r.ID] = best.identity
		for _, k := range ks {
			if k.identity != best.identity {
				stale = append(stale, Gone{Entity: r.EntityID, Key: k.Key})
			}
		}
	}
	return own, stale
}

// ownKeyParts is a stable key of an entity without a device, taken apart.
type ownKeyParts struct {
	identity, registryID string
	// part is a part of the entity's endpoint.
	part bool
}

// splitOwnKey takes the stable key of an entity without a device apart
// ([ownKey]): its device's identity, a "/", and the registry entry id, which
// a part's key follows with "#" and a number
// (go-hamapping plan.go:706 at v0.21.0). None of them holds a "/" or
// a "#".
func splitOwnKey(key string) (p ownKeyParts, ok bool) {
	rest, ok := strings.CutPrefix(key, adapt.NamespaceEntity+":")
	if !ok {
		return p, false
	}
	p.identity, rest, ok = strings.Cut(rest, "/")
	p.registryID, _, p.part = strings.Cut(rest, "#")
	return p, ok
}

// ownKey is the stable key go-hamapping gives the endpoint of entity id on
// md, its own device (hamapping.StableKey with [MapOptions]).
func ownKey(md *model.Device, id string, r *ha.EntityEntry) device.SourceKey {
	return hamapping.StableKey(md, &model.Basic{EntityKey: id}, MapOptions(map[string]*ha.EntityEntry{id: r}, nil, nil))
}

// onDevice says whether the entity of registry entry r is an entity of a
// Home Assistant device.
func onDevice(r *ha.EntityEntry, devs map[string]*ha.DeviceEntry) bool {
	return r != nil && r.DeviceID != "" && devs[r.DeviceID] != nil
}

// RemovedKey is the stable key go-hamapping gives entityID's endpoint
// (hamapping.StableKey with [MapOptions]), read from s and the identities
// own of the same sync, or nil when s is nil or has no registry entry for it.
func RemovedKey(s *ha.Snapshot, own Own, entityID string) device.SourceKey {
	if s == nil {
		return nil
	}
	reg, devs := registries(s)
	r := reg[entityID]
	if r == nil || r.ID == "" {
		return nil
	}
	if !onDevice(r, devs) {
		return ownKey(adapt.OwnDevice(own.identity(entityID, r), ""), entityID, r)
	}
	// Only the device's identity counts for the key.
	return ownKey(adapt.Device(devs[r.DeviceID], nil), entityID, r)
}
