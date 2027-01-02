// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"errors"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec"
	colorcontroldef "thingfabric.dev/go-fabric/cluster/spec/colorcontrol"
	lockdef "thingfabric.dev/go-fabric/cluster/spec/doorlock"
	levelcontroldef "thingfabric.dev/go-fabric/cluster/spec/levelcontrol"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	thermostatdef "thingfabric.dev/go-fabric/cluster/spec/thermostat"
	wcdef "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/expose"
)

// TestCommandsAreRefusedDuringAnOutage: while Home Assistant is away a
// controller hears FAILURE for what the daemon cannot carry out, nothing is
// sent when it is back, and the same commands work again then.
func TestCommandsAreRefusedDuringAnOutage(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true, Include: []string{
		"lock.front", "light.kitchen", "switch.coffee", "scene.abend", "script.markise_einfahren", "cover.living_blind", "climate.hall",
	}})
	e.commission()
	raise := thermostatdef.SetpointRaiseLowerRequest{Mode: thermostatdef.SetpointRaiseLowerModeBoth, Amount: 10}
	commands := []struct {
		id  string
		req spec.RequestPayload
	}{
		{"light.kitchen", onoffdef.OffRequest{}},
		{"light.kitchen", colorcontroldef.MoveToColorTemperatureRequest{ColorTemperatureMireds: 300}},
		{"switch.coffee", onoffdef.OnRequest{}},
		{"scene.abend", onoffdef.OnRequest{}},
		{"script.markise_einfahren", onoffdef.OnRequest{}},
		{"cover.living_blind", wcdef.DownOrCloseRequest{}},
		{"lock.front", lockdef.LockDoorRequest{}},
		{"climate.hall", raise},
	}
	e.ha.Down()
	e.eventually("unreachable", func() bool { return !e.reachable(e.mustEndpoint("light.kitchen")) })
	mark := len(e.ha.Calls())
	invoke := func(id string, req spec.RequestPayload) error {
		_, err := fabrictest.InvokeTimed(e.ctx, e.pair, e.mustEndpoint(id), req)
		return err
	}
	for _, c := range commands {
		var refused *client.StatusError
		if err := invoke(c.id, c.req); !errors.As(err, &refused) || refused.Status != contract.StatusFailure {
			t.Errorf("%s %T: %v during the outage, want FAILURE", c.id, c.req, err)
		}
	}
	// The level server runs a level before it is handed out.
	if err := invoke("light.kitchen", levelcontroldef.MoveToLevelRequest{Level: 30, TransitionTime: spec.ValueOf[uint16](0)}); err != nil {
		t.Errorf("a level: %v, want the success the server gives it", err)
	}
	if n := e.br.Status().CommandErrs; int(n) != len(commands)+1 {
		t.Errorf("%d command errors, want %d", n, len(commands)+1)
	}
	e.ha.Up()
	e.eventually("reachable again", func() bool { return e.reachable(e.mustEndpoint("light.kitchen")) })
	time.Sleep(200 * time.Millisecond)
	if got := e.ha.Calls()[mark:]; len(got) != 0 {
		t.Errorf("sent after the outage: %v", got)
	}
	e.eventually("a command is taken again", func() bool { return invoke("switch.coffee", onoffdef.OnRequest{}) == nil })
	e.nextCall(mark, "switch.coffee")
}
