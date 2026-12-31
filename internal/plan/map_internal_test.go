// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package plan

import (
	"errors"
	"strings"
	"testing"

	"sukramj.dev/go-hamqtt/model"
	"thingfabric.dev/go-fabric/contract"
	gfsurface "thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// TestMapPolicies: under the daemon's policies a switch maps; policies
// go-fabric does not accept give no plan, and every entity a verdict that
// says why.
func TestMapPolicies(t *testing.T) {
	md := adapt.OwnDevice("switch.a", "A")
	e := adapt.Entity(adapt.Input{EntityID: "switch.a", State: &ha.State{EntityID: "switch.a", State: "on"}, Device: md})
	g := &Group{Device: md, Entities: []model.Entity{e}}

	p, mv, err := Map(g, g.Entities, nil)
	if err != nil || p == nil || len(mv) != 1 || mv[0].State != contract.EligibilityMappable {
		t.Fatalf("plan %v, verdicts %+v, err %v", p, mv, err)
	}
	p.Close()

	for name, c := range map[string]struct {
		policies gfsurface.Policies
		want     error
	}{
		"no version":               {gfsurface.Policies{}, gfsurface.ErrNoVersion},
		"unknown version":          {gfsurface.Policies{Version: "9.9"}, gfsurface.ErrUnsupportedVersion},
		"level of a later version": {gfsurface.Policies{Version: gfsurface.Matter16, Level: "1.7.0"}, gfsurface.ErrLevelAboveVersion},
	} {
		p, mv, err := mapWith(c.policies, g, g.Entities, nil)
		if p != nil || !errors.Is(err, c.want) {
			t.Errorf("%s: plan %v, err %v, want %v", name, p, err, c.want)
			continue
		}
		if len(mv) != 1 || mv[0].Key != "switch.a" || mv[0].State != contract.EligibilityUnmappable || !strings.HasPrefix(mv[0].Reason, mapRefused) {
			t.Errorf("%s: verdicts %+v", name, mv)
		}
	}
}
