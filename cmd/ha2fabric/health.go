// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/config"
	"thingfabric.dev/go-ha2fabric/internal/ha"
	"thingfabric.dev/go-ha2fabric/internal/web"
)

// healthTimeout bounds the whole probe: the connection, the request and
// the answer.
const healthTimeout = 3 * time.Second

// The probe's lines on stderr. Each is fixed: none names the address, the
// answer's body or any configuration value.
const (
	healthNoWeb      = "ha2fabric: health: not performable: BACKUP_SOCKET and WEB_LISTEN are empty, the daemon listens nowhere a probe could ask"
	healthNotLocal   = "ha2fabric: health: not performable: WEB_LISTEN names a non-loopback address, and the health routes answer loopback clients only; set BACKUP_SOCKET"
	healthAddon      = "ha2fabric: health: not performable in the add-on without --backup-socket"
	healthBadListen  = "ha2fabric: health: not performable: WEB_LISTEN is not a host and port"
	healthUnreached  = "ha2fabric: health: the daemon does not answer"
	healthNoSocket   = "ha2fabric: health: the daemon runs, but its local socket is not open; the log and the status page say why"
	healthNoHA       = "ha2fabric: health: not connected to Home Assistant"
	healthDegraded   = "ha2fabric: health: degraded: a node or a listener does not run; the log and the status page say which and why"
	healthUnexpected = "ha2fabric: health: unexpected answer"
)

// probe is --live and --health: it asks the running daemon's web.LivePath or
// web.HealthPath (path), on cfg's BACKUP_SOCKET or without one on the web
// listener (WEB_LISTEN), and returns 0 when it answers 200, 1 otherwise or
// when the probe is not performable. The socket is the better way: no other
// program can take its place, and it is there whatever the web UI listens on.
// A daemon that could not open it gives a sign of life instead, which answers
// --live (signPath).
// The probe reads no credential, prints nothing on stdout and at most one
// fixed line on stderr.
func probe(ctx context.Context, cfg *config.Config, path string, stderr io.Writer) int {
	say := func(line string) { _, _ = fmt.Fprintln(stderr, line) }
	target, tr := "ha2fabric", &http.Transport{Proxy: nil}
	if cfg.BackupSocket != "" {
		tr = ha.UnixTransport(cfg.BackupSocket)
		tr.Proxy = nil
	} else {
		var why string
		if target, why = healthTarget(cfg); why != "" {
			say(why)
			return 1
		}
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	//nolint:gosec // G704: the target is the daemon's own socket, or WEB_LISTEN's port on loopback (healthTarget), the operator's own configuration
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+target+path, http.NoBody)
	if err != nil {
		say(healthBadListen)
		return 1
	}
	cl := &http.Client{
		Transport: tr,
		// A redirect is not the daemon's answer.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := cl.Do(req) //nolint:gosec // G704: as above, the daemon's own listener
	if err != nil {
		if path == web.LivePath && cfg.BackupSocket != "" && ctx.Err() == nil && signed(signPath(cfg.BackupSocket)) {
			say(healthNoSocket)
			return 0
		}
		say(healthUnreached)
		return 1
	}
	body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	_ = res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		if strings.HasPrefix(string(body), web.Degraded+"\n") {
			say(healthDegraded)
		}
		return 0
	case http.StatusServiceUnavailable:
		say(healthNoHA)
	default:
		say(healthUnexpected)
	}
	return 1
}

// localHandler is what the daemon's local socket serves: the hot backup and
// the health routes. Who reaches the socket is the daemon's user or root
// (listenBackup), so the routes ask no more.
func localHandler(b *hotBackup, health func() web.Health) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(backupPath, b.handler())
	mux.Handle("/", web.Probes(health))
	return mux
}

// healthTarget is the host and port a probe without a socket dials, from cfg's
// WEB_LISTEN: an empty or unspecified host (every interface) is dialled on
// loopback (127.0.0.1, ::1 for "::"), a loopback host or "localhost" as
// given. Else it is "" and the line saying why the probe is not
// performable: the add-on (its listener's address comes from the
// Supervisor at start, addonListen), no web UI, or a
// specific non-loopback host, from which the probe would not come as a
// loopback client.
func healthTarget(cfg *config.Config) (target, notPerformable string) {
	switch {
	case cfg.Addon:
		return "", healthAddon
	case cfg.WebListen == "":
		return "", healthNoWeb
	}
	host, port, err := net.SplitHostPort(cfg.WebListen)
	if err != nil || port == "" {
		return "", healthBadListen
	}
	ip := net.ParseIP(host)
	switch {
	case host == "" || ip != nil && ip.IsUnspecified() && ip.To4() != nil:
		host = "127.0.0.1"
	case ip != nil && ip.IsUnspecified():
		host = "::1"
	case host == "localhost" || ip != nil && ip.IsLoopback():
	default:
		return "", healthNotLocal
	}
	return net.JoinHostPort(host, port), ""
}
