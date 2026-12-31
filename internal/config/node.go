// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package config

import (
	"log/slog"
	"slices"

	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/surface"
	"thingfabric.dev/go-ha2fabric/internal/version"
)

// Product identity the node reports in BasicInformation.
const (
	VendorName  = "go-ha2fabric"
	ProductName = "Home Assistant bridge"
)

// spake2Salt is the node's configured SPAKE2+ salt (16 to 32 bytes,
// node.PBKDFSaltMin..Max). Since go-fabric v0.23.0 it answers no
// commissioning window: the node's own and an administrator's basic window
// each draw a fresh 32-byte salt when they open (go-fabric CHANGELOG
// 0.23.0; node.Commissioning Salt's godoc). node.Config.Validate still
// checks it — a salt outside the bounds fails (node/config.go:1176-1185 at
// v0.52.0) — so it stays.
var spake2Salt = []byte("go-ha2fabric-spake2p-salt")

// spake2Iterations is the verifier's PBKDF2 iteration count, the value of
// go-fabric's cookbook daemon (go-zendure2mqtt
// internal/fabric/fabric.go:42 at 1d552bf).
const spake2Iterations = 1000

// WindowOnDemand reports whether the nodes leave their commissioning window
// to the web UI's pairing page: unless WINDOW_WHILE_UNPAIRED, and only
// where that page can open one — in the add-on, or stand-alone with a web
// UI and WEB_ADMIN. Without such a page a node that waited for a request
// could never be paired.
func (c *Config) WindowOnDemand() bool {
	return !c.WindowWhileUnpaired && c.WebListen != "" && (c.Addon || c.WebAdmin)
}

// Node is the node's configuration from the daemon's (go-fabric's
// cookbook "Embed in a daemon", §2): the listen address, the
// commissioning values, the identity with the daemon's version, the store
// file, the mDNS interfaces (MDNS_INTERFACES), the daemon's logger, the
// health probe and the Matter version (internal/surface); everything else
// is go-fabric's default. With the camera on, the node also accepts Matter
// over TCP: a camera's signals carry an SDP, which rarely fits one UDP
// message, and the node sends them over the controller's TCP session
// (go-fabric docs/guides/camera.md:160-167, bridge/tcp_listen.go:17-30 at
// v0.52.0). The configured node and every registry node get theirs here.
func (c *Config) Node(logger *slog.Logger) node.Config {
	return node.Config{
		Surface: surface.Policies(),
		Network: node.Network{
			Listen: c.Listen,
			TCP:    node.TCPConfig{Incoming: c.Camera},
			MDNS:   node.MDNSResponder{Interfaces: slices.Clone(c.MDNSInterfaces)},
		},
		Commissioning: node.Commissioning{
			Passcode:        c.Passcode,
			Discriminator:   c.Discriminator,
			PBKDFIterations: spake2Iterations,
			Salt:            spake2Salt,
			WindowOnDemand:  c.WindowOnDemand(),
		},
		// The commissionable advertisement names the node an Aggregator: go-fabric
		// infers DT from the first bridged device otherwise
		// (node.ProductDescription.DeviceType, v0.23.0), so a commissioner's icon
		// would follow whichever entity came first.
		ProductDescription: node.ProductDescription{DeviceType: device.AggregatorID, VendorID: c.VendorID, ProductID: c.ProductID},
		BasicInformation: node.BasicInformation{
			VendorName:            VendorName,
			ProductName:           ProductName,
			NodeLabel:             c.Label,
			SoftwareVersion:       version.Software(),
			SoftwareVersionString: version.Version,
		},
		Store:  node.StorePath{Path: c.StorePath},
		Health: &node.Health{Interval: node.DefaultProbeInterval},
		Logger: logger,
	}
}
