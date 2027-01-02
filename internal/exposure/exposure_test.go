// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package exposure

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	fabricui "thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
	"thingfabric.dev/go-ha2fabric/internal/plan"
	"thingfabric.dev/go-ha2fabric/internal/selection"
)

// model is a read model as a sync of the fixtures leaves it.
type model struct{ v bridge.View }

func (m model) View() bridge.View { return m.v }

// synced is the fixtures through plan.Dry and plan.Candidates under in,
// with one label finding first seen at since.
func synced(t *testing.T, in plan.Input, since time.Time) model {
	t.Helper()
	var s ha.Snapshot
	for name, v := range map[string]any{
		"entity_registry_list.json": &s.Entities, "device_registry_list.json": &s.Devices, "area_registry_list.json": &s.Areas, "label_registry_list.json": &s.Labels,
		"get_states.json": &s.States, "get_config.json": &s.Config, "expose_entity_list.json": &s.Exposed,
	} {
		if err := json.Unmarshal(hatest.Fixture(t, name), v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return model{bridge.View{
		Snapshot: &s, Verdicts: plan.Dry(&s, in), All: plan.Candidates(&s, in),
		Warnings: []bridge.Warning{{Code: plan.WarnLabelUnresolved, Message: "label \"Later\" names no Home Assistant label", Since: since}},
	}}
}

func TestProvider(t *testing.T) {
	ctx := context.Background()
	in := func() plan.Input { return plan.Input{Rule: expose.Rule{Assist: true}} }
	since := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	m := synced(t, in(), since)
	p := New(m, Options{Input: in})

	items, err := p.List(ctx)
	if err != nil || len(items) != len(m.v.Verdicts) {
		t.Fatalf("list: %d items, %d verdicts, %v", len(items), len(m.v.Verdicts), err)
	}
	for _, it := range items {
		if it.Fields[fieldVerdict] == "" || it.Fields[fieldVerdict] != it.Verdict.State.String() {
			t.Errorf("%s: verdict field %q", it.Key, it.Fields[fieldVerdict])
		}
	}
	if _, err := p.Preview(ctx, []fabricui.Update{{Key: "light.nowhere", Enabled: true}}); !errors.Is(err, fabricui.ErrUnknownItem) {
		t.Fatalf("preview of an unknown key: %v", err)
	}
	if _, err := p.Apply(ctx, []fabricui.Update{{Key: "light.kitchen"}}); err == nil {
		t.Fatal("apply without a store")
	}
	ws := p.Warnings(ctx)
	if len(ws) != 1 || ws[0].Code != plan.WarnLabelUnresolved || !ws[0].Since.Equal(since) {
		t.Fatalf("warnings %+v", ws)
	}
}

// TestProviderApply: an override that repeats the rule's word is no
// override; one that differs is stored.
func TestProviderApply(t *testing.T) {
	ctx := context.Background()
	sel, err := selection.Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	in := func() plan.Input { return plan.Effective(expose.Rule{Assist: true}, sel, false, nil) }
	p := New(synced(t, in(), time.Now()), Options{Input: in, Selection: sel})
	n, err := p.Apply(ctx, []fabricui.Update{{Key: key(t, p, "light.kitchen"), Enabled: true}, {Key: key(t, p, "switch.coffee"), Enabled: false}})
	if err != nil || n != 2 {
		t.Fatalf("apply %d %v", n, err)
	}
	if e := in().On(p.view().snap).Rule.Overrides; len(e) != 1 || e["switch.coffee"] {
		t.Fatalf("overrides %v", e)
	}
	if ws := p.Warnings(ctx); len(ws) != 1 {
		t.Fatalf("warnings without a recovered file %+v", ws)
	}
}

// TestOffOutlivesDisabled: turned off while it is disabled, hidden or
// without a state in Home Assistant, an entity the rule exposes stays off
// when that is over; one the rule does not expose needs no override.
func TestOffOutlivesDisabled(t *testing.T) {
	for name, edit := range map[string]func(s *ha.Snapshot){
		"disabled": func(s *ha.Snapshot) { s.Entities[at(s, "light.kitchen")].DisabledBy = "user" },
		"hidden":   func(s *ha.Snapshot) { s.Entities[at(s, "light.kitchen")].HiddenBy = "user" },
		"no state": func(s *ha.Snapshot) {
			s.States = slices.DeleteFunc(s.States, func(st ha.State) bool { return st.EntityID == "light.kitchen" })
		},
	} {
		t.Run(name, func(t *testing.T) {
			sel, err := selection.Open("", nil)
			if err != nil {
				t.Fatal(err)
			}
			in := func() plan.Input { return plan.Effective(expose.Rule{Assist: true}, sel, false, nil) }
			m := synced(t, in(), time.Now())
			edit(m.v.Snapshot)
			m.v.Verdicts, m.v.All = plan.Dry(m.v.Snapshot, in()), plan.Candidates(m.v.Snapshot, in())
			p := New(m, Options{Input: in, Selection: sel})
			if _, err := p.Apply(t.Context(), []fabricui.Update{{Key: key(t, p, "light.kitchen")}, {Key: key(t, p, "sensor.outdoor")}}); err != nil {
				t.Fatal(err)
			}
			if e := sel.Entries(); len(e) != 1 {
				t.Fatalf("overrides %+v", e)
			}
			if on, set := in().On(m.v.Snapshot).Rule.Overrides["light.kitchen"]; on || !set {
				t.Fatal("the entity is exposed once it is back")
			}
		})
	}
}

// key is the key of entity id's item on the page.
func key(t *testing.T, p *Provider, id string) string {
	t.Helper()
	items, err := p.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i := range items {
		if it := &items[i]; it.Fields[fieldEntityID] == id {
			return it.Key
		}
	}
	t.Fatalf("no item for %s", id)
	return ""
}

// at is entity id's place in the snapshot's registry.
func at(s *ha.Snapshot, id string) int {
	return slices.IndexFunc(s.Entities, func(e ha.EntityEntry) bool { return e.EntityID == id })
}

// TestProviderBeforeSync: before the first sync there is nothing to
// list, and nothing to change.
func TestProviderBeforeSync(t *testing.T) {
	p := New(model{}, Options{Input: func() plan.Input { return plan.Input{} }})
	if items, err := p.List(context.Background()); err != nil || len(items) != 0 {
		t.Fatalf("list %v %v", items, err)
	}
	if _, err := p.Preview(context.Background(), []fabricui.Update{{Key: "light.kitchen"}}); err == nil {
		t.Fatal("preview before the first sync")
	}
	if ws := p.Warnings(context.Background()); ws != nil {
		t.Fatalf("warnings %+v", ws)
	}
}

// TestListShowsWhatIsStored: once Apply has returned, the list, the preview
// and the next Apply start from what is stored, also when no sync follows
// (Home Assistant is away): a stale page's update cannot pass for a current
// one.
func TestListShowsWhatIsStored(t *testing.T) {
	sel, err := selection.Open("", nil)
	if err != nil {
		t.Fatal(err)
	}
	in := func() plan.Input { return plan.Effective(expose.Rule{Assist: true}, sel, false, nil) }
	p := New(synced(t, in(), time.Now()), Options{Input: in, Selection: sel})
	item := func(id string) fabricui.Item {
		t.Helper()
		items, err := p.List(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if it.Fields[fieldEntityID] == id {
				return it
			}
		}
		t.Fatalf("no item of %s", id)
		return fabricui.Item{}
	}
	apply := func(us ...fabricui.Update) {
		t.Helper()
		if _, err := p.Apply(t.Context(), us); err != nil {
			t.Fatal(err)
		}
	}
	light, outdoor := item("light.kitchen"), item("sensor.outdoor")
	if !light.Enabled || outdoor.Enabled || outdoor.Verdict.State.String() != "mappable" {
		t.Fatalf("the fixtures: light on %v, outdoor on %v, %s", light.Enabled, outdoor.Enabled, outdoor.Verdict.State)
	}
	name := "Mine"
	apply(fabricui.Update{Key: light.Key}, fabricui.Update{Key: outdoor.Key, Enabled: true, Name: &name})
	if it := item("light.kitchen"); it.Enabled || it.Source != expose.SourceOverrideOff || it.Verdict.DeviceType != light.Verdict.DeviceType {
		t.Errorf("turned off: %+v", it)
	}
	if it := item("sensor.outdoor"); !it.Enabled || it.Source != expose.SourceOverrideOn || it.Name != name || it.Verdict.State != outdoor.Verdict.State || it.Verdict.DeviceType != outdoor.Verdict.DeviceType {
		t.Errorf("turned on: %+v", it)
	}
	// The preview compares with the same state: nothing but the update itself.
	got, err := p.Preview(t.Context(), []fabricui.Update{{Key: light.Key}})
	if err != nil || len(got) != 1 || got[0].Key != light.Key || got[0].Enabled {
		t.Errorf("preview of what is stored: %d items, %v", len(got), err)
	}
	empty := ""
	apply(fabricui.Update{Key: light.Key, Enabled: true}, fabricui.Update{Key: outdoor.Key, Name: &empty})
	if it := item("light.kitchen"); !it.Enabled || it.Source != expose.SourceAssist {
		t.Errorf("back to the rule: %+v", it)
	}
	if it := item("sensor.outdoor"); it.Enabled || it.Name != outdoor.Name || it.Source != outdoor.Source {
		t.Errorf("back to the rule: %+v", it)
	}
}

// TestProviderWaiting: recovery mode is on the status page at once, a start
// only once it takes long.
func TestProviderWaiting(t *testing.T) {
	for _, c := range []struct {
		code string
		ago  time.Duration
		want int
	}{{bridge.WaitRecovery, 0, 1}, {bridge.WaitStarting, time.Minute, 0}, {bridge.WaitStarting, time.Hour, 1}} {
		since := time.Now().Add(-c.ago)
		p := New(model{bridge.View{Waiting: &bridge.Warning{Code: c.code, Message: "why", Since: since}}}, Options{Input: func() plan.Input { return plan.Input{} }})
		ws := p.Warnings(t.Context())
		if len(ws) != c.want || len(ws) == 1 && (ws[0].Code != c.code || !ws[0].Since.Equal(since) || !strings.Contains(ws[0].Message, "why")) {
			t.Errorf("%s since %v: %+v", c.code, c.ago, ws)
		}
	}
}

// TestProviderSyncFailed: a sync that keeps failing, whatever the cause,
// is a warning on the status page.
func TestProviderSyncFailed(t *testing.T) {
	since := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	m := model{bridge.View{SyncFailure: &bridge.Warning{Message: "get_states: ha: connection dropped", Since: since}}}
	p := New(m, Options{Input: func() plan.Input { return plan.Input{} }})
	ws := p.Warnings(context.Background())
	if len(ws) != 1 || ws[0].Code != WarningSyncFailed || !ws[0].Since.Equal(since) || !strings.Contains(ws[0].Message, "connection dropped") {
		t.Fatalf("warnings %+v", ws)
	}
	// A failed batch counts too, and part of it may be applied: the warning
	// promises no "last sync that succeeded".
	if strings.Contains(ws[0].Message, "succeeded") {
		t.Errorf("warning %q", ws[0].Message)
	}
}

// TestItemKeepsPlanReason: an exposed camera with the camera option off
// and an exposed entity whose state is over the cap are unmappable with
// the plan's reason (plan.CameraOff, plan.OversizedReason), and the web
// UI's item carries it; enabling a camera with the option off is refused
// with it.
func TestItemKeepsPlanReason(t *testing.T) {
	in := plan.Input{Rule: expose.Rule{Include: []string{"camera.front_door", "light.kitchen"}}}
	m := synced(t, in, time.Now())
	// light.kitchen's state over the cap, as ha.GetStates leaves it.
	for i := range m.v.Snapshot.States {
		if st := &m.v.Snapshot.States[i]; st.EntityID == "light.kitchen" {
			st.Oversized, st.Attributes = 300000, nil
		}
	}
	m.v.Verdicts, m.v.All = plan.Dry(m.v.Snapshot, in), plan.Candidates(m.v.Snapshot, in)
	p := New(m, Options{Input: func() plan.Input { return in }})
	items, err := p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"camera.front_door": plan.CameraOff, "light.kitchen": plan.OversizedReason(300000)}
	for _, it := range items {
		id := it.Fields[fieldEntityID]
		if r, ok := want[id]; ok {
			if it.Verdict.State.String() != "unmappable" || it.Verdict.Reason != r {
				t.Errorf("%s: %s %q, want unmappable %q", id, it.Verdict.State, it.Verdict.Reason, r)
			}
			delete(want, id)
		}
	}
	if len(want) != 0 {
		t.Fatalf("no items of %v", want)
	}
	_, err = p.Preview(context.Background(), []fabricui.Update{{Key: key(t, p, "camera.doorbell_still"), Enabled: true}})
	if err == nil || !strings.HasSuffix(err.Error(), plan.CameraOff) {
		t.Fatalf("enabling a camera with the option off: %v", err)
	}
}
