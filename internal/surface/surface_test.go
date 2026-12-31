// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package surface_test

import (
	"testing"

	gfsurface "thingfabric.dev/go-fabric/surface"

	"thingfabric.dev/go-ha2fabric/internal/surface"
)

// TestPolicies: the daemon's nodes are Matter 1.6 with nothing removed, a
// version go-fabric serves in full and not as a preview.
func TestPolicies(t *testing.T) {
	p := surface.Policies()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.Version != "1.6" || p.Level != "" || len(p.Profiles) != 0 || len(p.Custom) != 0 {
		t.Fatalf("policies %+v", p)
	}
	for _, v := range gfsurface.Versions() {
		if v.Version == p.Version && v.State.String() == "complete" {
			return
		}
	}
	t.Fatalf("%s is not a complete version of go-fabric's: %+v", p.Version, gfsurface.Versions())
}
