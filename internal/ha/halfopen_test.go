// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// TestClientHalfOpen: a connection that is authenticated and then answers
// nothing ends with the first ping unanswered, and so does the call waiting
// on it.
func TestClientHalfOpen(t *testing.T) {
	url := hostile(t, func(ctx context.Context, ws *websocket.Conn) {
		send(ctx, ws, `{"type":"auth_required"}`)
		_, _, _ = ws.Read(ctx)
		send(ctx, ws, `{"type":"auth_ok","ha_version":"2026.12.2"}`)
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	})
	c, r, _ := start(t, ha.Options{URL: url, Token: "t", PingInterval: 50 * time.Millisecond, CallTimeout: 100 * time.Millisecond, MinBackoff: time.Hour, Logger: slog.New(slog.DiscardHandler)})
	r.wait(t, "connected")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if _, err := c.GetStates(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("the pending call: %v", err)
	}
	r.wait(t, "disconnected")
}
