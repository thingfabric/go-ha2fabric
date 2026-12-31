// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	hacatalog "sukramj.dev/go-ha-catalog"
	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	"thingfabric.dev/go-fabric/clock"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/plan"
	"thingfabric.dev/go-ha2fabric/internal/surface"
)

func diagEntity(key string, p hacatalog.Platform, desc model.Description) model.Entity {
	return &model.Basic{EntityKey: key, EntityPlatform: p, Description: desc}
}

// servedPlan maps and builds es and serves the devices on a fabrictest
// node, so they hold endpoint numbers.
func servedPlan(t *testing.T, es ...model.Entity) *hamapping.Plan {
	t.Helper()
	p, _, err := hamapping.Map(surface.Policies(), &model.Device{Identity: model.Identity{IDs: []model.Identifier{{Namespace: "test", Value: "d"}}}, Name: model.L("Shelf")}, es)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	devs, err := p.Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	eps := make([]node.Endpoint, len(devs))
	for i, d := range devs {
		eps[i] = d
	}
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Logger: slog.New(slog.DiscardHandler)})
	site.AddDevice(fabrictest.Topology{Bridged: eps})
	return p
}

func diagBridge() (*Bridge, *fakeUp) {
	up := &fakeUp{calls: make(chan ha.ServiceCall, 16)}
	up.connected.Store(true)
	return New(nil, up, Options{Logger: slog.New(slog.DiscardHandler), Input: func() plan.Input { return plan.Input{} }}), up
}

func cmdReport(ep datatype.EndpointNumber, since, end time.Time) *diagreport.Report {
	return &diagreport.Report{Kind: diagreport.KindCommand, End: end, Command: &diagreport.CommandRecord{Endpoint: uint16(ep), Since: since}}
}

func attrIn(s diagreport.Section, key string) string {
	for _, a := range s.Attrs {
		if a.Key == key {
			return a.Value
		}
	}
	return ""
}

// TestDiagnosticOutcomes: every way a command ends is recorded with its
// class and no text — a queue-full drop, an entity no longer served, a
// command adapt has no service for (whose error quotes the payload), a
// call Home Assistant refused with a message that echoes the value — and
// a part's endpoint names its owner's entity.
func TestDiagnosticOutcomes(t *testing.T) {
	const smoke, id = "binary_sensor.smoke_7", "script.night_7"
	p := servedPlan(t,
		diagEntity(smoke, hacatalog.PlatformBinarySensor, model.Description{DeviceClass: "smoke"}),
		diagEntity(id, "script", model.Description{}),
	)
	b, up := diagBridge()
	b.plans = []*hamapping.Plan{p}
	b.note(smoke, outcome{service: "turn_on", result: resultQueueFull})
	st := &ha.State{EntityID: id, State: "off", Attributes: map[string]any{}}
	e := adapt.Entity(adapt.Input{EntityID: id, State: st, Device: adapt.OwnDevice(id, "d")})
	// Not served: the command is dropped before adapt.
	RunCommand(t.Context(), b, model.Command{Entity: e, Method: hamapping.MethodTurnOn, Payload: []byte("RUN")})
	b.serving = map[string]string{id: "", smoke: ""}
	b.states[id] = st
	// No service for the method: adapt's error quotes the payload.
	RunCommand(t.Context(), b, model.Command{Entity: e, Method: "no_such_method", Payload: []byte("SECRET-PAYLOAD-77")})
	// A call Home Assistant refuses with the value in its message.
	up.call = func(ha.ServiceCall) error {
		return &ha.Error{Code: "service_validation_error", Message: "Value 4242 is outside the valid range"}
	}
	RunCommand(t.Context(), b, model.Command{Entity: e, Method: hamapping.MethodTurnOn, Payload: []byte("RUN")})

	// A part's endpoint names its owner's entity.
	pn, ok := p.DeviceFor(smoke).Parts()[0].EndpointNumber()
	if !ok {
		t.Fatal("the part has no endpoint")
	}
	if secs := b.commandSections(t.Context(), cmdReport(pn, time.Time{}, time.Time{})); len(secs) != 1 ||
		attrIn(secs[0], "entity") != smoke || attrIn(secs[0], "call.1.result") != resultQueueFull {
		t.Fatalf("part endpoint: %+v", secs)
	}

	ep, ok := p.DeviceFor(id).EndpointNumber()
	if !ok {
		t.Fatal("the script has no endpoint")
	}
	secs := b.commandSections(t.Context(), cmdReport(ep, time.Time{}, time.Time{}))
	if len(secs) != 1 || attrIn(secs[0], "entity") != id {
		t.Fatalf("script endpoint: %+v", secs)
	}
	s := secs[0]
	for k, want := range map[string]string{
		"call.1.result": resultUnserved, "call.1.command": hamapping.MethodTurnOn,
		"call.2.result": resultUnmapped, "call.2.command": "no_such_method", "call.2.code": "no-service",
		"call.3.result": resultFailed, "call.3.code": "service_validation_error",
	} {
		if got := attrIn(s, k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	full := fmt.Sprint(s)
	for _, leak := range []string{"SECRET-PAYLOAD-77", "4242", "outside the valid range"} {
		if strings.Contains(full, leak) {
			t.Errorf("the section carries %q", leak)
		}
	}
	pub, err := (&diagreport.Report{Schema: diagreport.SchemaID, Kind: diagreport.KindCommand, Sections: secs}).JSON(diagreport.Public)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pub), id) || strings.Contains(string(pub), "4242") {
		t.Errorf("public variant: %s", pub)
	}
}

// TestDiagnosticOutcomeCodes: the failure classes.
func TestDiagnosticOutcomeCodes(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&ha.Error{Code: "home_assistant_error", Message: "x"}, "home_assistant_error"},
		{&ha.Error{Code: "Value 12 for kitchen", Message: "x"}, "other"},
		{fmt.Errorf("call: %w", context.DeadlineExceeded), "timeout"},
		{ha.ErrNotConnected, "not-connected"},
		{ha.ErrDisconnected, "not-connected"},
		{errors.New("boom"), "error"},
	} {
		if got := failureCode(c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
	if unmappedCode(fmt.Errorf("%w: x", adapt.ErrCommand)) != "no-service" || unmappedCode(errors.New("x")) != "error" {
		t.Error("unmappedCode")
	}
}

// TestDiagnosticOutcomeRecord: an entity keeps its last maxOutcomes; the
// record of an entity that left the bridge goes once the record outgrows
// the served entities; the window is measured on the report's clock.
func TestDiagnosticOutcomeRecord(t *testing.T) {
	b, _ := diagBridge()
	b.serving = map[string]string{"a": ""}
	for range maxOutcomes + 3 {
		b.note("a", outcome{result: resultDone})
	}
	if n := len(b.outcomes["a"]); n != maxOutcomes {
		t.Fatalf("%d outcomes kept", n)
	}
	for i := range maxOutcomes + 2 {
		b.note(fmt.Sprintf("gone.%d", i), outcome{result: resultDone})
	}
	if len(b.outcomes) > 1+maxOutcomes+1 {
		t.Fatalf("record not pruned: %d entities", len(b.outcomes))
	}
	if _, ok := b.outcomes["a"]; !ok {
		t.Fatal("a served entity's record was pruned")
	}

	// The window: the report's clock is a day behind the daemon's.
	saved := now
	t.Cleanup(func() { now = saved })
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now = func() time.Time { return base.Add(24*time.Hour - 10*time.Second) }
	b.outcomes = nil
	b.note("a", outcome{result: resultDone}) // 10 s before the cut
	now = func() time.Time { return base.Add(24 * time.Hour) }
	end := base // the node's clock at the cut
	r := cmdReport(0, end.Add(-5*time.Second), end)
	if within := window(r); within != 5*time.Second {
		t.Fatalf("window %v", within)
	}
	if w := window(cmdReport(0, end.Add(-time.Minute), end)); w != time.Minute {
		t.Fatalf("window %v", w)
	}
	if w := window(cmdReport(0, time.Time{}, end)); w != 0 {
		t.Fatalf("window without since %v", w)
	}
}

// TestDiagnosticRefusedCap: a composition section lists at most
// maxRefusedListed build refusals and counts them all.
func TestDiagnosticRefusedCap(t *testing.T) {
	b, _ := diagBridge()
	for i := range maxRefusedListed + 5 {
		b.verdicts = append(b.verdicts, plan.Verdict{EntityID: fmt.Sprintf("light.r%02d", i), Exposed: true, Reason: buildRefused + "x"})
	}
	secs := b.compositionSections(t.Context(), &diagreport.Report{Kind: diagreport.KindComposition})
	if len(secs) != 1 || attrIn(secs[0], "refused") != fmt.Sprint(maxRefusedListed+5) ||
		attrIn(secs[0], fmt.Sprintf("refused.%d.entity", maxRefusedListed)) == "" ||
		attrIn(secs[0], fmt.Sprintf("refused.%d.entity", maxRefusedListed+1)) != "" {
		t.Fatalf("%+v", secs)
	}
}
