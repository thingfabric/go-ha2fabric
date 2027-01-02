// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"context"
	"sync"
	"testing"

	booleanstatedef "thingfabric.dev/go-fabric/cluster/spec/booleanstate"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/expose"
)

// TestNewDeviceIsServedWithItsState: a device that comes to a running node has
// Home Assistant's state before a controller can read it. Served first and set
// after it, a closed door was an open one for a moment.
func TestNewDeviceIsServedWithItsState(t *testing.T) {
	const id = "binary_sensor.front_door"
	e := newEnv(t, expose.Rule{Assist: true})
	e.commission()
	e.ha.SetState(id, "off", map[string]any{"device_class": "door"})
	e.ha.SetExposed(id, false)
	e.eventually("the door left", func() bool { _, ok := e.endpoint(id); return !ok })

	var mu sync.Mutex
	moved := 0
	stop := e.dev.Node().Observe(node.Observers{OnAttributeChanged: func(_ context.Context, c node.AttributeChange) {
		if c.Cluster == booleanstatedef.ClusterID {
			mu.Lock()
			moved++
			mu.Unlock()
		}
	}})
	defer stop()
	e.ha.SetExposed(id, true)
	e.eventually("the door is back", func() bool { ep, ok := e.endpoint(id); return ok && e.reachable(ep) })
	mu.Lock()
	defer mu.Unlock()
	if moved != 0 {
		t.Errorf("the door's state moved %d times after it was served", moved)
	}
}
