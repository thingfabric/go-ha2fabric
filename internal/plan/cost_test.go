// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package plan_test

import (
	"fmt"
	"runtime"
	"testing"

	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

// TestDryCostPerEntity: what a plan allocates grows with the entities, not
// with entities times devices. It counts bytes, which a loaded machine does
// not change, and compares two sizes of the same installation, so no figure
// of one Go version is in it.
func TestDryCostPerEntity(t *testing.T) {
	perEntity := func(n int) float64 {
		s := &ha.Snapshot{}
		for i := range n {
			id, d := fmt.Sprintf("sensor.s_%d", i), fmt.Sprintf("d%d", i/5)
			if i%5 == 0 {
				s.Devices = append(s.Devices, ha.DeviceEntry{ID: d, Name: d})
			}
			s.Entities = append(s.Entities, ha.EntityEntry{EntityID: id, ID: "r" + id, DeviceID: d, OriginalName: id})
			s.States = append(s.States, ha.State{EntityID: id, State: "1", Attributes: map[string]any{"device_class": "temperature", "unit_of_measurement": "°C"}})
		}
		in := plan.Input{Rule: expose.Rule{Include: []string{"*"}}}
		var least uint64
		for i := range 3 { // the least: other goroutines only add
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			plan.Dry(s, in)
			runtime.ReadMemStats(&after)
			if got := after.TotalAlloc - before.TotalAlloc; i == 0 || got < least {
				least = got
			}
		}
		return float64(least) / float64(n)
	}
	small, large := perEntity(250), perEntity(4000)
	if large > 1.5*small {
		t.Errorf("an entity costs %.0f bytes among 250 and %.0f bytes among 4000", small, large)
	}
}
