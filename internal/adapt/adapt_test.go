// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors. Portions derived from Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0.

package adapt_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	wcdef "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/contract"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/surface"
	"thingfabric.dev/go-ha2fabric/internal/text"
)

func state(id, s string, attrs map[string]any) *ha.State {
	return &ha.State{EntityID: id, State: s, Attributes: attrs}
}

func entity(id string, st *ha.State) *model.Basic {
	dev := adapt.OwnDevice(id, id)
	return adapt.Entity(adapt.Input{EntityID: id, State: st, Device: dev, TemperatureUnit: "°C"})
}

// TestEntitiesMeetTheirRows is the adapter's table: every domain
// go-hamapping maps, each light colour mode, the sensor and binary_sensor
// device classes; each entity reaches the row the table means for it.
func TestEntitiesMeetTheirRows(t *testing.T) {
	for _, c := range []struct {
		name  string
		st    *ha.State
		row   string
		state contract.EligibilityState
	}{
		{"light hs", state("light.a", "on", map[string]any{"supported_color_modes": []any{"hs"}, "color_mode": "hs", "hs_color": []any{30.0, 50.0}, "brightness": 128.0}), "light/extended_color", contract.EligibilityMappable},
		{"light xy+ct", state("light.b", "on", map[string]any{"supported_color_modes": []any{"color_temp", "xy"}, "min_color_temp_kelvin": 2000.0, "max_color_temp_kelvin": 6500.0}), "light/extended_color", contract.EligibilityMappable},
		{"light rgb", state("light.c", "on", map[string]any{"supported_color_modes": []any{"rgb"}}), "light/rgb", contract.EligibilityPartial},
		{"light rgbww", state("light.c2", "on", map[string]any{"supported_color_modes": []any{"rgbww"}}), "light/rgb", contract.EligibilityPartial},
		{"light ct", state("light.d", "on", map[string]any{"supported_color_modes": []any{"color_temp"}, "min_color_temp_kelvin": 2200.0, "max_color_temp_kelvin": 6500.0, "color_temp_kelvin": 2700.0}), "light/color_temperature", contract.EligibilityMappable},
		{"light brightness", state("light.e", "off", map[string]any{"supported_color_modes": []any{"brightness"}}), "light/dimmable", contract.EligibilityMappable},
		{"light white", state("light.e2", "off", map[string]any{"supported_color_modes": []any{"white", "hs"}}), "light/extended_color", contract.EligibilityMappable},
		{"light onoff", state("light.f", "on", map[string]any{"supported_color_modes": []any{"onoff"}}), "light/onoff", contract.EligibilityMappable},
		{"switch outlet", state("switch.a", "on", map[string]any{"device_class": "outlet"}), "switch/plug", contract.EligibilityMappable},
		{"switch plain", state("switch.b", "off", map[string]any{}), "switch/plug", contract.EligibilityMappable},
		{"temperature", state("sensor.t", "21.5", map[string]any{"device_class": "temperature", "unit_of_measurement": "°C", "state_class": "measurement"}), "sensor/temperature", contract.EligibilityMappable},
		{"temperature F", state("sensor.tf", "70", map[string]any{"device_class": "temperature", "unit_of_measurement": "°F"}), "sensor/temperature", contract.EligibilityMappable},
		{"humidity", state("sensor.h", "40", map[string]any{"device_class": "humidity", "unit_of_measurement": "%"}), "sensor/humidity", contract.EligibilityMappable},
		{"pressure", state("sensor.p", "1013", map[string]any{"device_class": "atmospheric_pressure", "unit_of_measurement": "hPa"}), "sensor/pressure", contract.EligibilityMappable},
		{"illuminance", state("sensor.l", "300", map[string]any{"device_class": "illuminance", "unit_of_measurement": "lx"}), "sensor/illuminance", contract.EligibilityMappable},
		{"power", state("sensor.w", "60", map[string]any{"device_class": "power", "unit_of_measurement": "W"}), "sensor/power", contract.EligibilityMappable},
		{"energy", state("sensor.kwh", "1.5", map[string]any{"device_class": "energy", "unit_of_measurement": "kWh", "state_class": "total_increasing"}), "sensor/energy", contract.EligibilityMappable},
		{"battery alone", state("sensor.b", "80", map[string]any{"device_class": "battery", "unit_of_measurement": "%"}), "sensor/battery", contract.EligibilityPartial},
		{"no device class", state("sensor.cpu", "4", map[string]any{"unit_of_measurement": "%"}), "sensor/no_device_class", contract.EligibilityUnmappable},
		{"co2", state("sensor.co2", "400", map[string]any{"device_class": "carbon_dioxide", "unit_of_measurement": "ppm"}), "sensor/carbon_dioxide", contract.EligibilityMappable},
		{"door", state("binary_sensor.d", "off", map[string]any{"device_class": "door"}), "binary_sensor/contact", contract.EligibilityMappable},
		{"motion", state("binary_sensor.m", "on", map[string]any{"device_class": "motion"}), "binary_sensor/motion", contract.EligibilityMappable},
		{"occupancy", state("binary_sensor.o", "on", map[string]any{"device_class": "occupancy"}), "binary_sensor/occupancy", contract.EligibilityMappable},
		{"moisture", state("binary_sensor.w", "off", map[string]any{"device_class": "moisture"}), "binary_sensor/water_leak", contract.EligibilityMappable},
		{"smoke", state("binary_sensor.s", "off", map[string]any{"device_class": "smoke"}), "binary_sensor/smoke", contract.EligibilityMappable},
		{"generic binary", state("binary_sensor.g", "off", map[string]any{}), "binary_sensor/generic", contract.EligibilityMappable},
		{"connectivity", state("binary_sensor.c", "on", map[string]any{"device_class": "connectivity"}), "binary_sensor/no_device_type", contract.EligibilityUnmappable},
		{"cover", state("cover.a", "open", map[string]any{"device_class": "blind", "current_position": 70.0, "supported_features": 15.0}), "cover/window_covering", contract.EligibilityMappable},
		// A cover without SET_POSITION: Lift without PositionAwareLift, which
		// go-fabric's kit builds at v0.17.0.
		{"garage", state("cover.g", "closed", map[string]any{"device_class": "garage", "supported_features": 3.0}), "cover/window_covering", contract.EligibilityPartial},
		{"climate heat", state("climate.a", "heat", map[string]any{"hvac_modes": []any{"off", "heat"}, "min_temp": 7.0, "max_temp": 35.0, "current_temperature": 20.0, "temperature": 21.0, "supported_features": 1.0}), "climate/thermostat", contract.EligibilityMappable},
		{"climate presets", state("climate.b", "heat_cool", map[string]any{"hvac_modes": []any{"off", "heat_cool", "auto"}, "preset_modes": []any{"eco"}, "fan_modes": []any{"low"}}), "climate/thermostat", contract.EligibilityPartial},
		{"climate fan only", state("climate.c", "fan_only", map[string]any{"hvac_modes": []any{"off", "fan_only"}}), "climate/no_heating_or_cooling", contract.EligibilityUnmappable},
		{"lock", state("lock.a", "locked", map[string]any{"supported_features": 0.0}), "lock/door_lock", contract.EligibilityMappable},
		{"lock open", state("lock.b", "locked", map[string]any{"supported_features": 1.0}), "lock/door_lock", contract.EligibilityPartial},
		{"fan", state("fan.a", "on", map[string]any{"percentage": 50.0, "oscillating": false, "supported_features": 51.0}), "fan/fan", contract.EligibilityMappable},
		{"fan presets", state("fan.b", "on", map[string]any{"percentage": 50.0, "preset_modes": []any{"auto", "sleep"}, "supported_features": 9.0}), "fan/fan", contract.EligibilityPartial},
		{"button", state("button.a", "unknown", map[string]any{}), "button/plug", contract.EligibilityMappable},
		{"media player", state("media_player.tv", "off", map[string]any{}), "media_player/unmapped", contract.EligibilityUnmappable},
		// The rows go-hamapping has since v0.3.0, on the fixtures' shapes.
		{"frequency", state("sensor.hz", "50.02", map[string]any{"device_class": "frequency", "unit_of_measurement": "Hz", "state_class": "measurement"}), "sensor/frequency", contract.EligibilityMappable},
		{"flow", state("sensor.flow", "12.5", map[string]any{"device_class": "volume_flow_rate", "unit_of_measurement": "L/min", "state_class": "measurement"}), "sensor/volume_flow_rate", contract.EligibilityMappable},
		{"button pressed", state("button.r", "2026-10-24T22:00:00.000000+00:00", map[string]any{"device_class": "restart"}), "button/plug", contract.EligibilityMappable},
		{"event", state("event.e", "2026-10-25T07:59:00.000+00:00", map[string]any{"event_types": []any{"press", "long_press"}, "event_type": "press", "device_class": "button"}), "event/generic_switch", contract.EligibilityPartial},
		{"select", state("select.s", "Evening", map[string]any{"options": []any{"Day", "Evening", "Movie night"}}), "select/mode_select", contract.EligibilityMappable},
		{"air conditioner", state("climate.ac", "cool", map[string]any{
			"hvac_modes": []any{"off", "cool", "heat", "heat_cool"}, "min_temp": 16.0, "max_temp": 30.0, "fan_modes": []any{"low", "medium", "high", "auto"}, "preset_modes": []any{"eco", "comfort"},
			"current_temperature": 24.5, "temperature": 22.0, "fan_mode": "auto", "preset_mode": "comfort", "supported_features": 409.0,
		}), "climate/air_conditioner", contract.EligibilityPartial},
		{"vacuum", state("vacuum.v", "docked", map[string]any{"supported_features": 12316.0}), "vacuum/robotic_vacuum_cleaner", contract.EligibilityPartial},
		{"vacuum without start", state("vacuum.w", "docked", map[string]any{"supported_features": 4096.0}), "vacuum/unmapped", contract.EligibilityUnmappable},
		{"valve", state("valve.v", "closed", map[string]any{"is_closed": true, "device_class": "water", "supported_features": 3.0}), "valve/water_valve", contract.EligibilityPartial},
		{"water heater", state("water_heater.w", "eco", map[string]any{
			"min_temp": 40.0, "max_temp": 65.0, "operation_list": []any{"off", "eco", "performance"}, "current_temperature": 52.0, "temperature": 55.0, "operation_mode": "eco", "supported_features": 11.0,
		}), "water_heater/thermostat", contract.EligibilityPartial},
		{"speaker", state("media_player.s", "playing", map[string]any{"volume_level": 0.5, "is_volume_muted": false, "device_class": "speaker", "supported_features": 396.0}), "media_player/speaker", contract.EligibilityMappable},
		{"tv", state("media_player.t", "on", map[string]any{"volume_level": 0.2, "is_volume_muted": false, "device_class": "tv", "supported_features": 21897.0}), "media_player/video_player", contract.EligibilityPartial},
		// The rows go-hamapping has since v0.4.5: actions as plug-in units.
		{"script", state("script.s", "off", map[string]any{}), "script/plug", contract.EligibilityMappable},
		{"scene", state("scene.s", "2026-11-07T19:30:00.000000+00:00", map[string]any{}), "scene/plug", contract.EligibilityMappable},
		{"automation", state("automation.s", "on", map[string]any{}), "automation/plug", contract.EligibilityMappable},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := entity(c.st.EntityID, c.st)
			p, verdicts, err := hamapping.Map(surface.Policies(), adapt.OwnDevice(c.st.EntityID, c.name), []model.Entity{e})
			if err != nil {
				t.Fatal(err)
			}
			if len(verdicts) != 1 {
				t.Fatalf("verdicts %+v", verdicts)
			}
			v := verdicts[0]
			if v.Row != c.row || v.State != c.state {
				t.Fatalf("verdict %s %v (%s), want %s %v", v.Row, v.State, v.Reason, c.row, c.state)
			}
			if c.state == contract.EligibilityUnmappable {
				return
			}
			devs, err := p.Build(context.Background())
			if err != nil || len(devs) == 0 {
				t.Fatalf("build: %v", err)
			}
			for _, patch := range p.Apply(context.Background(), e.Key(), adapt.State(c.st)) {
				if patch.Err != nil {
					t.Errorf("apply %s: %v", patch.Cluster, patch.Err)
				}
			}
			p.Close()
		})
	}
}

func TestEntityDescription(t *testing.T) {
	reg := &ha.EntityEntry{EntityID: "light.kitchen", DeviceID: "dev1", EntityCategory: "config"}
	dev := adapt.Device(&ha.DeviceEntry{
		ID: "dev1", Name: "Kitchen ceiling", NameByUser: "Ceiling", Manufacturer: "Signify", Model: "LCA001",
		SWVersion: "1.1", AreaID: "kitchen", Identifiers: []ha.Tuple{{"hue", "abc"}, {"bad"}}, Connections: []ha.Tuple{{"mac", "00:11"}},
	},
		map[string]string{"kitchen": "Kitchen"})
	if dev.UID() == "" || dev.Name.Default != "Ceiling" || dev.SuggestedArea != "Kitchen" || len(dev.Identity.IDs) != 2 || len(dev.Identity.Connections) != 1 {
		t.Fatalf("device %+v", dev)
	}
	e := adapt.Entity(adapt.Input{EntityID: "light.kitchen", Registry: reg, Device: dev, State: state("light.kitchen", "on", map[string]any{
		"supported_color_modes": []any{"color_temp", "xy"}, "min_color_temp_kelvin": 2000.0, "max_color_temp_kelvin": 6535.0,
		"supported_features": 44.0, "friendly_name": "Ceiling",
	})})
	d := e.Desc()
	want := map[string]any{
		"supported_color_modes": []string{"color_temp", "xy"}, "color_temp_kelvin": true,
		"min_kelvin": 2000.0, "max_kelvin": 6535.0, "brightness_scale": 255,
	}
	if !reflect.DeepEqual(d.Extra, want) {
		t.Fatalf("extra %#v", d.Extra)
	}
	if d.Name.Default != "" || d.Category != "config" || e.Platform() != "light" || e.Key() != "light.kitchen" {
		t.Fatalf("description %+v", d)
	}
	if b, ok := model.Bind(e, model.RoleCommand); !ok || b.Slot.Channel != "light.kitchen" || b.Slot.Address != dev.UID() {
		t.Fatalf("command binding %+v", b)
	}
	// The user's name wins; without a registry entry the friendly name.
	if n := adapt.Entity(adapt.Input{EntityID: "x.y", Registry: &ha.EntityEntry{Name: "Mine", DeviceID: "dev1"}, Device: dev}).Desc().Name.Default; n != "Mine" {
		t.Fatalf("name %q", n)
	}
	if n := adapt.Entity(adapt.Input{EntityID: "x.y", State: state("x.y", "1", map[string]any{"friendly_name": "Friendly"}), Device: dev}).Desc().Name.Default; n != "Friendly" {
		t.Fatalf("name %q", n)
	}
	// A climate takes the installation's temperature unit and its modes.
	cl := adapt.Entity(adapt.Input{EntityID: "climate.a", Device: dev, TemperatureUnit: "°F", State: state("climate.a", "heat", map[string]any{
		"hvac_modes": []any{"off", "heat"}, "min_temp": 45.0, "max_temp": 95.0, "target_temp_step": 1.0, "fan_modes": []any{}, "preset_modes": []any{"eco"},
	})})
	if cl.Desc().Unit != "°F" || !slices.Equal(cl.Desc().Extra["modes"].([]string), []string{"off", "heat"}) || cl.Desc().Extra["fan_modes"] != nil || cl.Desc().Extra["preset_modes"] == nil {
		t.Fatalf("climate %+v", cl.Desc())
	}
	// A water heater takes the installation's unit and its bounds.
	wh := adapt.Entity(adapt.Input{EntityID: "water_heater.a", Device: dev, TemperatureUnit: "°C", State: state("water_heater.a", "eco", map[string]any{
		"min_temp": 43.3, "max_temp": 60.0, "operation_list": []any{"off", "eco", "performance"}, "supported_features": 11.0,
	})})
	if wd := wh.Desc(); wd.Unit != "°C" || wd.Extra["min_temp"] != 43.3 || wd.Extra["max_temp"] != 60.0 || len(wd.Extra) != 2 {
		t.Fatalf("water heater %+v", wd)
	}
	// A select's options, in Home Assistant's order.
	sel := adapt.Entity(adapt.Input{EntityID: "select.s", Device: dev, State: state("select.s", "b", map[string]any{"options": []any{"b", "a"}})})
	if sel.Desc().Options == nil || !slices.Equal(sel.Desc().Options.Codes, []string{"b", "a"}) {
		t.Fatalf("options %+v", sel.Desc())
	}
}

// TestUnreadAttributes: what no row of the domain reads is not in the
// description, so a change of it replaces no endpoint.
func TestUnreadAttributes(t *testing.T) {
	for _, c := range []struct {
		id            string
		before, after map[string]any
		same          bool
	}{
		{"light.a", map[string]any{"supported_features": 44.0}, map[string]any{"supported_features": 32.0}, true},
		{"sensor.a", map[string]any{"options": []any{"a"}, "supported_features": 1.0}, map[string]any{"options": []any{"a", "b"}}, true},
		{"number.a", map[string]any{"min": 0.0, "max": 10.0, "step": 1.0}, map[string]any{"min": 1.0, "max": 20.0, "step": 2.0}, true},
		{"climate.a", map[string]any{"target_temp_step": 1.0, "supported_features": 1.0}, map[string]any{"target_temp_step": 0.5, "supported_features": 4.0}, true},
		{"water_heater.a", map[string]any{"operation_list": []any{"eco"}}, map[string]any{"operation_list": []any{"eco", "off"}}, true},
		// media_player/const.py at 2026.12.2: SEEK 2, VOLUME_SET 4.
		{"media_player.a", map[string]any{"supported_features": 4.0}, map[string]any{"supported_features": 6.0}, true},
		{"media_player.a", map[string]any{"supported_features": 2.0}, map[string]any{"supported_features": 6.0}, false},
		{"select.a", map[string]any{"options": []any{"a"}}, map[string]any{"options": []any{"a", "b"}}, false},
	} {
		before, after := entity(c.id, state(c.id, "x", c.before)).Desc(), entity(c.id, state(c.id, "x", c.after)).Desc()
		if got := reflect.DeepEqual(before, after); got != c.same {
			t.Errorf("%s from %v to %v: the same description %v, want %v", c.id, c.before, c.after, got, c.same)
		}
	}
}

// conditionFlags are the flags in a row file's "features" conditions, such as
// features: {any: [STREAM]}. The Matter features a cluster declares are a
// list, in CamelCase.
var conditionFlags = regexp.MustCompile(`features:\s*\{([^}]*)\}`)

// TestReadFeaturesAreTheRows: the flags the description keeps are the ones
// go-hamapping's rows ask for, read from the module's own row files.
func TestReadFeaturesAreTheRows(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "sukramj.dev/go-hamapping").Output()
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(strings.TrimSpace(string(out)), "rows", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no row files: %v", err)
	}
	want := map[string][]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var flags []string
		for _, m := range conditionFlags.FindAllSubmatch(b, -1) {
			flags = append(flags, regexp.MustCompile(`[A-Z_]{2,}`).FindAllString(string(m[1]), -1)...)
		}
		slices.Sort(flags)
		if flags = slices.Compact(flags); len(flags) > 0 {
			want[strings.TrimSuffix(filepath.Base(f), ".yaml")] = flags
		}
	}
	if !reflect.DeepEqual(adapt.ReadFeatures, want) {
		t.Errorf("the description keeps\n%v\nthe rows read\n%v", adapt.ReadFeatures, want)
	}
}

// TestCoverTiltEnds: a cover's open_tilt_position, closed_tilt_positions,
// tilt_start_angle and tilt_end_angle reach Description.Extra unchanged,
// so go-hamapping folds the tilt onto Matter's axis by the cover's own ends
// (go-hamapping changelog.md [0.15.0], "What a host must do"; the values of
// its rows_cover_test.go TestCoverTiltFolds, "50/[0,100]", at v0.23.0):
// open at 50 and closed at both ends, Home Assistant's 25 and 75 are half
// closed and 50 open. Without them the default ends hold, 100 - position.
func TestCoverTiltEnds(t *testing.T) {
	ends := map[string]any{"open_tilt_position": 50.0, "closed_tilt_positions": []any{0.0, 100.0}, "tilt_start_angle": -90.0, "tilt_end_angle": 90.0}
	attrs := map[string]any{"device_class": "blind", "supported_features": 128.0}
	maps.Copy(attrs, ends)
	ex := entity("cover.t", state("cover.t", "open", attrs)).Desc().Extra
	for k, v := range ends {
		if !reflect.DeepEqual(ex[k], v) {
			t.Errorf("extra %s = %#v, want %#v", k, ex[k], v)
		}
	}
	for _, c := range []struct {
		name  string
		attrs map[string]any
		tilt  map[float64]uint16 // Home Assistant position -> CurrentPositionTiltPercent100ths
	}{
		{"own ends", map[string]any{"open_tilt_position": 50.0, "closed_tilt_positions": []any{0.0, 100.0}}, map[float64]uint16{25: 5000, 50: 0, 75: 5000, 100: 10000}},
		{"default ends", nil, map[float64]uint16{25: 7500, 50: 5000, 100: 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for pos, want := range c.tilt {
				a := map[string]any{"device_class": "blind", "supported_features": 128.0, "current_tilt_position": pos}
				maps.Copy(a, c.attrs)
				st := state("cover.t", "open", a)
				e := entity("cover.t", st)
				p, verdicts, err := hamapping.Map(surface.Policies(), adapt.OwnDevice("cover.t", c.name), []model.Entity{e})
				if err != nil {
					t.Fatal(err)
				}
				if len(verdicts) != 1 || verdicts[0].Row != "cover/window_covering" {
					t.Fatalf("verdicts %+v", verdicts)
				}
				if _, err := p.Build(context.Background()); err != nil {
					t.Fatalf("build: %v", err)
				}
				got := -1 // no tilt position patched
				for _, patch := range p.Apply(context.Background(), e.Key(), adapt.State(st)) {
					if wp, ok := patch.Value.(wcdef.Patch); ok && wp.CurrentPositionTiltPercent100ths != nil && !wp.CurrentPositionTiltPercent100ths.Null {
						got = int(wp.CurrentPositionTiltPercent100ths.Value)
					}
				}
				p.Close()
				if got != int(want) {
					t.Errorf("position %v: tilt %v, want %d", pos, got, want)
				}
			}
		})
	}
}

func TestState(t *testing.T) {
	st := adapt.State(state("light.a", "on", map[string]any{
		"brightness": 180.0, "color_temp_kelvin": 2702.0, "color_temp": 370.0, "hs_color": []any{28.4, 65.7}, "xy_color": []any{0.526, 0.387}, "color_mode": "color_temp",
	}))
	if st.Value != "on" || !st.Available || st.Extra["color_temp"] != 2702.0 {
		t.Fatalf("light state %+v", st)
	}
	if c := st.Extra["color"].(map[string]any); c["h"] != 28.4 || c["s"] != 65.7 || c["x"] != 0.526 || c["y"] != 0.387 {
		t.Fatalf("color %+v", c)
	}
	off := adapt.State(state("light.a", "off", map[string]any{"color_temp": 370.0, "hs_color": nil}))
	if _, ok := off.Extra["color_temp"]; ok || off.Extra["color"] != nil {
		t.Fatalf("off light %+v", off.Extra)
	}
	if st := adapt.State(state("sensor.a", ha.StateUnavailable, nil)); st.Available {
		t.Fatalf("unavailable is available: %+v", st)
	}
	// unknown is no value, not an outage.
	if st := adapt.State(state("sensor.a", ha.StateUnknown, nil)); !st.Available || st.Value != ha.StateUnknown {
		t.Fatalf("unknown %+v", st)
	}
	if st := adapt.State(nil); st.Available || st.Value != nil {
		t.Fatalf("nil state %+v", st)
	}
	fan := adapt.State(state("fan.a", "on", map[string]any{"percentage": 50.0, "oscillating": true}))
	if fan.Extra["percentage"] != 50.0 || fan.Extra["oscillating"] != true {
		t.Fatalf("fan state %+v", fan)
	}
}

func cmd(id, method, payload string) model.Command {
	e := entity(id, state(id, "on", map[string]any{}))
	return model.Command{Entity: e, Method: method, Payload: []byte(payload)}
}

func TestService(t *testing.T) {
	climate := state("climate.a", "heat_cool", map[string]any{"target_temp_low": 19.0, "target_temp_high": 24.0})
	// water_heater/const.py:70-76: TARGET_TEMPERATURE 1, OPERATION_MODE 2,
	// ON_OFF 8.
	heater := state("water_heater.a", "eco", map[string]any{"supported_features": 11.0, "operation_list": []any{"off", "eco", "performance"}})
	heaterNoOnOff := state("water_heater.a", "off", map[string]any{"supported_features": 3.0, "operation_list": []any{"off", "eco"}})
	heaterNoOffMode := state("water_heater.a", "eco", map[string]any{"supported_features": 11.0, "operation_list": []any{"eco"}})
	heaterBounds := state("water_heater.a", "eco", map[string]any{"supported_features": 11.0, "min_temp": 43.5, "max_temp": 60.0})
	heaterMax := state("water_heater.a", "eco", map[string]any{"supported_features": 11.0, "max_temp": 60.0})
	muted := state("media_player.a", "on", map[string]any{"is_volume_muted": true})
	// vacuum/const.py:55-71: STOP 8, RETURN_HOME 16, STATE 4096, START 8192.
	vacuumHome := state("vacuum.a", "cleaning", map[string]any{"supported_features": 12316.0})
	vacuumStop := state("vacuum.a", "cleaning", map[string]any{"supported_features": 12296.0})
	vacuumBare := state("vacuum.a", "cleaning", map[string]any{"supported_features": 12288.0})
	for _, c := range []struct {
		cmd  model.Command
		cur  *ha.State
		want ha.ServiceCall
	}{
		{cmd("light.a", "", `{"state":"OFF"}`), nil, ha.ServiceCall{Domain: "light", Service: "turn_off", EntityID: "light.a"}},
		{cmd("light.a", "", `{"state":"ON"}`), nil, ha.ServiceCall{Domain: "light", Service: "turn_on", EntityID: "light.a"}},
		{cmd("light.a", "", `{"state":"ON","brightness":127.99}`), nil, ha.ServiceCall{Domain: "light", Service: "turn_on", EntityID: "light.a", Data: map[string]any{"brightness": 128}}},
		{cmd("light.a", "", `{"state":"ON","color_temp":2702.7}`), nil, ha.ServiceCall{Domain: "light", Service: "turn_on", EntityID: "light.a", Data: map[string]any{"color_temp_kelvin": 2703}}},
		{cmd("light.a", "", `{"state":"ON","color":{"h":30.5,"s":60}}`), nil, ha.ServiceCall{Domain: "light", Service: "turn_on", EntityID: "light.a", Data: map[string]any{"hs_color": []float64{30.5, 60}}}},
		{cmd("light.a", "", `{"state":"ON","color":{"x":0.3,"y":0.4}}`), nil, ha.ServiceCall{Domain: "light", Service: "turn_on", EntityID: "light.a", Data: map[string]any{"xy_color": []float64{0.3, 0.4}}}},
		{cmd("light.a", "", `{"state":"ON","color":{"r":255,"g":127.6,"b":-3}}`), nil, ha.ServiceCall{Domain: "light", Service: "turn_on", EntityID: "light.a", Data: map[string]any{"rgb_color": []int{255, 128, 0}}}},
		{cmd("switch.a", "", "ON"), nil, ha.ServiceCall{Domain: "switch", Service: "turn_on", EntityID: "switch.a"}},
		{cmd("switch.a", "", "OFF"), nil, ha.ServiceCall{Domain: "switch", Service: "turn_off", EntityID: "switch.a"}},
		{cmd("fan.a", "", "OFF"), nil, ha.ServiceCall{Domain: "fan", Service: "turn_off", EntityID: "fan.a"}},
		{cmd("fan.a", "percentage", "66"), nil, ha.ServiceCall{Domain: "fan", Service: "set_percentage", EntityID: "fan.a", Data: map[string]any{"percentage": 66}}},
		{cmd("fan.a", "preset_mode", "auto"), nil, ha.ServiceCall{Domain: "fan", Service: "set_preset_mode", EntityID: "fan.a", Data: map[string]any{"preset_mode": "auto"}}},
		{cmd("fan.a", "oscillation", "oscillate_on"), nil, ha.ServiceCall{Domain: "fan", Service: "oscillate", EntityID: "fan.a", Data: map[string]any{"oscillating": true}}},
		{cmd("fan.a", "oscillation", "oscillate_off"), nil, ha.ServiceCall{Domain: "fan", Service: "oscillate", EntityID: "fan.a", Data: map[string]any{"oscillating": false}}},
		{cmd("fan.a", "direction", "reverse"), nil, ha.ServiceCall{Domain: "fan", Service: "set_direction", EntityID: "fan.a", Data: map[string]any{"direction": "reverse"}}},
		{cmd("cover.a", "", "OPEN"), nil, ha.ServiceCall{Domain: "cover", Service: "open_cover", EntityID: "cover.a"}},
		{cmd("cover.a", "", "CLOSE"), nil, ha.ServiceCall{Domain: "cover", Service: "close_cover", EntityID: "cover.a"}},
		{cmd("cover.a", "", "STOP"), nil, ha.ServiceCall{Domain: "cover", Service: "stop_cover", EntityID: "cover.a"}},
		{cmd("cover.a", "set_position", "30"), nil, ha.ServiceCall{Domain: "cover", Service: "set_cover_position", EntityID: "cover.a", Data: map[string]any{"position": 30}}},
		{cmd("cover.a", "tilt", "120"), nil, ha.ServiceCall{Domain: "cover", Service: "set_cover_tilt_position", EntityID: "cover.a", Data: map[string]any{"tilt_position": 100}}},
		{cmd("cover.a", hamapping.MethodOpenTilt, "OPEN"), nil, ha.ServiceCall{Domain: "cover", Service: "open_cover_tilt", EntityID: "cover.a"}},
		{cmd("cover.a", hamapping.MethodCloseTilt, "CLOSE"), nil, ha.ServiceCall{Domain: "cover", Service: "close_cover_tilt", EntityID: "cover.a"}},
		{cmd("cover.a", hamapping.MethodStopTilt, "STOP"), nil, ha.ServiceCall{Domain: "cover", Service: "stop_cover_tilt", EntityID: "cover.a"}},
		{cmd("lock.a", "", "LOCK"), nil, ha.ServiceCall{Domain: "lock", Service: "lock", EntityID: "lock.a"}},
		{cmd("lock.a", "", "UNLOCK"), nil, ha.ServiceCall{Domain: "lock", Service: "unlock", EntityID: "lock.a"}},
		{cmd("climate.a", "mode", "heat_cool"), nil, ha.ServiceCall{Domain: "climate", Service: "set_hvac_mode", EntityID: "climate.a", Data: map[string]any{"hvac_mode": "heat_cool"}}},
		{cmd("climate.a", "temperature", "21.5"), nil, ha.ServiceCall{Domain: "climate", Service: "set_temperature", EntityID: "climate.a", Data: map[string]any{"temperature": 21.5}}},
		{cmd("climate.a", hamapping.MethodTemperatureRange, `{"target_temp_low":18,"target_temp_high":25.5}`), climate, ha.ServiceCall{Domain: "climate", Service: "set_temperature", EntityID: "climate.a", Data: map[string]any{"target_temp_low": 18.0, "target_temp_high": 25.5}}},
		{cmd("climate.a", hamapping.MethodTemperatureRange, `{"target_temp_low":17,"target_temp_high":21}`), nil, ha.ServiceCall{Domain: "climate", Service: "set_temperature", EntityID: "climate.a", Data: map[string]any{"target_temp_low": 17.0, "target_temp_high": 21.0}}},
		{cmd("climate.a", hamapping.MethodMode, "dry"), nil, ha.ServiceCall{Domain: "climate", Service: "set_hvac_mode", EntityID: "climate.a", Data: map[string]any{"hvac_mode": "dry"}}},
		{cmd("climate.a", hamapping.MethodFanMode, "medium"), nil, ha.ServiceCall{Domain: "climate", Service: "set_fan_mode", EntityID: "climate.a", Data: map[string]any{"fan_mode": "medium"}}},
		{cmd("climate.a", hamapping.MethodToggle, "TOGGLE"), nil, ha.ServiceCall{Domain: "climate", Service: "toggle", EntityID: "climate.a"}},
		{cmd("media_player.a", hamapping.MethodToggle, "TOGGLE"), nil, ha.ServiceCall{Domain: "media_player", Service: "toggle", EntityID: "media_player.a"}},
		{cmd("climate.a", hamapping.MethodTurnOn, "ON"), nil, ha.ServiceCall{Domain: "climate", Service: "turn_on", EntityID: "climate.a"}},
		{cmd("climate.a", hamapping.MethodTurnOff, "OFF"), nil, ha.ServiceCall{Domain: "climate", Service: "turn_off", EntityID: "climate.a"}},
		{cmd("button.a", hamapping.MethodPress, "PRESS"), nil, ha.ServiceCall{Domain: "button", Service: "press", EntityID: "button.a"}},
		{cmd("script.a", hamapping.MethodTurnOn, "RUN"), nil, ha.ServiceCall{Domain: "script", Service: "turn_on", EntityID: "script.a"}},
		{cmd("scene.a", hamapping.MethodTurnOn, "ACTIVATE"), nil, ha.ServiceCall{Domain: "scene", Service: "turn_on", EntityID: "scene.a"}},
		{cmd("automation.a", hamapping.MethodTrigger, "TRIGGER"), nil, ha.ServiceCall{Domain: "automation", Service: "trigger", EntityID: "automation.a"}},
		{cmd("select.a", hamapping.MethodSelectOption, "Movie night"), nil, ha.ServiceCall{Domain: "select", Service: "select_option", EntityID: "select.a", Data: map[string]any{"option": "Movie night"}}},
		{cmd("vacuum.a", hamapping.MethodRunMode, "1"), nil, ha.ServiceCall{Domain: "vacuum", Service: "start", EntityID: "vacuum.a"}},
		{cmd("vacuum.a", hamapping.MethodRunMode, "0"), vacuumHome, ha.ServiceCall{Domain: "vacuum", Service: "return_to_base", EntityID: "vacuum.a"}},
		{cmd("vacuum.a", hamapping.MethodRunMode, "0"), vacuumStop, ha.ServiceCall{Domain: "vacuum", Service: "stop", EntityID: "vacuum.a"}},
		{cmd("vacuum.a", hamapping.MethodPause, "PAUSE"), nil, ha.ServiceCall{Domain: "vacuum", Service: "pause", EntityID: "vacuum.a"}},
		{cmd("vacuum.a", hamapping.MethodResume, "START"), nil, ha.ServiceCall{Domain: "vacuum", Service: "start", EntityID: "vacuum.a"}},
		{cmd("vacuum.a", hamapping.MethodGoHome, "RETURN_TO_BASE"), nil, ha.ServiceCall{Domain: "vacuum", Service: "return_to_base", EntityID: "vacuum.a"}},
		{cmd("valve.a", hamapping.MethodOpenValve, "OPEN"), nil, ha.ServiceCall{Domain: "valve", Service: "open_valve", EntityID: "valve.a"}},
		{cmd("valve.a", hamapping.MethodCloseValve, "CLOSE"), nil, ha.ServiceCall{Domain: "valve", Service: "close_valve", EntityID: "valve.a"}},
		{cmd("water_heater.a", hamapping.MethodOperationMode, "off"), heater, ha.ServiceCall{Domain: "water_heater", Service: "set_operation_mode", EntityID: "water_heater.a", Data: map[string]any{"operation_mode": "off"}}},
		{cmd("water_heater.a", hamapping.MethodOperationMode, "on"), heater, ha.ServiceCall{Domain: "water_heater", Service: "turn_on", EntityID: "water_heater.a"}},
		{cmd("water_heater.a", hamapping.MethodOperationMode, "on"), heaterNoOnOff, ha.ServiceCall{Domain: "water_heater", Service: "set_operation_mode", EntityID: "water_heater.a", Data: map[string]any{"operation_mode": "eco"}}},
		{cmd("water_heater.a", hamapping.MethodOperationMode, "off"), heaterNoOffMode, ha.ServiceCall{Domain: "water_heater", Service: "turn_off", EntityID: "water_heater.a"}},
		{cmd("water_heater.a", hamapping.MethodTemperature, "55.5"), nil, ha.ServiceCall{Domain: "water_heater", Service: "set_temperature", EntityID: "water_heater.a", Data: map[string]any{"temperature": 55.5}}},
		// Clamped to min_temp and max_temp; an absent bound clamps nothing.
		{cmd("water_heater.a", hamapping.MethodTemperature, "75"), heaterBounds, ha.ServiceCall{Domain: "water_heater", Service: "set_temperature", EntityID: "water_heater.a", Data: map[string]any{"temperature": 60.0}}},
		{cmd("water_heater.a", hamapping.MethodTemperature, "20"), heaterBounds, ha.ServiceCall{Domain: "water_heater", Service: "set_temperature", EntityID: "water_heater.a", Data: map[string]any{"temperature": 43.5}}},
		{cmd("water_heater.a", hamapping.MethodTemperature, "50"), heaterBounds, ha.ServiceCall{Domain: "water_heater", Service: "set_temperature", EntityID: "water_heater.a", Data: map[string]any{"temperature": 50.0}}},
		{cmd("water_heater.a", hamapping.MethodTemperature, "20"), heaterMax, ha.ServiceCall{Domain: "water_heater", Service: "set_temperature", EntityID: "water_heater.a", Data: map[string]any{"temperature": 20.0}}},
		{cmd("water_heater.a", hamapping.MethodTemperature, "75"), heaterMax, ha.ServiceCall{Domain: "water_heater", Service: "set_temperature", EntityID: "water_heater.a", Data: map[string]any{"temperature": 60.0}}},
		{cmd("media_player.a", hamapping.MethodTurnOn, "ON"), nil, ha.ServiceCall{Domain: "media_player", Service: "turn_on", EntityID: "media_player.a"}},
		{cmd("media_player.a", hamapping.MethodTurnOff, "OFF"), nil, ha.ServiceCall{Domain: "media_player", Service: "turn_off", EntityID: "media_player.a"}},
		{cmd("media_player.a", hamapping.MethodVolumeMute, "true"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_mute", EntityID: "media_player.a", Data: map[string]any{"is_volume_muted": true}}},
		{cmd("media_player.a", hamapping.MethodVolumeMute, "false"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_mute", EntityID: "media_player.a", Data: map[string]any{"is_volume_muted": false}}},
		{cmd("media_player.a", hamapping.MethodVolumeLevel, "127"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_set", EntityID: "media_player.a", Data: map[string]any{"volume_level": 0.5}}},
		{cmd("media_player.a", hamapping.MethodVolumeLevel, "254"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_set", EntityID: "media_player.a", Data: map[string]any{"volume_level": 1.0}}},
		{cmd("media_player.a", hamapping.MethodVolumeLevel, "200"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_set", EntityID: "media_player.a", Data: map[string]any{"volume_level": 0.79}}},
		{cmd("media_player.a", hamapping.MethodMediaPlay, "PLAY"), nil, ha.ServiceCall{Domain: "media_player", Service: "media_play", EntityID: "media_player.a"}},
		{cmd("media_player.a", hamapping.MethodMediaPause, "PAUSE"), nil, ha.ServiceCall{Domain: "media_player", Service: "media_pause", EntityID: "media_player.a"}},
		{cmd("media_player.a", hamapping.MethodMediaStop, "STOP"), nil, ha.ServiceCall{Domain: "media_player", Service: "media_stop", EntityID: "media_player.a"}},
		{cmd("media_player.a", hamapping.MethodKey, "65"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_up", EntityID: "media_player.a"}},
		{cmd("media_player.a", hamapping.MethodKey, "66"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_down", EntityID: "media_player.a"}},
		{cmd("media_player.a", hamapping.MethodKey, "67"), muted, ha.ServiceCall{Domain: "media_player", Service: "volume_mute", EntityID: "media_player.a", Data: map[string]any{"is_volume_muted": false}}},
		{cmd("media_player.a", hamapping.MethodKey, "67"), nil, ha.ServiceCall{Domain: "media_player", Service: "volume_mute", EntityID: "media_player.a", Data: map[string]any{"is_volume_muted": true}}},
		{cmd("media_player.a", hamapping.MethodKey, "64"), nil, ha.ServiceCall{Domain: "media_player", Service: "toggle", EntityID: "media_player.a"}},
	} {
		got, err := adapt.Service(c.cmd, c.cur)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q %s: %+v %v, want %+v", c.cmd.Entity.Key(), c.cmd.Method, c.cmd.Payload, got, err, c.want)
		}
	}
	for _, c := range []model.Command{
		cmd("switch.a", "", "MAYBE"),
		cmd("light.a", "", "not json"),
		cmd("cover.a", "set_position", "x"),
		cmd("climate.a", "temperature_low", "18"),
		cmd("climate.a", hamapping.MethodTemperatureRange, "18"),
		cmd("climate.a", hamapping.MethodTemperatureRange, `{"target_temp_low":18}`),
		cmd("climate.a", hamapping.MethodTemperatureRange, `{"target_temp_low":"18","target_temp_high":24}`),
		cmd("climate.a", "mode", ""),
		cmd("fan.a", "direction", "sideways"),
		cmd("fan.a", "oscillation", "maybe"),
		cmd("media_player.a", "", "ON"),
		cmd("climate.a", hamapping.MethodFanMode, ""),
		cmd("climate.a", hamapping.MethodPresetMode, "eco"),
		cmd("select.a", hamapping.MethodSelectOption, ""),
		cmd("vacuum.a", hamapping.MethodRunMode, "2"),
		cmd("water_heater.a", hamapping.MethodOperationMode, "on"),
		cmd("water_heater.a", hamapping.MethodOperationMode, "eco"),
		cmd("water_heater.a", hamapping.MethodTemperature, "hot"),
		cmd("media_player.a", hamapping.MethodVolumeMute, "maybe"),
		cmd("media_player.a", hamapping.MethodVolumeLevel, "loud"),
		cmd("media_player.a", hamapping.MethodKey, "68"),
		cmd("media_player.a", hamapping.MethodKey, "x"),
		cmd("button.a", hamapping.MethodTurnOn, "ON"),
		{},
	} {
		if _, err := adapt.Service(c, nil); !errors.Is(err, adapt.ErrCommand) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	// A vacuum with neither RETURN_HOME nor STOP has no service for Idle.
	if _, err := adapt.Service(cmd("vacuum.a", hamapping.MethodRunMode, "0"), vacuumBare); !errors.Is(err, adapt.ErrCommand) {
		t.Errorf("vacuum idle without return_to_base or stop: %v", err)
	}
	// A water heater with neither ON_OFF nor an operation mode to turn
	// on to, nor an "off" mode to turn off to.
	bare := state("water_heater.a", "off", map[string]any{"supported_features": 3.0, "operation_list": []any{"off"}})
	if _, err := adapt.Service(cmd("water_heater.a", hamapping.MethodOperationMode, "on"), bare); !errors.Is(err, adapt.ErrCommand) {
		t.Errorf("water heater on without a mode: %v", err)
	}
	bare = state("water_heater.a", "eco", map[string]any{"supported_features": 3.0, "operation_list": []any{"eco"}})
	if _, err := adapt.Service(cmd("water_heater.a", hamapping.MethodOperationMode, "off"), bare); !errors.Is(err, adapt.ErrCommand) {
		t.Errorf("water heater off without a mode: %v", err)
	}
}

// TestServiceClampsOutOfRange: a number beyond the int range clamps to the
// bound it passed, on every architecture — converted first, 1e300 was the
// minimum int on amd64 and 3e9 one beyond int32 on 386 and arm/v7
// (GOARCH=386 go test ./internal/adapt holds the second).
func TestServiceClampsOutOfRange(t *testing.T) {
	light := func(data map[string]any) ha.ServiceCall {
		return ha.ServiceCall{Domain: "light", Service: "turn_on", EntityID: "light.a", Data: data}
	}
	for _, c := range []struct {
		cmd  model.Command
		want ha.ServiceCall
	}{
		{cmd("light.a", "", `{"brightness":1e300}`), light(map[string]any{"brightness": 255})},
		{cmd("light.a", "", `{"brightness":3e9}`), light(map[string]any{"brightness": 255})},
		{cmd("light.a", "", `{"brightness":-3e9}`), light(map[string]any{"brightness": 0})},
		{cmd("light.a", "", `{"brightness":-1e300}`), light(map[string]any{"brightness": 0})},
		{cmd("light.a", "", `{"color":{"r":1e300,"g":3e9,"b":-3e9}}`), light(map[string]any{"rgb_color": []int{255, 255, 0}})},
		{cmd("light.a", "", `{"color_temp":1e300}`), light(map[string]any{"color_temp_kelvin": 1000000})},
		{cmd("light.a", "", `{"color_temp":3e9}`), light(map[string]any{"color_temp_kelvin": 1000000})},
		{cmd("light.a", "", `{"color_temp":1e6}`), light(map[string]any{"color_temp_kelvin": 1000000})},
		{cmd("light.a", "", `{"color_temp":15.3}`), light(map[string]any{"color_temp_kelvin": 15})},
		{cmd("light.a", "", `{"color_temp":0.4}`), light(map[string]any{"color_temp_kelvin": 15})},
		{cmd("cover.a", hamapping.MethodSetPosition, "1e300"), ha.ServiceCall{Domain: "cover", Service: "set_cover_position", EntityID: "cover.a", Data: map[string]any{"position": 100}}},
		{cmd("cover.a", hamapping.MethodSetPosition, "3e9"), ha.ServiceCall{Domain: "cover", Service: "set_cover_position", EntityID: "cover.a", Data: map[string]any{"position": 100}}},
		{cmd("cover.a", hamapping.MethodTilt, "-3e9"), ha.ServiceCall{Domain: "cover", Service: "set_cover_tilt_position", EntityID: "cover.a", Data: map[string]any{"tilt_position": 0}}},
		{cmd("fan.a", hamapping.MethodPercentage, "1e300"), ha.ServiceCall{Domain: "fan", Service: "set_percentage", EntityID: "fan.a", Data: map[string]any{"percentage": 100}}},
		{cmd("fan.a", hamapping.MethodPercentage, "3e9"), ha.ServiceCall{Domain: "fan", Service: "set_percentage", EntityID: "fan.a", Data: map[string]any{"percentage": 100}}},
	} {
		got, err := adapt.Service(c.cmd, nil)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q %s: %+v %v, want %+v", c.cmd.Entity.Key(), c.cmd.Method, c.cmd.Payload, got, err, c.want)
		}
	}
}

// TestAppliedStateIsNotACommand: a state Home Assistant reports reaches the
// device without coming back as a command (no echo loop); the controller's
// side of the round trip is the end-to-end test's (internal/bridge).
func TestAppliedStateIsNotACommand(t *testing.T) {
	st := state("switch.coffee", "off", map[string]any{"device_class": "outlet"})
	e := entity("switch.coffee", st)
	p, _, err := hamapping.Map(surface.Policies(), adapt.OwnDevice("switch.coffee", "Coffee"), []model.Entity{e})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got []model.Command
	p.OnChange(func(_ context.Context, c model.Command) error { got = append(got, c); return nil })
	p.Apply(context.Background(), "switch.coffee", adapt.State(st))
	if len(got) != 0 {
		t.Fatalf("an applied state was handed out: %+v", got)
	}
}

// TestOptionNotTrimmed: a value go-hamapping takes from the entity's own
// option list goes back to Home Assistant byte for byte — "Eco " beside
// "Eco" is another option.
func TestOptionNotTrimmed(t *testing.T) {
	for _, c := range []struct {
		id, method, key string
	}{
		{"select.a", hamapping.MethodSelectOption, "option"},
		{"fan.a", hamapping.MethodPresetMode, "preset_mode"},
		{"climate.a", hamapping.MethodFanMode, "fan_mode"},
	} {
		for _, opt := range []string{"Eco ", " Boost", "\tx\n"} {
			sc, err := adapt.Service(cmd(c.id, c.method, opt), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := sc.Data[c.key]; got != opt {
				t.Errorf("%s: the controller chose %q, %s carries %q", c.id, opt, c.key, got)
			}
		}
		if _, err := adapt.Service(cmd(c.id, c.method, "  "), nil); err == nil {
			t.Errorf("%s: a blank option was sent", c.id)
		}
	}
}

// TestHostileText: Home Assistant's free text reaches the model without
// control and bidirectional control characters — the device's name,
// manufacturer, model, versions, serial and area, an own device's name,
// and the entity's name from the registry, the friendly_name or the web
// UI; the joiners stay. An option keeps its bytes (it goes back to Home
// Assistant).
func TestHostileText(t *testing.T) {
	const bad = "A\x00B\nC\x1b[31m\u202eevil\u2066\u200e\u0085"
	const clean = "AB C[31mevil"
	areas := map[string]string{"k": "Kü\u202eche"}
	d := adapt.Device(&ha.DeviceEntry{
		ID: "d1", NameByUser: bad, Manufacturer: "V\x00\a" + bad, Model: bad, ModelID: bad,
		SWVersion: bad, HWVersion: bad, SerialNumber: "S\r\n" + bad, AreaID: "k",
	}, areas)
	for what, got := range map[string]string{
		"name": d.Name.Default, "manufacturer": d.Manufacturer, "model": d.Model, "model id": d.ModelID,
		"sw version": d.SWVersion, "hw version": d.HWVersion, "serial": d.SerialNumber, "area": d.SuggestedArea,
	} {
		if !text.Safe(got) {
			t.Errorf("device %s %q", what, got)
		}
	}
	if d.Name.Default != clean || d.SerialNumber != "S  "+clean {
		t.Errorf("device name %q, serial %q", d.Name.Default, d.SerialNumber)
	}
	if own := adapt.OwnDevice("light.a", bad); own.Name.Default != clean {
		t.Errorf("own device %q", own.Name.Default)
	}
	st := state("select.a", "x", map[string]any{"friendly_name": bad, "options": []any{"Eco\u202e", "x"}})
	dev := adapt.OwnDevice("select.a", "a")
	for name, in := range map[string]adapt.Input{
		"friendly_name": {EntityID: "select.a", State: st, Device: dev},
		"registry name": {EntityID: "select.a", State: st, Device: dev, Registry: &ha.EntityEntry{Name: bad}},
		"original_name": {EntityID: "select.a", State: st, Device: dev, Registry: &ha.EntityEntry{OriginalName: bad}},
		"web UI name":   {EntityID: "select.a", State: st, Device: dev, Name: bad},
	} {
		e := adapt.Entity(in)
		if got := e.Description.Name.Default; got != clean {
			t.Errorf("%s: entity name %q", name, got)
		}
		if e.Description.Options == nil || e.Description.Options.Codes[0] != "Eco\u202e" {
			t.Errorf("%s: options %v", name, e.Description.Options)
		}
	}
	if got := adapt.Device(&ha.DeviceEntry{ID: "d", Name: "Café \U0001F469\u200d\U0001F4BB"}, nil).Name.Default; got != "Café \U0001F469\u200d\U0001F4BB" {
		t.Errorf("the joiner was dropped: %q", got)
	}
}

// TestUnsafeOnlyRegistryName: a registry name made only of unsafe
// characters cleans to "" and falls through to the entity's other names,
// not to its device's (an empty name).
func TestUnsafeOnlyRegistryName(t *testing.T) {
	st := state("switch.a", "on", map[string]any{"friendly_name": "Kaffee"})
	dev := adapt.OwnDevice("switch.a", "Küche")
	for name, c := range map[string]struct {
		reg  *ha.EntityEntry
		want string
	}{
		"to friendly_name": {&ha.EntityEntry{Name: "\u202e\x00 "}, "Kaffee"},
		"to original_name": {&ha.EntityEntry{Name: "\u2066\u2069", OriginalName: "Maschine"}, "Maschine"},
		"main feature":     {&ha.EntityEntry{Name: "\x1b", DeviceID: "d"}, ""},
	} {
		if got := adapt.Entity(adapt.Input{EntityID: "switch.a", State: st, Device: dev, Registry: c.reg}).Description.Name.Default; got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// TestEntityNameShapes: Home Assistant 2026.11's registry list carries no
// has_entity_name and an original_name without the device's name; the
// older lists carry the key, and without it an original_name the
// friendly_name holds as well. The device's name is composed by
// go-hamapping, so the entity's must not carry it again.
func TestEntityNameShapes(t *testing.T) {
	yes, no := true, false
	st := state("switch.a", "on", map[string]any{"friendly_name": "Küche Kaffee"})
	dev := adapt.OwnDevice("switch.a", "Küche")
	for name, c := range map[string]struct {
		reg  *ha.EntityEntry
		want string
	}{
		"2026.11: own name":                 {&ha.EntityEntry{DeviceID: "d", OriginalName: "Kaffee"}, "Kaffee"},
		"2026.11: main feature":             {&ha.EntityEntry{DeviceID: "d"}, ""},
		"2026.11: no device, original_name": {&ha.EntityEntry{OriginalName: "Kaffee"}, "Kaffee"},
		"2026.11: no device, no name":       {&ha.EntityEntry{}, "Küche Kaffee"},
		"older: has_entity_name":            {&ha.EntityEntry{DeviceID: "d", HasEntityName: &yes, OriginalName: "Kaffee"}, "Kaffee"},
		"older: main feature":               {&ha.EntityEntry{DeviceID: "d", HasEntityName: &yes}, ""},
		"older: without has_entity_name":    {&ha.EntityEntry{DeviceID: "d", HasEntityName: &no, OriginalName: "Küche Kaffeemaschine"}, "Küche Kaffee"},
	} {
		if got := adapt.Entity(adapt.Input{EntityID: "switch.a", State: st, Device: dev, Registry: c.reg}).Description.Name.Default; got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// TestEntityNameFixture: against the fixtures, which mirror 2026.12.2, an
// entity of a device takes its own name, not the friendly_name that
// already carries the device's; the main feature's is empty; a camera
// without a device and without an original_name keeps its friendly_name.
func TestEntityNameFixture(t *testing.T) {
	var regs struct{ Result []ha.EntityEntry }
	var states struct{ Result []ha.State }
	for file, v := range map[string]any{"entity_registry_list.json": &regs, "get_states.json": &states} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "ha", file))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	name := func(id string) string {
		in := adapt.Input{EntityID: id, Device: adapt.OwnDevice(id, "x")}
		for i := range regs.Result {
			if regs.Result[i].EntityID == id {
				in.Registry = &regs.Result[i]
			}
		}
		for i := range states.Result {
			if states.Result[i].EntityID == id {
				in.State = &states.Result[i]
			}
		}
		if in.Registry == nil || in.State == nil {
			t.Fatalf("%s not in the fixtures", id)
		}
		return adapt.Entity(in).Description.Name.Default
	}
	for id, want := range map[string]string{
		"sensor.living_temperature": "Temperature",
		"light.kitchen":             "",
		"camera.front_door":         "Front door",
	} {
		if got := name(id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}
