// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package plan_test

import (
	"maps"
	"slices"
	"testing"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// TestOwnFrom: which stored key names an entity without a device, and which
// of its keys are given up.
func TestOwnFrom(t *testing.T) {
	s := &ha.Snapshot{
		Entities: []ha.EntityEntry{
			{ID: "r1", EntityID: "script.now"},
			{ID: "r2", EntityID: "light.lamp", DeviceID: "d1"},
			{ID: "r3", EntityID: "script.gone_device", DeviceID: "d9"},
		},
		Devices: []ha.DeviceEntry{{ID: "d1"}},
	}
	key := func(k string, n datatype.EndpointNumber) plan.StoredKey {
		return plan.StoredKey{Key: device.StringKey(k), Number: n}
	}
	served := func(k string) plan.StoredKey { return plan.StoredKey{Key: device.StringKey(k), Served: true} }
	for _, c := range []struct {
		name   string
		stored []plan.StoredKey
		own    plan.Own
		stale  []string
	}{
		{"an empty store", nil, plan.Own{}, nil},
		{"this version's key", []plan.StoredKey{key("ha-entity:r1/r1", 4)}, plan.Own{"r1": "r1"}, nil},
		{"the entity id it still has", []plan.StoredKey{key("ha-entity:script.now/r1", 4)}, plan.Own{"r1": "script.now"}, nil},
		{"an entity id it had", []plan.StoredKey{key("ha-entity:script.old/r1", 4)}, plan.Own{"r1": "script.old"}, nil},
		{
			"the served key before the present entity id's",
			[]plan.StoredKey{key("ha-entity:script.now/r1", 9), served("ha-entity:script.old/r1")},
			plan.Own{"r1": "script.old"},
			[]string{"ha-entity:script.now/r1"},
		},
		{
			"the present entity id's before a higher number",
			[]plan.StoredKey{key("ha-entity:script.old/r1", 9), key("ha-entity:script.now/r1", 4), key("ha-entity:script.old/r1#1", 10)},
			plan.Own{"r1": "script.now"},
			[]string{"ha-entity:script.old/r1", "ha-entity:script.old/r1#1"},
		},
		{
			"the highest number among former entity ids",
			[]plan.StoredKey{key("ha-entity:script.a/r1", 4), key("ha-entity:script.b/r1", 7), key("ha-entity:script.b/r1#1", 8), key("ha-entity:script.a/r1#1", 12)},
			plan.Own{"r1": "script.b"},
			[]string{"ha-entity:script.a/r1", "ha-entity:script.a/r1#1"},
		},
		{
			"an entity whose device is not in the registry",
			[]plan.StoredKey{key("ha-entity:script.gone_device/r3", 4)},
			plan.Own{"r3": "script.gone_device"},
			nil,
		},
		{
			"nothing of a device's entity, an entity without an entry or an unknown one",
			[]plan.StoredKey{key("ha:d1/r2", 4), key("ha-entity:light.lamp/r2", 5), key("ha-entity:sensor.yaml/sensor.yaml", 6), key("ha-entity:script.now/r8", 7)},
			plan.Own{},
			nil,
		},
	} {
		own, gone := plan.OwnFrom(s, c.stored)
		stale := make([]string, 0, len(gone))
		for _, g := range gone {
			stale = append(stale, g.Key.String())
		}
		slices.Sort(stale)
		if !maps.Equal(own, c.own) || !slices.Equal(stale, c.stale) {
			t.Errorf("%s: %v, stale %q; want %v, stale %q", c.name, own, stale, c.own, c.stale)
		}
	}
}
