// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"testing"
	"time"
)

type requestKey struct{}

// TestQueuedCommandCarriesTheRequestValues: a controller's command
// reaches call_service with the values of the context go-hamapping's
// OnChange handed it (go-fabric issue 811: the node's HandlerContext
// values, a tracing span), while the command loop, not the finished
// request, decides when the call is cancelled.
func TestQueuedCommandCarriesTheRequestValues(t *testing.T) {
	b, up := rangeBridge(t)
	up.ctxs = make(chan seenCtx, 1)
	run, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { b.commandLoop(run); close(done) }()
	defer func() { stop(); <-done }()

	req, endRequest := context.WithCancel(context.WithValue(t.Context(), requestKey{}, "request"))
	endRequest() // the controller's request is answered before the call runs
	b.onCommand(nil)(req, rangeCmd("temperature_range", `{"target_temp_low":19,"target_temp_high":24}`))

	select {
	case got := <-up.ctxs:
		if got.value != "request" {
			t.Errorf("call_service's context carries %v under the request's key, want the request's value", got.value)
		}
		if got.err != nil {
			t.Errorf("the request's end cancelled the queued call_service: %v", got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the queued command never reached call_service")
	}
}

// TestRequestValuesEndWithTheRun: the run's end, not the request's,
// ends requestValues' context, and a key the request lacks is the run's.
func TestRequestValuesEndWithTheRun(t *testing.T) {
	type runKey struct{}
	run, stop := context.WithCancel(context.WithValue(t.Context(), runKey{}, "run"))
	req, endRequest := context.WithCancel(context.WithValue(t.Context(), requestKey{}, "request"))
	endRequest()
	ctx := requestValues(run, req)
	if ctx.Err() != nil || ctx.Value(requestKey{}) != "request" || ctx.Value(runKey{}) != "run" {
		t.Fatalf("Err %v, request value %v, run value %v", ctx.Err(), ctx.Value(requestKey{}), ctx.Value(runKey{}))
	}
	stop()
	select {
	case <-ctx.Done():
	default:
		t.Fatal("the run's end left the context alive")
	}
	if requestValues(run, nil) != run {
		t.Error("no request context is the run's context")
	}
}
