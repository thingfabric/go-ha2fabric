// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"strings"
	"testing"
	"time"

	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/expose"
)

// TestLargeStatesKeepTheNodeServing: entities whose attributes make all
// states together too large for one message through the Supervisor's proxy,
// none of them exposed, cost one reconnect; after it the exposed endpoints are
// reachable and their commands reach Home Assistant.
func TestLargeStatesKeepTheNodeServing(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	e.commission()
	for _, id := range []string{"sensor.x1", "sensor.x2", "sensor.x3", "sensor.x4"} {
		e.ha.SetState(id, "1", map[string]any{"blob": strings.Repeat("x", 100<<10)})
	}
	was := e.ha.Authenticated()
	e.ha.LimitMessages(350 << 10)
	e.ha.Down()
	e.ha.Up()
	ep := e.mustEndpoint("switch.coffee")
	e.eventually("the endpoint reachable after the reconnection", func() bool {
		return e.br.Status().SyncError == "" && e.ha.Authenticated() > was && e.reachable(ep)
	})
	if _, err := fabrictest.Invoke(e.ctx, e.pair, ep, onoffdef.OnRequest{}); err != nil {
		t.Fatal(err)
	}
	e.waitCall("switch.coffee", "turn_on")
	n := e.ha.Authenticated()
	time.Sleep(300 * time.Millisecond)
	if m := e.ha.Authenticated(); m != n || !e.br.Status().HAConnected {
		t.Fatalf("the connection was made again: %d, then %d", n, m)
	}
}
