// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridge_test

import (
	"context"
	"testing"

	wcdef "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/device"

	hamapping "sukramj.dev/go-hamapping"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/expose"
)

// TestCommandFunctionsSetBeforeBuild (HM-P0-pre-69): a plan's command
// functions are set before Build, so a command a built device takes
// before the node serves it is handed on, not refused for want of an
// OnChange.
func TestCommandFunctionsSetBeforeBuild(t *testing.T) {
	const id = "cover.living_blind"
	errs := make(chan error, 1)
	bridge.AfterBuild(t, func(ctx context.Context, p *hamapping.Plan, devs []*device.Device, err error) ([]*device.Device, error) {
		if d := p.DeviceFor(id); err == nil && d != nil {
			_, e := d.Server(wcdef.ClusterID).MatterInvoke(ctx, wcdef.CmdStopMotion, nil)
			select {
			case errs <- e:
			default:
			}
		}
		return devs, err
	})
	newEnv(t, expose.Rule{Assist: true})
	select {
	case err := <-errs:
		if err != nil {
			t.Fatalf("StopMotion on the built %s: %v", id, err)
		}
	default:
		t.Fatalf("%s never built", id)
	}
}
