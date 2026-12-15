// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridge_test

import (
	"strings"
	"testing"
	"time"

	"sukramj.dev/go-hamapping"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	"thingfabric.dev/go-fabric/diagreport"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

func sectionsFrom(r *diagreport.Report, source string) []diagreport.Section {
	var out []diagreport.Section
	for _, s := range r.Sections {
		if s.Source == source {
			out = append(out, s)
		}
	}
	return out
}

func attrOf(s diagreport.Section, key string) string {
	for _, a := range s.Attrs {
		if a.Key == key {
			return a.Value
		}
	}
	return ""
}

// TestDiagnosticSections (concept v14 wave H): with the bridge's sections
// registered on its node, a command report of a light's endpoint carries
// go-hamapping's mapping of the light and the daemon's record of the
// Home Assistant call the controller's Off became; a composition report
// carries go-hamapping's summary and the daemon's exposure counts. The
// public variant names no entity id.
func TestDiagnosticSections(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	e.commission()
	n := e.dev.Node()
	t.Cleanup(e.br.RegisterDiagnostics(n))
	light, ok := e.endpoint("light.kitchen")
	if !ok {
		t.Fatalf("no endpoint for light.kitchen: %+v", e.br.Plan())
	}
	if _, err := fabrictest.Invoke(e.ctx, e.pair, light, onoffdef.OffRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ha.WaitCall(e.ctx, func(c ha.ServiceCall) bool { return c.EntityID == "light.kitchen" && c.Service == "turn_off" }); err != nil {
		t.Fatal(err)
	}
	var rep *diagreport.Report
	e.eventually("the call's outcome in a command report", func() bool {
		r, err := n.DiagnoseCommand(e.ctx, light, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		rep = r
		own := sectionsFrom(r, bridge.SectionSource)
		return len(own) > 0 && attrOf(own[0], "call.1.result") != ""
	})
	own := sectionsFrom(rep, bridge.SectionSource)
	if len(own) != 1 || attrOf(own[0], "entity") != "light.kitchen" || attrOf(own[0], "call.1.command") != "light.turn_off" ||
		attrOf(own[0], "call.1.result") != "done" {
		t.Fatalf("daemon sections %+v", own)
	}
	m := sectionsFrom(rep, hamapping.SectionSource)
	if len(m) != 1 || attrOf(m[0], "entity") != "light.kitchen" || attrOf(m[0], "result") == "" {
		t.Fatalf("mapping sections %+v", m)
	}
	pub, err := rep.JSON(diagreport.Public)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pub), "light.kitchen") {
		t.Error("the public command report names light.kitchen")
	}
	if p := sectionsFrom(rep.Public(), bridge.SectionSource); len(p) != 1 || attrOf(p[0], "call.1.command") != "light.turn_off" || attrOf(p[0], "entity") == "light.kitchen" {
		t.Errorf("public daemon section %+v", p)
	}

	comp, err := n.DiagnoseComposition(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	exp := sectionsFrom(comp, bridge.SectionSource)
	if len(exp) != 1 || exp[0].Title != "Exposure" || attrOf(exp[0], "exposed") == "0" || attrOf(exp[0], "served") == "" {
		t.Fatalf("exposure section %+v", exp)
	}
	if m := sectionsFrom(comp, hamapping.SectionSource); len(m) < 2 || m[0].Title != "Mapping summary" {
		t.Fatalf("mapping sections of the composition report: %d", len(m))
	}
	pub, err = comp.JSON(diagreport.Public)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(pub), "light.kitchen") {
		t.Error("the public composition report names light.kitchen")
	}
}
