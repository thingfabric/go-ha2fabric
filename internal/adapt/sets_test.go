// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package adapt_test

import (
	"slices"
	"testing"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

func command(id, method, payload string) model.Command {
	e := adapt.Entity(adapt.Input{EntityID: id, State: &ha.State{EntityID: id, State: "x", Attributes: map[string]any{}}, Device: adapt.OwnDevice(id, id)})
	return model.Command{Entity: e, Method: method, Payload: []byte(payload)}
}

// TestSets: what sets a value names it, every form of a light's colour the
// same one, and what counts, toggles or triggers names nothing.
func TestSets(t *testing.T) {
	for _, c := range []struct {
		id, method, payload string
		want                []string
	}{
		{"switch.a", "", "ON", []string{"power"}},
		{"switch.a", "", "OFF", []string{"power"}},
		{"lock.a", "", "LOCK", []string{"lock"}},
		{"lock.a", "", "UNLOCK", []string{"lock"}},
		{"cover.a", "", "OPEN", []string{"position"}},
		{"cover.a", "", "STOP", nil},
		{"cover.a", hamapping.MethodSetPosition, "20", []string{"position"}},
		{"cover.a", hamapping.MethodStopTilt, "STOP", nil},
		{"light.a", "", `{"state":"OFF"}`, []string{"power"}},
		{"light.a", "", `{"state":"ON","brightness":3}`, []string{"power", "brightness"}},
		{"light.a", "", `{"state":"ON","color_temp":3000}`, []string{"power", "color"}},
		{"light.a", "", `{"state":"ON","brightness":3,"color":{"h":1,"s":2}}`, []string{"power", "brightness", "color"}},
		{"light.a", "", `{`, nil},
		{"climate.a", hamapping.MethodToggle, "TOGGLE", nil},
		{"media_player.a", hamapping.MethodKey, "65", nil},
		{"button.a", hamapping.MethodPress, "PRESS", nil},
		{"script.a", hamapping.MethodTurnOn, "ON", nil},
		{"scene.a", hamapping.MethodTurnOn, "ON", nil},
		{"automation.a", hamapping.MethodTrigger, "ON", nil},
	} {
		if got := adapt.Sets(command(c.id, c.method, c.payload)); !slices.Equal(got, c.want) {
			t.Errorf("%s %s %s sets %q, want %q", c.id, c.method, c.payload, got, c.want)
		}
	}
	if adapt.Sets(model.Command{}) != nil || adapt.Stops(model.Command{}) {
		t.Error("a command without an entity")
	}
}

// TestStops: a cover's StopMotion in both its forms, and no other command.
func TestStops(t *testing.T) {
	for _, c := range []struct {
		id, method, payload string
		want                bool
	}{
		{"cover.a", "", "STOP", true},
		{"cover.a", hamapping.MethodStopTilt, "STOP", true},
		{"cover.a", "", "CLOSE", false},
		{"cover.a", hamapping.MethodTilt, "0", false},
		{"media_player.a", hamapping.MethodMediaStop, "STOP", false},
	} {
		if got := adapt.Stops(command(c.id, c.method, c.payload)); got != c.want {
			t.Errorf("%s %s %s: %v", c.id, c.method, c.payload, got)
		}
	}
}
