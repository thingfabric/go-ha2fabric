// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	"thingfabric.dev/go-fabric/cluster/spec"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// TestOversizedStateTakesTheEndpoint: a served entity whose state_changed
// comes over ha.MaxStateBytes loses its endpoint instead of being re-typed
// from its stripped state; a state under the cap again brings it back on
// its stored number.
func TestOversizedStateTakesTheEndpoint(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	ep := e.mustEndpoint("light.kitchen")
	attrs := e.attrsWith("light.kitchen", nil)
	big := e.attrsWith("light.kitchen", map[string]any{"blob": strings.Repeat("x", ha.MaxStateBytes)})
	e.ha.SetState("light.kitchen", "on", big)
	e.eventually("the oversized light's endpoint is gone", func() bool {
		_, ok := e.endpoint("light.kitchen")
		return !ok
	})
	if v := e.verdict("light.kitchen"); v.State != "unmappable" || !strings.HasPrefix(v.Reason, "state over 256 KiB") {
		t.Fatalf("light.kitchen: %s: %q", v.State, v.Reason)
	}
	delete(attrs, "blob")
	e.ha.SetState("light.kitchen", "on", attrs)
	e.eventually("the light back under the cap", func() bool {
		got, ok := e.endpoint("light.kitchen")
		return ok && got == ep
	})
}

// TestRefusedEntityIsNotServed: an entity go-fabric refused while its
// device's siblings were built has no endpoint, so it is not served: a
// command for it queued before the rebuild is dropped, since the entity is
// not among the ones served, and makes no call.
func TestRefusedEntityIsNotServed(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	refused, _ := e.secondBattery()
	if !bridge.Serving(e.br, "sensor.living_temperature") {
		t.Fatal("sensor.living_temperature is not served")
	}
	if bridge.Serving(e.br, refused.EntityID) {
		t.Fatalf("the refused %s counts as served", refused.EntityID)
	}
	st := &ha.State{EntityID: refused.EntityID, State: "55", Attributes: map[string]any{}}
	ent := adapt.Entity(adapt.Input{EntityID: refused.EntityID, State: st, Device: adapt.OwnDevice(refused.EntityID, "x"), TemperatureUnit: "°C"})
	errs, mark := e.br.Status().CommandErrs, len(e.ha.Calls())
	bridge.RunCommand(e.ctx, e.br, model.Command{Entity: ent, Method: hamapping.MethodPress, Payload: []byte("PRESS")})
	e.noCall(mark, refused.EntityID)
	if got := e.br.Status().CommandErrs; got != errs+1 {
		t.Fatalf("command errors %d, want %d", got, errs+1)
	}
}

// holdFirst holds the first call_service for entity until release is
// closed, whatever its context: the command loop waits on it, and no
// failed call restores the state meanwhile.
type holdFirst struct {
	bridge.Upstream
	entity  string
	held    chan struct{}
	release chan struct{}
}

func (h *holdFirst) CallService(ctx context.Context, sc ha.ServiceCall) error {
	if sc.EntityID == h.entity {
		select {
		case h.held <- struct{}{}:
			<-h.release
		default:
		}
	}
	return h.Upstream.CallService(ctx, sc)
}

// TestReplacedCommandAttributeBack: of the commands of a plug that wait for a
// slow call the newest is sent, none counts as failed, and in the end the
// plug's OnOff reads Home Assistant's off, not the controller's on.
func TestReplacedCommandAttributeBack(t *testing.T) {
	h := &holdFirst{entity: "switch.coffee", held: make(chan struct{}, 1), release: make(chan struct{})}
	e := newEnv(t, expose.Rule{Assist: true}, func(s *setup) {
		s.wrap = func(up bridge.Upstream) bridge.Upstream { h.Upstream = up; return h }
		bridge.SetConfirm(&s.Options, 50*time.Millisecond)
	})
	release := sync.OnceFunc(func() { close(h.release) })
	t.Cleanup(release)
	e.commission()
	ep := e.mustEndpoint("switch.coffee")
	if e.onOff(ep) {
		t.Fatal("switch.coffee reads on before the commands")
	}
	invoke := func(req spec.RequestPayload) error {
		_, err := fabrictest.Invoke(e.ctx, e.pair, ep, req)
		return err
	}
	if err := invoke(onoffdef.OnRequest{}); err != nil {
		t.Fatal(err)
	}
	<-h.held // the plug's further commands wait behind the first call
	errs, mark := e.br.Status().CommandErrs, len(e.ha.Calls())
	for i := range bridge.MaxWaiting + 2 {
		var req spec.RequestPayload = onoffdef.OffRequest{}
		if i%2 == 1 {
			req = onoffdef.OnRequest{}
		}
		if err := invoke(req); err != nil {
			t.Fatal(err)
		}
	}
	if st := e.br.Status(); st.CommandErrs != errs {
		t.Fatalf("a replaced command counts as failed: %+v", st)
	}
	release()
	e.eventually("the first call and the newest command sent", func() bool { return len(e.callsOn(mark, "switch.coffee")) == 2 })
	if got := e.callsOn(mark, "switch.coffee"); got[1].Service != "turn_on" {
		t.Fatalf("the last call %+v, want turn_on", got[1])
	}
	e.eventually("OnOff back at Home Assistant's off", func() bool { return !e.onOff(ep) })
}
