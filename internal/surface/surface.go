// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package surface names, for the whole daemon, the Matter version its nodes
// speak. go-fabric has no default and refuses a device whose policies are
// not its node's, so every caller takes them from here: internal/config for
// each node, internal/plan for go-hamapping's Map, and a device built
// without a plan.
package surface

import "thingfabric.dev/go-fabric/surface"

// Policies are the surface policies of every node and every device: Matter
// 1.6, all optional elements. The version is not a setting.
func Policies() surface.Policies { return surface.Policies{Version: surface.Matter16} }
