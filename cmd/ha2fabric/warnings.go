// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"log/slog"
	"net/url"
	"time"

	fabricui "thingfabric.dev/go-fabric-ui/fabricui"

	"thingfabric.dev/go-ha2fabric/internal/config"
)

// Host-wide warning codes the daemon sets on every status page.
const (
	// warningTokenInClear: HA_URL is ws:// to another host: a warning, not a
	// refusal (config.Config.TokenInClear).
	warningTokenInClear = "token_in_clear"
	// warningPasscodeTestValue: PASSCODE is the public test value.
	warningPasscodeTestValue = "passcode_test_value"
	// warningPasscodeNotKept: PASSCODE is unset and passcode.json could
	// not be read or written; the passcode is this start's only.
	warningPasscodeNotKept = "passcode_not_kept" //nolint:gosec // G101: a warning code naming the passcode file's state, not a credential
	// warningTokenRefused: Home Assistant answered the access token with
	// auth_invalid; the client retries after minutes, then hourly.
	warningTokenRefused = "ha_token_refused"
	// warningNodeStartFailed: a node did not start, for a reason that does not
	// pass by itself; it is off until the daemon restarts.
	warningNodeStartFailed = "node_start_failed"
	// warningNodeStartRetrying: a node did not start for a reason that can
	// pass, and is tried again.
	warningNodeStartRetrying = "node_start_retrying"
	// warningNodeStartIncomplete: a node runs, and something of its start
	// failed (go-fabric's ErrStartIncomplete).
	warningNodeStartIncomplete = "node_start_incomplete"
	// warningNodePortMoved: a registry node's port was the configured node's,
	// and it got another.
	warningNodePortMoved = "node_port_moved"
	// warningListenerRetrying, warningListenerFailed: the web UI's listener or
	// the local socket is not open, and is tried again or not.
	warningListenerRetrying = "listener_retrying"
	warningListenerFailed   = "listener_failed"
	// warningAddonAddress: the add-on's address was not read from the
	// Supervisor yet, so the web UI listens on every interface.
	warningAddonAddress = "addon_address_unknown"
)

// startWarnings are what the configuration holds that the daemon accepts
// but warns about: each is logged once here and shown on every status
// page while the daemon runs.
func startWarnings(cfg *config.Config, logger *slog.Logger, now time.Time) []fabricui.Warning {
	var out []fabricui.Warning
	if cfg.PasscodeIsTestValue() {
		logger.Warn("ha2fabric.passcode_test_value",
			slog.String("hint", "PASSCODE is the public test value 20202021: anyone in reach of the node's commissioning window can pair it; unset PASSCODE for a random one, or set your own"))
		out = append(out, fabricui.Warning{
			Code:    warningPasscodeTestValue,
			Message: "the configured node's passcode is the public test value 20202021: anyone in reach of its commissioning window can pair it; unset PASSCODE (the add-on's passcode option) for a random one, or set your own",
			Since:   now,
		})
	}
	if cfg.TokenInClear() {
		host := ""
		if u, err := url.Parse(cfg.HAURL); err == nil {
			host = u.Hostname()
		}
		logger.Warn("ha2fabric.token_in_clear", slog.String("host", host),
			slog.String("hint", "HA_URL is ws://, so the access token crosses the network unencrypted; use wss:// where Home Assistant has TLS, or run the daemon on Home Assistant's host (docs/operations.md, The token)"))
		out = append(out, fabricui.Warning{
			Code:    warningTokenInClear,
			Message: "HA_URL is ws:// to " + host + ": the access token crosses the network unencrypted; use wss:// where Home Assistant has TLS",
			Since:   now,
		})
	}
	return out
}
