// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"testing"
	"time"

	temperaturedef "thingfabric.dev/go-fabric/cluster/spec/temperaturemeasurement"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
)

// TestStatesHeldOnce: the bridge holds beside its snapshot only the states
// of the entities it serves; every other state is the snapshot's alone,
// and a state_changed of an entity it does not serve adds nothing.
func TestStatesHeldOnce(t *testing.T) {
	e := newEnv(t, expose.Rule{Include: []string{"light.kitchen"}})
	e.commission()
	if _, ok := e.endpoint("light.kitchen"); !ok {
		t.Fatal("light.kitchen not served")
	}
	all := len(e.br.View().Snapshot.States)
	if n := bridge.HeldStates(e.br); n != 1 {
		t.Fatalf("the bridge holds %d states beside the snapshot's %d; it serves one entity", n, all)
	}
	e.ha.SetState("binary_sensor.front_door", "on", map[string]any{"device_class": "door"})
	e.ha.SetState("light.kitchen", "off", e.ha.State("light.kitchen")["attributes"].(map[string]any))
	e.eventually("light.kitchen's state applied", func() bool {
		_, ok := e.endpoint("light.kitchen")
		return ok && !e.onOff(e.mustEndpoint("light.kitchen"))
	})
	if n := bridge.HeldStates(e.br); n != 1 {
		t.Fatalf("after a state of an entity it does not serve, the bridge holds %d states", n)
	}
}

// TestExposureWithoutRegistryEntry: an entity without a registry entry
// comes and goes with its Assist exposure, of which Home Assistant sends no
// event.
func TestExposureWithoutRegistryEntry(t *testing.T) {
	const id = "sensor.legacy_yaml"
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) { bridge.SetExposedEvery(&s.Options, 50*time.Millisecond) })
	exposed := func() bool { return byID(e.br.Plan())[id].Exposed }
	if exposed() {
		t.Fatal("exposed without the setting")
	}
	for _, on := range []bool{true, false} {
		e.ha.SetExposed(id, on)
		e.eventually("the plan with the exposure's change", func() bool { return exposed() == on })
	}
	// Once the last change's syncs are over, an unchanged list causes none.
	e.eventually("no more syncs", func() bool {
		synced := e.br.Status().LastSync
		time.Sleep(300 * time.Millisecond) // six reads of the list
		return e.br.Status().LastSync.Equal(synced)
	})
}

// measured is ep's MeasuredValue, nil when null.
func (e *env) measured(ep datatype.EndpointNumber) *int16 {
	e.t.Helper()
	values, err := fabrictest.ReadCluster(e.ctx, e.pair, ep, temperaturedef.ClusterID)
	if err != nil {
		e.t.Fatal(err)
	}
	st, _ := temperaturedef.StateFrom(values)
	return st.MeasuredValue
}

// TestUnitAndValueChangeTogether: a state in another unit is never shown as
// a number of the earlier unit.
func TestUnitAndValueChangeTogether(t *testing.T) {
	const id = "sensor.living_temperature"
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) { s.Debounce = 500 * time.Millisecond })
	e.commission()
	ep := e.mustEndpoint(id)
	e.ha.SetState(id, "70.7", map[string]any{"unit_of_measurement": "°F", "device_class": "temperature", "state_class": "measurement"})
	want := func(v *int16) bool { return v != nil && *v >= 2149 && *v <= 2151 }
	for end := time.Now().Add(1500 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if v := e.measured(ep); v != nil && !want(v) {
			t.Fatalf("70.7 °F shown as %d hundredths of a degree", *v)
		}
	}
	e.eventually("21.5 °C", func() bool { return want(e.measured(ep)) })
}

// TestGoneStateIsUnreachableAtOnce: an entity whose state is gone is
// unreachable before the sync that takes it away.
func TestGoneStateIsUnreachableAtOnce(t *testing.T) {
	const id = "sensor.living_temperature"
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) { s.Debounce = time.Hour })
	e.commission()
	ep := e.mustEndpoint(id)
	if !e.reachable(ep) {
		t.Fatal("unreachable from the start")
	}
	e.ha.RemoveState(id)
	e.eventually("unreachable without a sync", func() bool { return !e.reachable(ep) })
}
