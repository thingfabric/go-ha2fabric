// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package expose

import (
	"slices"
	"testing"
)

func TestDecide(t *testing.T) {
	assist := Rule{Assist: true, Include: []string{"sensor.*_temperature", "switch.extra"}, Exclude: []string{"light.private*"}}
	plain := Rule{Include: []string{"light.kitchen"}}
	for _, c := range []struct {
		rule Rule
		e    Entity
		want bool
		why  string
	}{
		{assist, Entity{EntityID: "light.kitchen", Registered: true, ExposedToAssist: true}, true, "exposed to Assist"},
		{assist, Entity{EntityID: "light.kitchen", Registered: true}, false, "not exposed to Assist and not included"},
		{assist, Entity{EntityID: "sensor.living_temperature"}, true, "included by sensor.*_temperature"},
		{assist, Entity{EntityID: "switch.extra"}, true, "included by switch.extra"},
		{assist, Entity{EntityID: "light.private_room", ExposedToAssist: true}, false, "excluded by light.private*"},
		{assist, Entity{EntityID: "light.cellar", DisabledBy: "user", ExposedToAssist: true}, false, "disabled in Home Assistant (by user)"},
		{assist, Entity{EntityID: "sensor.x_temperature", HiddenBy: "integration"}, false, "hidden in Home Assistant (by integration)"},
		{plain, Entity{EntityID: "light.kitchen"}, true, "included by light.kitchen"},
		{plain, Entity{EntityID: "light.other", ExposedToAssist: true}, false, "not included (Assist exposure is not followed)"},
	} {
		d := c.rule.Decide(c.e, nil)
		if d.Exposed != c.want || d.Reason != c.why {
			t.Errorf("%s: %+v, want %v %q", c.e.EntityID, d, c.want, c.why)
		}
	}
}

func TestValidateAndSplit(t *testing.T) {
	if err := (Rule{Include: []string{"light.["}}).Validate(); err == nil {
		t.Fatal("a malformed glob passed")
	}
	if err := (Rule{Include: []string{"light.*"}, Exclude: []string{"a.b"}}).Validate(); err != nil {
		t.Fatal(err)
	}
	if got := Split(" light.a, sensor.*\nswitch.b ,,"); !slices.Equal(got, []string{"light.a", "sensor.*", "switch.b"}) {
		t.Fatalf("Split %q", got)
	}
	if got := Split(""); len(got) != 0 {
		t.Fatalf("Split empty %q", got)
	}
}

// labels is a label registry: two labels, one whose name differs from
// its id only in case and one whose id looks like another's name.
var labels = Labels{"matter": "Matter", "not_on_bridge": "Not on bridge", "kitchen": "Bridge"}

func TestDecideLabels(t *testing.T) {
	inc := Rule{IncludeLabels: []string{"MATTER"}}
	exc := Rule{Assist: true, Include: []string{"light.*"}, ExcludeLabels: []string{"not_on_bridge"}}
	byID := Rule{IncludeLabels: []string{"kitchen"}}
	byName := Rule{IncludeLabels: []string{"bridge"}}
	unknown := Rule{IncludeLabels: []string{"later"}}
	over := Rule{Assist: true, Exclude: []string{"light.a"}, Overrides: map[string]bool{"light.a": true, "light.b": false, "light.c": true}}
	for _, c := range []struct {
		name string
		rule Rule
		e    Entity
		want bool
		why  string
		src  string
	}{
		{"name, case-insensitive", inc, Entity{EntityID: "sensor.t", Labels: []string{"matter"}}, true, "included by label 'Matter'", SourceLabel},
		{"no label", inc, Entity{EntityID: "sensor.t"}, false, "not included (Assist exposure is not followed)", SourceInclude},
		{"exclude label beats include glob", exc, Entity{EntityID: "light.x", Labels: []string{"not_on_bridge"}}, false, "excluded by label 'Not on bridge'", SourceExclude},
		{"exclude label beats Assist", exc, Entity{EntityID: "switch.x", ExposedToAssist: true, Labels: []string{"not_on_bridge"}}, false, "excluded by label 'Not on bridge'", SourceExclude},
		{"include glob", exc, Entity{EntityID: "light.x"}, true, "included by light.*", SourceInclude},
		{"Assist", exc, Entity{EntityID: "switch.x", ExposedToAssist: true}, true, "exposed to Assist", SourceAssist},
		{"label id when no name matches", byID, Entity{EntityID: "light.k", Labels: []string{"kitchen"}}, true, "included by label 'Bridge'", SourceLabel},
		{"name before id", byName, Entity{EntityID: "light.k", Labels: []string{"kitchen"}}, true, "included by label 'Bridge'", SourceLabel},
		{"unresolved value used as an id", unknown, Entity{EntityID: "light.k", Labels: []string{"later"}}, true, "included by label 'later'", SourceLabel},
		{"override on beats exclude", over, Entity{EntityID: "light.a"}, true, "turned on in the web UI", SourceOverrideOn},
		{"override off beats Assist", over, Entity{EntityID: "light.b", ExposedToAssist: true}, false, "turned off in the web UI", SourceOverrideOff},
		{"disabled beats override", over, Entity{EntityID: "light.c", DisabledBy: "user"}, false, "disabled in Home Assistant (by user)", SourceDisabled},
		{"hidden beats override", over, Entity{EntityID: "light.c", HiddenBy: "user"}, false, "hidden in Home Assistant (by user)", SourceHidden},
	} {
		d := c.rule.Decide(c.e, labels)
		if d.Exposed != c.want || d.Reason != c.why || d.Source != c.src {
			t.Errorf("%s: %+v, want %v %q %s", c.name, d, c.want, c.why, c.src)
		}
	}
}

func TestResolveAndUnresolved(t *testing.T) {
	for v, want := range map[string][2]any{
		"Matter": {"matter", true}, "\tmatter\t": {"matter", true}, "not_on_bridge": {"not_on_bridge", true},
		"BRIDGE": {"kitchen", true}, "Later": {"Later", false},
	} {
		id, ok := labels.Resolve(v)
		if id != want[0] || ok != want[1] {
			t.Errorf("Resolve(%q) = %q %v, want %v %v", v, id, ok, want[0], want[1])
		}
	}
	r := Rule{IncludeLabels: []string{"Matter", "", "later"}, ExcludeLabels: []string{"gone"}}
	if got := r.Unresolved(labels); !slices.Equal(got, []string{"later", "gone"}) {
		t.Errorf("Unresolved %q", got)
	}
	if got := r.Unresolved(nil); len(got) != 3 {
		t.Errorf("Unresolved without a registry %q", got)
	}
}

// TestLabelIDsFollowARename: a value that resolved to a label by its name
// keeps that label's id after a rename, for an exclusion and an inclusion
// alike, and only while the label exists.
func TestLabelIDsFollowARename(t *testing.T) {
	before := Labels{"nm": "No Matter", "on": "On bridge"}
	r := Rule{Assist: true, IncludeLabels: []string{"On bridge"}, ExcludeLabels: []string{"No Matter"}}
	r.LabelIDs = r.Resolutions(before)
	renamed := Labels{"nm": "Off bridge", "on": "Bridged"}
	if d := r.Decide(Entity{EntityID: "lock.a", ExposedToAssist: true, Labels: []string{"nm"}}, renamed); d.Exposed || d.Source != SourceExclude {
		t.Errorf("exclusion lapsed: %+v", d)
	}
	if d := r.Decide(Entity{EntityID: "light.a", Labels: []string{"on"}}, renamed); !d.Exposed || d.Source != SourceLabel {
		t.Errorf("inclusion dropped: %+v", d)
	}
	if got := r.Unresolved(renamed); len(got) != 0 {
		t.Errorf("Unresolved %q", got)
	}
	if got := r.Followed(renamed); len(got) != 2 || got["No Matter"] != "nm" {
		t.Errorf("Followed %v", got)
	}
	if got := r.Resolutions(renamed); !slices.Equal(got["No Matter"], []string{"nm"}) || !slices.Equal(got["On bridge"], []string{"on"}) {
		t.Errorf("Resolutions %v", got)
	}
	gone := Labels{"on": "Bridged"}
	if d := r.Decide(Entity{EntityID: "lock.a", ExposedToAssist: true, Labels: []string{"nm"}}, gone); !d.Exposed {
		t.Errorf("a deleted label still excludes: %+v", d)
	}
	if got := r.Unresolved(gone); !slices.Equal(got, []string{"No Matter"}) || !r.Excludes("No Matter") || r.Excludes("On bridge") {
		t.Errorf("Unresolved %q", got)
	}
}

// TestExcludeByEveryLabelItCanName: an exclude value that is one label's
// name and another's id excludes by both, and one whose label was renamed
// before another took its name excludes by both; an include value takes the
// first alone.
func TestExcludeByEveryLabelItCanName(t *testing.T) {
	excluded := func(r Rule, l Labels, id string) bool {
		return r.Decide(Entity{EntityID: "lock.a", ExposedToAssist: true, Labels: []string{id}}, l).Source == SourceExclude
	}
	both := Labels{"private": "Attic", "private_2": "Private"}
	r := Rule{Assist: true, IncludeLabels: []string{"Private"}, ExcludeLabels: []string{"private"}}
	if !excluded(r, both, "private") || !excluded(r, both, "private_2") {
		t.Error("a label the value can name does not exclude")
	}
	if got := r.Ambiguous(both); len(got) != 1 || !slices.Equal(got["private"], []string{"private_2", "private"}) {
		t.Errorf("Ambiguous %v", got)
	}
	inc := Rule{IncludeLabels: []string{"private"}}
	if d := inc.Decide(Entity{EntityID: "light.a", Labels: []string{"private"}}, both); d.Exposed {
		t.Errorf("an include value takes both: %+v", d)
	}

	r = Rule{Assist: true, ExcludeLabels: []string{"No Matter"}}
	r.LabelIDs = r.Resolutions(Labels{"nm": "No Matter"})
	taken := Labels{"nm": "Off bridge", "nm_2": "No Matter"}
	for range 2 { // the memory of the second sync still holds the first label
		if !excluded(r, taken, "nm") || !excluded(r, taken, "nm_2") {
			t.Fatalf("an exclusion lapsed with LabelIDs %v", r.LabelIDs)
		}
		r.LabelIDs = r.Resolutions(taken)
	}
}

// TestPatterns: a pattern is read in either case.
func TestPatterns(t *testing.T) {
	r := Rule{Assist: true, Exclude: []string{"Lock.Front", "LIGHT.*", "sensor.[^a]*"}}
	for id, want := range map[string]bool{"lock.front": true, "light.a": true, "lock.back": false, "sensor.b": true, "sensor.a": false} {
		if d := r.Decide(Entity{EntityID: id, ExposedToAssist: true}, nil); d.Exposed == want {
			t.Errorf("%s excluded %v, want %v", id, !d.Exposed, want)
		}
	}
	if err := r.Validate(); err != nil {
		t.Error(err)
	}
	if got := r.Unmatched([]string{"light.a", "sensor.a"}); !slices.Equal(got, []string{"Lock.Front", "sensor.[^a]*"}) {
		t.Errorf("Unmatched %q", got)
	}
}

// TestShellNegatedClass: "[!f]" matches the characters it lists, the "!"
// among them; the rule is valid and names the pattern.
func TestShellNegatedClass(t *testing.T) {
	r := Rule{Assist: true, Include: []string{"lock.[!f]*", "sensor.[^a]*"}, Exclude: []string{"lock.[!f]*", "light.[!k]*"}}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"lock.front": false, "lock.back": true, "light.kitchen": false, "light.hall": true} {
		if d := r.Decide(Entity{EntityID: id, ExposedToAssist: true}, nil); d.Exposed != want {
			t.Errorf("%s exposed %v, want %v", id, d.Exposed, want)
		}
	}
	if got := r.ShellNegated(); !slices.Equal(got, []string{"lock.[!f]*", "light.[!k]*"}) {
		t.Errorf("ShellNegated %q", got)
	}
}

// A list with an empty entry — a trailing comma in an option — names nothing
// by it: neither every entity nor one without labels.
func TestBlankEntriesNameNothing(t *testing.T) {
	blank := []string{"", "  "}
	r := Rule{Assist: true, Include: blank, Exclude: blank, IncludeLabels: blank, ExcludeLabels: blank}
	e := Entity{EntityID: "light.a", Labels: []string{""}}
	if d := r.Decide(e, Labels{}); d.Exposed || d.Source != SourceAssist {
		t.Errorf("not exposed to Assist: %+v", d)
	}
	e.ExposedToAssist = true
	if d := r.Decide(e, Labels{}); !d.Exposed || d.Source != SourceAssist {
		t.Errorf("exposed to Assist: %+v", d)
	}
	if got := r.Unmatched([]string{"light.a"}); len(got) != 0 {
		t.Errorf("Unmatched = %q", got)
	}
}
