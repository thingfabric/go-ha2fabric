// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package nodes

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/clock"
	descdef "thingfabric.dev/go-fabric/cluster/spec/descriptor"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/fabrictest"
	"thingfabric.dev/go-fabric/node"
)

// TestSameAddress: two addresses that cannot both be bound share the port and
// the host, or one of them stands for every host.
func TestSameAddress(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{":5540", ":5540", true},
		{":5540", ":5541", false},
		{"[::]:5540", "192.0.2.1:5540", true},
		{"192.0.2.1:5540", "0.0.0.0:5540", true},
		{"192.0.2.1:5540", "192.0.2.1:5540", true},
		{"192.0.2.1:5540", "192.0.2.2:5540", false},
		{"[2001:db8::1]:5540", "[2001:db8:0::1]:5540", true},
		{"no address", "no address", false},
	} {
		if got := sameAddress(c.a, c.b); got != c.want {
			t.Errorf("%s and %s: %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// vacated is a registry in a directory of its own with the nodes of labels,
// and the configured node's address after it was set to the first one's.
func vacated(t *testing.T, labels ...string) (r *Registry, dir string, c Configured) {
	t.Helper()
	dir = t.TempDir()
	r, err := Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	c = Configured{Listen: "127.0.0.1:20540", Discriminator: 3840}
	for _, l := range labels {
		n, err := r.Allocate(l, c)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Add(n); err != nil {
			t.Fatal(err)
		}
	}
	c.Listen = r.Nodes()[0].Listen
	return r, dir, c
}

// TestVacate: a node on the configured node's address gets a free port,
// neither the configured one nor another node's; the others keep theirs, and
// the file holds the result. Without such a node nothing changes.
func TestVacate(t *testing.T) {
	r, dir, c := vacated(t, "Alexa", "Echo")
	before := r.Nodes()
	moved, err := r.Vacate(c)
	if err != nil || len(moved) != 1 || moved[0].Key != "alexa" || moved[0].From != c.Listen {
		t.Fatalf("%+v, %v", moved, err)
	}
	after := r.Nodes()
	if after[0].Listen != moved[0].To || after[0].Listen == c.Listen || after[0].Listen == before[1].Listen || after[1].Listen != before[1].Listen {
		t.Fatalf("before %+v, after %+v", before, after)
	}
	if after[0].Discriminator != before[0].Discriminator || after[0].Passcode != before[0].Passcode {
		t.Fatal("the move changed what controllers know the node by")
	}
	again, err := Open(dir, nil)
	if err != nil || again.Nodes()[0].Listen != moved[0].To {
		t.Fatalf("nodes.json: %+v, %v", again.Nodes(), err)
	}
	if moved, err := again.Vacate(c); err != nil || moved != nil {
		t.Fatalf("a second time: %+v, %v", moved, err)
	}
}

// TestVacateNotWritten: a registry that cannot be written still moves the node
// for this run, and says so.
func TestVacateNotWritten(t *testing.T) {
	r, dir, c := vacated(t, "Alexa")
	file := filepath.Join(dir, "nodes.json")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(file, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	moved, err := r.Vacate(c)
	if err == nil || len(moved) != 1 || r.Nodes()[0].Listen != moved[0].To {
		t.Fatalf("%+v, %v, nodes %+v", moved, err, r.Nodes())
	}
}

// TestVacatedNodeStaysReachable: a controller that commissioned a node reaches
// it at the port Vacate gave it, over go-fabric's own controller and real
// sockets, while the old port is another socket's.
func TestVacatedNodeStaysReachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	r, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	n, err := r.Allocate("Alexa", Configured{Listen: "[::1]:20540", Discriminator: 3840})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(n); err != nil {
		t.Fatal(err)
	}
	site := fabrictest.NewSite(t, fabrictest.Options{Clock: clock.System{}, Loopback: true})
	dev := site.AddDevice(fabrictest.Topology{Configure: func(c *node.Config) { c.Network.Listen = r.Nodes()[0].Listen }})
	if got := dev.Node().LocalAddr(); got != n.Listen {
		t.Fatalf("the node listens on %s, want %s", got, n.Listen)
	}
	ctrl := site.AddController(fabrictest.ControllerOptions{})
	pair, err := ctrl.Commission(ctx, dev, fabrictest.CommissionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := pair.Node()
	if err != nil {
		t.Fatal(err)
	}
	read := func() error {
		_, err := peer.Read(ctx, client.ReadRequest{Attributes: []client.AttributePath{client.AttributeAt(0, descdef.ClusterID, descdef.AttrPartsList)}})
		return err
	}
	if err := read(); err != nil {
		t.Fatalf("before the move: %v", err)
	}

	if err := dev.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	moved, err := r.Vacate(Configured{Listen: n.Listen, Discriminator: 3840})
	if err != nil || len(moved) != 1 {
		t.Fatalf("%+v, %v", moved, err)
	}
	configured, err := net.ListenPacket("udp", n.Listen)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = configured.Close() })
	if err := dev.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if got := dev.Node().LocalAddr(); got != moved[0].To {
		t.Fatalf("the node listens on %s, want %s", got, moved[0].To)
	}
	began := time.Now()
	if err := read(); err != nil {
		t.Fatalf("after the move to %s: %v", moved[0].To, err)
	}
	t.Logf("read at the new port after %v", time.Since(began).Round(time.Millisecond))
}
