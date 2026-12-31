// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package web serves the daemon's web interface (through Home Assistant's
// Ingress in the add-on): go-fabric-ui's handler (fabricui.Handler at v0.1.0:
// the node pages — health, pairing and the commissioning window, fabrics, the
// entity selection, endpoints, diagnostics, and the Operation page over the
// daemon's log ring ([Operations]) — and their API under /api/v1), behind the
// client filter. The 0.1.0 JSON routes GET /api/health and GET /api/plan are
// gone: /api/v1/node/status and /api/v1/node/exposure replace them. GET /healthz
// (#71) is the daemon's own, ahead of the client filter and go-fabric-ui's
// handler, and answers a loopback client under a loopback Host, and in the
// add-on also the Supervisor's watchdog ([Options.Watchdog]): 200 "ok" while
// Home Assistant is connected, 503 "unavailable" otherwise — what --health
// probes. GET /livez, under the same gate, answers 200 "ok" whenever the server
// serves: the add-on's watchdog asks it. The UI's URLs are relative, so it works
// under Ingress's path prefix (go-fabric-ui docs/embedding.md, "Behind an
// Ingress", at v0.37.0). Since go-fabric-ui v0.10 the handler checks every
// request's Host: loopback names and IP addresses pass, a DNS name only when it
// is in UI.AllowedHosts (WEB_ALLOWED_HOSTS) or UI.AllowHost admits the request —
// in the add-on the Ingress proxy's source address, since the proxy forwards the
// browser's Host unchanged (Supervisor supervisor/api/ingress.py:400-427 at
// fe91b8db).
package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	fabricui "thingfabric.dev/go-fabric-ui/fabricui"
)

// Options configure the server.
type Options struct {
	// Listen is the address; Allow restricts the clients (empty: all).
	Listen string
	Allow  []string
	// Loopback refuses, in Run, a listener that did not bind a loopback
	// address: the configuration judged WEB_LISTEN loopback by its text
	// ("localhost" by name), the bound address is what counts.
	Loopback bool
	// Healthy, when set, serves GET /healthz to a loopback client ahead of
	// the client filter ([Server.Handler]): 200 "ok" while it reports
	// true, 503 "unavailable" otherwise. nil serves no such route.
	Healthy func() bool
	// Watchdog serves GET /healthz and /livez also to a client in Allow
	// that addresses the listener by its own IP address: the Supervisor's
	// watchdog in the add-on, which asks http://<the add-on's
	// ip_address>:<port>/livez (addon/config.yaml watchdog). Off, the
	// routes stay loopback-only.
	Watchdog bool
	Logger   *slog.Logger
	// UI are go-fabric-ui's options (Node, Exposure, Admin, Reassemble,
	// Events, Operations — [NewOperations] over [NewLogger]'s ring); their
	// Logger defaults to Logger.
	UI fabricui.Options
}

// Server is the web UI.
type Server struct {
	opts  Options
	log   *slog.Logger
	allow []net.IP
	h     http.Handler
	// limits are the defaults; the tests shorten them.
	limits limits
}

// limits are the server's bounds on a connection's time and on the number
// of connections.
type limits struct {
	// header, read and idle bound a request's headers, the whole request
	// and a keep-alive connection's pause between two.
	header, read, idle time.Duration
	// write bounds a request from its headers read to its answer written.
	write time.Duration
	// Connections open at once, of a group and of one address in it:
	// loopback clients, the clients the filter admits, those it refuses.
	loopback, admitted, refused [2]int
}

// defaultLimits: no protocol sets these numbers; they are this module's
// judgement.
//
// write is above the longest work an administrator's request may do —
// go-fabric-ui gives it two minutes (fabricui/handlers_node.go:823-831 at
// v0.37.0, detachedTimeout) — and leaves a minute to send the answer. An
// event stream (GET /api/v1/node/stream) is not cut by it: go-fabric-ui
// replaces the deadline before each write of a stream, the heartbeat's
// included (fabricui/stream.go:120-124 at v0.37.0).
//
// One address may hold go-fabric-ui's event streams, 64 at once
// (fabricui.DefaultMaxStreams), and as many connections besides: behind
// Ingress or a reverse proxy every user comes from the proxy's address. A
// group holds twice that, so one address does not fill it. Loopback has a
// group of its own, so the health probe is answered whatever the network
// does; and so have the clients WEB_ALLOW does not list, which get a short
// 403 and need few.
func defaultLimits() limits {
	return limits{
		header: 10 * time.Second, read: 30 * time.Second, idle: 120 * time.Second, write: 3 * time.Minute,
		loopback: [2]int{256, 128}, admitted: [2]int{256, 128}, refused: [2]int{16, 4},
	}
}

// New returns the server; [Server.Run] binds it. It fails on an Allow
// entry that is not an IP address and on options go-fabric-ui refuses,
// such as an AllowedHosts entry with a port.
func New(opts Options) (*Server, error) {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	if opts.UI.Logger == nil {
		opts.UI.Logger = log
	}
	s := &Server{opts: opts, log: log, limits: defaultLimits()}
	for _, a := range opts.Allow {
		ip := net.ParseIP(a)
		if ip == nil {
			// Dropping it could leave no entry, which serves everyone.
			return nil, fmt.Errorf("web: Allow entry %q is not an IP address", a)
		}
		s.allow = append(s.allow, ip)
	}
	h, err := fabricui.NewHandler(opts.UI)
	if err != nil {
		return nil, fmt.Errorf("web: %w", err)
	}
	s.h = s.health(s.filter(h))
	return s, nil
}

// Handler is go-fabric-ui's routes behind the client filter, and
// GET /healthz ahead of it.
func (s *Server) Handler() http.Handler { return s.h }

// filter refuses a client outside Allow: the add-on runs on the host's
// network, and Ingress requires that only its proxy (172.30.32.2) reaches
// the page (developers.home-assistant.io docs/apps/presentation.md
// "Ingress" at 50b5188).
func (s *Server) filter(next http.Handler) http.Handler {
	if len(s.allow) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !slices.ContainsFunc(s.allow, ip.Equal) {
			// The connection has nothing more to ask.
			w.Header().Set("Connection", "close")
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// HealthPath is the route [Options.Healthy] answers; LivePath answers
// 200 whenever the web server serves, whatever Healthy reports: the
// Supervisor's watchdog asks it (addon/config.yaml watchdog), so an
// unreachable Home Assistant does not restart the add-on.
const (
	HealthPath = "/healthz"
	LivePath   = "/livez"
)

// health answers GET and HEAD of HealthPath with Healthy, and of LivePath
// with 200 "ok", to a loopback client under a loopback Host (localhost or
// a loopback IP literal), and with Watchdog also to a client in Allow
// under a Host that is the IP address the connection arrived at; every
// other request, and HealthPath when Healthy is nil, goes to next
// unchanged. go-fabric-server's livez and localHost
// (internal/daemon/web.go, b786537) follow this one and localHost. It
// stands ahead of the client filter: a probe inside the container or on
// the host comes from loopback, which WEB_ALLOW need not name.
func (s *Server) health(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := r.URL.Path == LivePath || r.URL.Path == HealthPath && s.opts.Healthy != nil
		if !route || r.Method != http.MethodGet && r.Method != http.MethodHead || !s.probe(r) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.URL.Path == LivePath || s.opts.Healthy() {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ok\n")
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "unavailable\n")
	})
}

// probe reports whether r may read the health answer: a loopback client
// under a loopback Host, or, with Watchdog, a client in Allow that names
// the listener's own address as the Host — what an HTTP client asking
// http://<address>:<port>/healthz sends, and no browser on a DNS name
// does.
func (s *Server) probe(r *http.Request) bool {
	if loopbackClient(r) && loopbackHost(r.Host) {
		return true
	}
	return s.opts.Watchdog && s.allowed(r) && localHost(r)
}

// allowed reports whether r's client address is in Allow; an empty Allow
// admits none here.
func (s *Server) allowed(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && slices.ContainsFunc(s.allow, ip.Equal)
}

// localHost reports whether r's Host, its port stripped, is the IP literal
// of the local address the connection arrived at.
func localHost(r *http.Request) bool {
	local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.Equal(local.IP)
}

// loopbackClient reports whether r's client address is a loopback one.
func loopbackClient(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err == nil && ip != nil && ip.IsLoopback()
}

// loopbackHost reports whether host, its port stripped, is localhost or
// a loopback IP literal (an IPv6 one in brackets).
func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// pools is the connection pool of a client's address: loopback's, the
// admitted clients' or the refused ones' (limits).
func (s *Server) pools() func(netip.Addr) *connPool {
	pool := func(name string, l [2]int) *connPool { return &connPool{name: name, total: l[0], perClient: l[1]} }
	loopback, admitted, refused := pool("loopback", s.limits.loopback), pool("admitted", s.limits.admitted), pool("refused", s.limits.refused)
	return func(client netip.Addr) *connPool {
		switch {
		case client.IsLoopback():
			return loopback
		case len(s.allow) == 0 || slices.ContainsFunc(s.allow, net.IP(client.AsSlice()).Equal):
			return admitted
		default:
			return refused
		}
	}
}

// Run serves until ctx ends.
func (s *Server) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr: s.opts.Listen, Handler: s.Handler(),
		ReadHeaderTimeout: s.limits.header, ReadTimeout: s.limits.read, WriteTimeout: s.limits.write, IdleTimeout: s.limits.idle,
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", s.opts.Listen)
	if err != nil {
		return fmt.Errorf("web: %w", err)
	}
	if a, ok := ln.Addr().(*net.TCPAddr); s.opts.Loopback && (!ok || !a.IP.IsLoopback()) {
		_ = ln.Close()
		return fmt.Errorf("web: %s bound %s, which is not a loopback address; with WEB_ADMIN and no WEB_ALLOW the web UI serves loopback only", s.opts.Listen, ln.Addr())
	}
	ln = limitConns(ln, s.pools(), func(pool string, client netip.Addr, refused int) {
		s.log.Warn("web.connections_refused", slog.String("clients", pool), slog.String("last", client.String()), slog.Int("refused", refused),
			slog.String("hint", "too many connections at once; more are closed until some end"))
	})
	s.log.Info("web.listening", slog.String("addr", ln.Addr().String()), slog.Int("allow", len(s.allow)))
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// From is a predicate that admits a request whose client address is ip:
// the add-on's Host check admits the Ingress proxy by it. The proxy's
// address says who sent the request, not who the user is; the add-on's
// administrator check is [IngressAdmin].
func From(ip string) func(*http.Request) bool {
	want := net.ParseIP(ip)
	return func(r *http.Request) bool {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		got := net.ParseIP(host)
		return err == nil && got != nil && want != nil && got.Equal(want)
	}
}

// Ingress user headers: the Supervisor sets the Home Assistant user's
// groups on every request it forwards through Ingress, comma-separated
// (supervisor/api/ingress.py:412-419, supervisor/const.py:115, :625,
// :653-659 at fe91b8db; from Supervisor 2026.10.4).
const (
	UserGroupsHeader = "X-Remote-User-Groups"
	AdminGroup       = "system-admin"
)

// IngressAdmin is the add-on's Admin: a request from the Ingress proxy at
// proxy whose user is a Home Assistant administrator — UserGroupsHeader
// lists AdminGroup (an owner's groups include it). Without the header the
// request is no administrator's. The daemon applies it on a Supervisor of
// 2026.10.4 or later, which it reads at start (cmd/ha2fabric
// supervisorGate).
func IngressAdmin(proxy string) func(*http.Request) bool {
	from := From(proxy)
	return func(r *http.Request) bool {
		if !from(r) {
			return false
		}
		for _, v := range r.Header.Values(UserGroupsHeader) {
			for g := range strings.SplitSeq(v, ",") {
				if strings.TrimSpace(g) == AdminGroup {
					return true
				}
			}
		}
		return false
	}
}

// ReadOnly is an Admin that admits no request: the stand-alone UI without
// WEB_ADMIN, which since go-fabric-ui v0.10 serves the status page only —
// exposure, fabrics, endpoints, diagnostics, pairing and the operation log
// are administrator routes.
func ReadOnly(*http.Request) bool { return false }
