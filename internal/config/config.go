// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package config is the daemon's configuration: environment variables,
// each overridden by its command-line flag, defaulted and validated as a
// whole, every problem in one error, in the form of go-zendure2mqtt's
// internal/config. The access token is read from the environment only — a
// flag would show it in the process list — and never printed.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/text"
)

// The Supervisor's WebSocket proxy to Core and the token it puts in an
// add-on's environment (https://developers.home-assistant.io/docs/apps/
// communication, "WebSocket API" and "Your token"), and the Unix socket
// of its API it mounts into the add-on: SUPERVISOR_SOCKET, set unless the
// slug is too long for a socket path (supervisor docker/app.py:245-248,
// mounted read-only at :467-484, at 35a0ef4). The socket serves every
// route of the TCP API at the same paths and identifies the add-on by
// itself, without a token (api/sockets.py:57-88,
// api/middleware/security.py:349-359 at 35a0ef4); the token is injected
// only while the add-on keeps the deprecated TCP API (docker/app.py:
// 254-256 at 35a0ef4).
const (
	SupervisorURL       = "ws://supervisor/core/websocket"
	SupervisorTokenEnv  = "SUPERVISOR_TOKEN"
	SupervisorSocketEnv = "SUPERVISOR_SOCKET"
)

// Defaults. The commissioning values are the public test values of
// go-fabric's cookbook (docs/guides/embed-in-a-daemon.md §2 at v0.52.0, CSA test
// vendor 0xFFF1, product 0x8001). The passcode has no default: without
// PASSCODE the configured node's is random, drawn on the first start and
// kept beside the store (internal/nodes ConfiguredPasscode).
const (
	DefaultListen        = ":5540"
	DefaultDiscriminator = 3840
	DefaultVendorID      = 0xFFF1
	DefaultProductID     = 0x8001
	DefaultLabel         = "Matter Bridge"
	DefaultWebListen     = "127.0.0.1:8099"
	// DefaultNodeLimit is how many nodes the web UI may create beside the
	// configured one (NODE_LIMIT); MaxNodeLimit bounds the option. Each
	// node is a Matter node of its own — a port, mDNS records, a store —
	// and every one re-plans on each Home Assistant registry change.
	DefaultNodeLimit = 8
	// DefaultIssueURL is where the web UI files an issue about a
	// diagnostic report unless ISSUE_URL says otherwise: this project's
	// tracker, with go-fabric-ui's placeholders. It opens the bug form and
	// puts the issue text into the form's report field: the shared issue
	// guard closes an issue whose body matches no form, and accepts the
	// report field, which carries the report's schema marker, in place of
	// the raw log and report uploads.
	DefaultIssueURL = "https://github.com/thingfabric/go-ha2fabric/issues/new?template=bug_report.yml&title={title}&report={body}"
	// LegacyIssueURL is the default before the issue form took the report:
	// a free body, which the issue guard closes. Home Assistant keeps an
	// add-on's stored options across updates, so an install carries it
	// until the user edits it; Load reads it as [DefaultIssueURL].
	// The form's URL and this reading of the old one are go-fabric-server's
	// (internal/daemon/guard.go, 5871ec7).
	LegacyIssueURL = "https://github.com/thingfabric/go-ha2fabric/issues/new?title={title}&body={body}"
	// IssueURLOff is the ISSUE_URL that offers no issue link.
	IssueURLOff      = "off"
	MaxNodeLimit     = 32
	DefaultStoreFile = "ha2fabric.db"
	// AddonStorePath is the store in the add-on's persistent /data.
	AddonStorePath = "/data/" + DefaultStoreFile
	// SelectionFile is the web UI's overrides file, beside the store.
	SelectionFile = "selection.json"
	// TestPasscode is the public test passcode of go-fabric's examples and
	// test harness (fabrictest.DefaultPasscode, fabrictest/device.go:34 at
	// v0.52.0) and the default before 0.7.0: valid, so it is honoured when
	// set explicitly, with a warning. go-fabric exposes no list of such
	// values; its validator refuses only the trivial ones.
	TestPasscode = 20202021
	// IngressProxy is the Supervisor's Ingress proxy address, the only
	// client an add-on's Ingress port may serve
	// (developers.home-assistant.io docs/apps/presentation.md "Ingress" at
	// 50b5188).
	IngressProxy = "172.30.32.2"
)

// Config is the daemon's configuration.
type Config struct {
	// HAURL is the WebSocket API's URL; in an add-on (HA_URL unset) the
	// Supervisor's proxy.
	HAURL string
	// HAToken is the access token: HA_TOKEN, else, when HAURL is the
	// Supervisor's proxy (SupervisorURL), SUPERVISOR_TOKEN; empty
	// in an add-on that reaches the proxy over SUPERVISOR_SOCKET without a
	// token. It is never logged or persisted.
	HAToken string
	// HASocket is the Unix socket the Home Assistant connection takes
	// instead of TCP: SUPERVISOR_SOCKET when HAURL is the Supervisor's
	// proxy (SupervisorURL), else empty.
	HASocket string
	// Addon is whether the daemon runs as an add-on: SUPERVISOR_SOCKET
	// names a path that exists, or, while the Supervisor still injects
	// it, SUPERVISOR_TOKEN is set.
	Addon bool
	// SupervisorSocket is SUPERVISOR_SOCKET when that path exists: the
	// daemon reaches the Supervisor's API over it (cmd/ha2fabric
	// supervisorGate, addonAddress). Empty, the API is reached over TCP
	// with SupervisorToken.
	SupervisorSocket string
	// SupervisorToken is SUPERVISOR_TOKEN: in the add-on the daemon reads
	// the Supervisor's version with it (cmd/ha2fabric supervisorGate). It
	// is never logged or persisted.
	SupervisorToken string

	Listen string
	// MDNSInterfaces restricts the nodes' mDNS responder to these host
	// interfaces (MDNS_INTERFACES, comma- or newline-separated); empty
	// advertises on every multicast-capable one (go-fabric node.MDNS
	// Interfaces since v0.19.1, node.MDNSResponder.Interfaces since v0.36.0). One host, one set: every node gets it.
	MDNSInterfaces []string
	// Passcode is PASSCODE; 0 when unset, and the daemon then uses the
	// random one kept beside the store (internal/nodes
	// ConfiguredPasscode) before it builds the node.
	Passcode      uint32
	Discriminator uint16
	VendorID      datatype.VendorID
	ProductID     uint16
	Label         string
	StorePath     string

	Include, Exclude []string
	// IncludeLabels and ExcludeLabels are Home Assistant labels, by name
	// (case-insensitive) or label_id; a device's label counts for each of
	// its entities.
	IncludeLabels, ExcludeLabels []string
	ExposeAssist                 bool
	// SelectionPath is the web UI's overrides file: selection.json beside
	// the store (/data/selection.json in the add-on).
	SelectionPath string

	LogLevel slog.Level
	// WebListen is the web UI's address; empty disables it.
	WebListen string
	// WebAllow restricts the web UI to these client addresses; empty
	// allows every one. In the add-on it is the Ingress proxy's
	// 172.30.32.2, the default there, and nothing else is accepted.
	WebAllow []string
	// WebAllowedHosts are the DNS names a stand-alone web UI answers under
	// besides loopback names and IP addresses (WEB_ALLOWED_HOSTS, comma-
	// separated; go-fabric-ui Options.AllowedHosts, which refuses an entry
	// with a scheme, port, path or wildcard). The add-on needs none: the
	// Ingress proxy is admitted by its address.
	WebAllowedHosts []string
	// WebAdmin lets a stand-alone web UI write (change the selection,
	// open the window, remove a fabric) and show the pairing code, with
	// the UI's per-process token against cross-site requests. Default
	// false: the stand-alone UI serves the status page only (go-fabric-ui
	// v0.10's administrator reading routes). The add-on ignores it: there
	// a Home Assistant administrator, through Ingress, is the web UI's
	// administrator (cmd/ha2fabric admin).
	WebAdmin bool
	// WindowWhileUnpaired opens each node's commissioning window by itself
	// while no controller has paired it (WINDOW_WHILE_UNPAIRED, default
	// false: an administrator opens it on the pairing page). Where no page
	// can open one, the nodes open theirs whatever it says
	// ([Config.WindowOnDemand]).
	WindowWhileUnpaired bool

	// Camera maps camera entities onto go-fabric's Camera device type and
	// relays their WebRTC signalling (CAMERA, default false). It is off
	// until a live test with Apple Home has passed: go-fabric's ecosystem
	// gate keeps camera clusters out of host devices before that
	// (go-fabric docs/guides/camera.md:761-776 at v0.52.0).
	Camera bool

	// NodeLimit is how many nodes the web UI may create beside the
	// configured one (NODE_LIMIT, default 8, 0 to 32); the registry's
	// nodes live in nodes.json beside the store (internal/nodes).
	NodeLimit int

	// IssueURL is the web UI's issue template for a diagnostic report
	// (ISSUE_URL, go-fabric-ui's Options.IssueURL): an http or https URL
	// with {title} and {body} for the URL-encoded issue title and the
	// report's public variant; empty (ISSUE_URL=off) offers only the
	// copy. Default [DefaultIssueURL].
	IssueURL string

	// DumpPlan prints every candidate entity's verdict and exits.
	DumpPlan bool
	// Version prints the version and exits.
	Version bool
	// Health asks the running daemon whether Home Assistant is connected,
	// Live whether it is alive, and exits (--health, --live; cmd/ha2fabric's
	// probe): on BackupSocket, or without one on the web listener. Like
	// Version they return from Load before any validation: they need no Home
	// Assistant URL or token.
	Health, Live bool

	// Backup is --backup: snapshot or remove, the add-on's backup_pre
	// and backup_post hooks (cmd/ha2fabric's backupHook). It asks the
	// running daemon on BackupSocket and exits; like Health it needs no
	// Home Assistant URL or token, since the Supervisor runs it with the
	// container's environment and not run.sh's.
	Backup string
	// BackupSocket is the daemon's local Unix socket (BACKUP_SOCKET): the
	// daemon serves the hot backup and the health routes on it, the hooks and
	// the health check call it. Empty, it serves neither there. The add-on
	// sets /run/ha2fabric/backup.sock, the plain image /data/run/ha2fabric.sock.
	BackupSocket string
	// SnapshotOnStop copies every store to its backup snapshot once the
	// nodes stopped (SNAPSHOT_ON_STOP, default false): the Supervisor
	// runs no pre-backup hook for a stopped add-on. The add-on sets it.
	SnapshotOnStop bool
}

// The values of --backup.
const (
	BackupSnapshot = "snapshot"
	BackupRemove   = "remove"
)

// Exposure is the configured exposure rule.
func (c *Config) Exposure() expose.Rule {
	return expose.Rule{Assist: c.ExposeAssist, Include: c.Include, Exclude: c.Exclude, IncludeLabels: c.IncludeLabels, ExcludeLabels: c.ExcludeLabels}
}

// TokenInClear reports whether the token travels unencrypted to another
// host: HA_URL is ws:// and its host is neither a loopback address nor
// "localhost" nor the Supervisor's internal name (the add-on's hop). The
// daemon warns about it and does not refuse it: Home Assistant serves
// plain HTTP by default, so for many installations there is no wss://
// endpoint to prefer.
func (c *Config) TokenInClear() bool {
	u, err := url.Parse(c.HAURL)
	if err != nil || u.Scheme != "ws" {
		return false
	}
	h := u.Hostname()
	if h == "localhost" || h == "supervisor" {
		return false
	}
	ip := net.ParseIP(h)
	return ip == nil || !ip.IsLoopback()
}

// PasscodeIsTestValue reports whether the passcode is the public
// [TestPasscode], which anyone in reach of the commissioning window can
// use; the daemon warns about it.
func (c *Config) PasscodeIsTestValue() bool { return c.Passcode == TestPasscode }

// ValidationError aggregates every problem [Load] found.
type ValidationError struct{ Issues []string }

func (e *ValidationError) Error() string {
	if len(e.Issues) == 1 {
		return "config: " + e.Issues[0]
	}
	return fmt.Sprintf("config: %d issues:\n  - %s", len(e.Issues), strings.Join(e.Issues, "\n  - "))
}

// Env reads the environment; tests pass a map.
type Env func(key string) (string, bool)

// OSEnv is the process environment.
func OSEnv(key string) (string, bool) { return os.LookupEnv(key) }

// MapEnv is an environment of a map.
func MapEnv(m map[string]string) Env {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

// Load reads the environment, then the flags of args (which win),
// defaults what is unset and validates the whole. The usage text goes to
// out on -h.
func Load(args []string, env Env, out io.Writer) (*Config, error) {
	get := func(k string) string {
		v, _ := env(k)
		return strings.TrimSpace(v)
	}
	var issues []string
	add := func(format string, a ...any) { issues = append(issues, fmt.Sprintf(format, a...)) }

	fs := flag.NewFlagSet("ha2fabric", flag.ContinueOnError)
	fs.SetOutput(out)
	str := func(name, envKey, def, usage string) *string {
		v := def
		if e := get(envKey); e != "" {
			v = e
		}
		return fs.String(name, v, usage+" ("+envKey+")")
	}
	// HA_URL's flag shows no default either: the environment's value may
	// carry a credential that Load refuses only after -h printed it.
	haURL := fs.String("ha-url", "", "Home Assistant WebSocket URL, e.g. wss://homeassistant.local:8123/api/websocket (HA_URL)")
	listen := str("listen", "LISTEN", DefaultListen, "UDP listen address of the Matter node")
	mdnsIfaces := str("mdns-interfaces", "MDNS_INTERFACES", "", "host interfaces the mDNS responder announces on (comma-separated); empty is every interface")
	// The passcode's flag shows no default: the environment's value would
	// be printed by -h. The environment is the place for it; the flag puts
	// it in the process list.
	passcode := fs.String("passcode", "", "setup passcode (PASSCODE; set it in the environment, a flag shows in the process list)")
	discr := str("discriminator", "DISCRIMINATOR", strconv.Itoa(DefaultDiscriminator), "12-bit discriminator")
	vendor := str("vendor-id", "VENDOR_ID", fmt.Sprintf("0x%04X", DefaultVendorID), "vendor id")
	product := str("product-id", "PRODUCT_ID", fmt.Sprintf("0x%04X", DefaultProductID), "product id")
	label := str("label", "LABEL", DefaultLabel, "the bridge's node label")
	store := str("store-path", "STORE_PATH", "", "the node's SQLite store file")
	include := str("include", "INCLUDE", "", "entity ids or globs always exposed (comma-separated)")
	exclude := str("exclude", "EXCLUDE", "", "entity ids or globs never exposed (comma-separated)")
	includeLabels := str("include-labels", "INCLUDE_LABELS", "", "Home Assistant labels (name or id) whose entities are exposed (comma-separated)")
	excludeLabels := str("exclude-labels", "EXCLUDE_LABELS", "", "Home Assistant labels (name or id) whose entities are never exposed (comma-separated)")
	assist := str("expose-assist", "EXPOSE_ASSIST", "true", "follow Home Assistant's expose-to-Assist setting")
	level := str("log-level", "LOG_LEVEL", "info", "debug, info, warn or error")
	// Set and empty is an answer here, as it is for the flag: it turns the
	// web UI off. Only an unset WEB_LISTEN takes the default.
	webDefault := DefaultWebListen
	if v, set := env("WEB_LISTEN"); set && strings.TrimSpace(v) == "" {
		webDefault = ""
	}
	web := str("web-listen", "WEB_LISTEN", webDefault, "web UI address; empty disables it")
	allow := str("web-allow", "WEB_ALLOW", "", "client addresses allowed on the web UI (comma-separated); empty allows all")
	allowedHosts := str("web-allowed-hosts", "WEB_ALLOWED_HOSTS", "", "DNS names the web UI answers under besides loopback names and IP addresses (comma-separated)")
	webAdmin := str("web-admin", "WEB_ADMIN", "false", "stand-alone: let the web UI write and show the pairing code")
	window := str("window-while-unpaired", "WINDOW_WHILE_UNPAIRED", "false", "keep a node's commissioning window open while no controller has paired it; by default the web UI's pairing page opens it")
	cam := str("camera", "CAMERA", "false", "map camera entities and relay their WebRTC signalling (opt-in)")
	limit := str("node-limit", "NODE_LIMIT", strconv.Itoa(DefaultNodeLimit), "how many nodes the web UI may create beside the configured one")
	// ISSUE_URL's flag shows the built-in default, not the environment's
	// value, which may carry a credential that Load refuses only after the
	// usage text printed it.
	issue := fs.String("issue-url", DefaultIssueURL, "where the web UI files an issue about a diagnostic report, {title} and {body} its placeholders; off offers none (ISSUE_URL)")
	dump := fs.Bool("dump-plan", false, "print every candidate entity's verdict and exit")
	ver := fs.Bool("version", false, "print the version and exit")
	backup := fs.String("backup", "", "snapshot or remove: ask the running daemon on BACKUP_SOCKET for the hot backup's store snapshots, or to remove them, and exit (the add-on's backup hooks)")
	backupSocket := str("backup-socket", "BACKUP_SOCKET", "", "the Unix socket of the hot backup and the health check; empty serves none")
	snapshotOnStop := str("snapshot-on-stop", "SNAPSHOT_ON_STOP", "false", "copy every store to its backup snapshot when the daemon stops")
	health := fs.Bool("health", false, "ask the running daemon, on BACKUP_SOCKET or else WEB_LISTEN, and exit 0 when Home Assistant is connected, 1 otherwise")
	live := fs.Bool("live", false, "ask the running daemon, on BACKUP_SOCKET or else WEB_LISTEN, and exit 0 when it answers, 1 otherwise (the images' health check)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		add("unexpected arguments %q", fs.Args())
	}
	if *passcode == "" {
		*passcode = get("PASSCODE")
	}
	if v := get("ISSUE_URL"); v != "" {
		given := false
		fs.Visit(func(f *flag.Flag) { given = given || f.Name == "issue-url" })
		if !given {
			*issue = v
		}
	}

	c := &Config{DumpPlan: *dump, Version: *ver, Health: *health, Live: *live}
	supervisor := get(SupervisorTokenEnv)
	if sock := get(SupervisorSocketEnv); sock != "" {
		if _, err := os.Stat(sock); err == nil {
			c.SupervisorSocket = sock
		}
	}
	c.Addon = c.SupervisorSocket != "" || supervisor != ""
	c.SupervisorToken = supervisor
	c.HAURL = *haURL
	if c.HAURL == "" {
		c.HAURL = get("HA_URL")
	}
	if c.HAURL == "" && c.Addon {
		c.HAURL = SupervisorURL
	}
	c.HAToken = get("HA_TOKEN")
	if c.HAURL == SupervisorURL {
		// The Supervisor's socket and its token belong to the Supervisor's
		// address: another HA_URL needs an HA_TOKEN of its own.
		c.HASocket = c.SupervisorSocket
		if c.HAToken == "" {
			c.HAToken = supervisor
		}
	}
	c.Listen = *listen
	c.MDNSInterfaces = splitInterfaces(*mdnsIfaces, add)
	c.Label = strings.TrimSpace(*label)
	c.StorePath = *store
	if c.StorePath == "" {
		c.StorePath = DefaultStoreFile
		if c.Addon {
			c.StorePath = AddonStorePath
		}
	}
	c.Include, c.Exclude = expose.Split(*include), expose.Split(*exclude)
	c.IncludeLabels, c.ExcludeLabels = SplitLabels(*includeLabels), SplitLabels(*excludeLabels)
	c.SelectionPath = filepath.Join(filepath.Dir(c.StorePath), SelectionFile)
	c.WebListen = strings.TrimSpace(*web)
	c.WebAllow = expose.Split(*allow)
	if c.Addon && len(c.WebAllow) == 0 {
		// The add-on's web UI serves the Ingress proxy only, whatever
		// started the daemon; the admin check relies on it.
		c.WebAllow = []string{IngressProxy}
	}
	c.WebAllowedHosts = expose.Split(*allowedHosts)
	c.Backup = strings.TrimSpace(*backup)
	c.BackupSocket = strings.TrimSpace(*backupSocket)

	if c.Backup != "" && !c.Version && !c.Health && !c.Live {
		if c.Backup != BackupSnapshot && c.Backup != BackupRemove {
			add("--backup must be %s or %s, got %q", BackupSnapshot, BackupRemove, c.Backup)
		}
		if c.BackupSocket == "" {
			add("--backup needs BACKUP_SOCKET (--backup-socket)")
		}
		if len(issues) > 0 {
			return nil, &ValidationError{Issues: issues}
		}
		return c, nil
	}
	if c.Version || c.Health || c.Live {
		return c, nil
	}
	if b, err := strconv.ParseBool(*snapshotOnStop); err != nil {
		add("SNAPSHOT_ON_STOP must be true or false, got %q", *snapshotOnStop)
	} else {
		c.SnapshotOnStop = b
	}
	if c.HAURL == "" {
		add("HA_URL is required outside the add-on")
	} else if msg := checkHAURL(c.HAURL); msg != "" {
		add("HA_URL %s", msg)
	}
	if c.HAToken == "" && c.HASocket == "" {
		add("HA_TOKEN is required outside the add-on, and with an HA_URL of its own in it (a long-lived access token)")
	}
	if err := hostPort(c.Listen); err != nil {
		add("LISTEN %v", err)
	}
	if *passcode == "" {
		// Unset: the daemon's random one (Passcode).
	} else if p, err := strconv.ParseUint(*passcode, 10, 32); err != nil {
		// The value is not echoed, here and below: it is mostly the right
		// passcode with a slip in it.
		add("PASSCODE must be a number of 1 to 8 digits, without spaces or dashes")
	} else if node.ValidateSetupPIN(uint32(p)) != nil {
		add("PASSCODE is trivially guessable or out of range (1 to 99999998)")
	} else {
		c.Passcode = uint32(p)
	}
	if d, err := strconv.ParseUint(*discr, 0, 16); err != nil || d > node.MaxDiscriminator {
		add("DISCRIMINATOR must be 0..%d, got %q", node.MaxDiscriminator, *discr)
	} else {
		c.Discriminator = uint16(d)
	}
	c.VendorID = datatype.VendorID(id16(*vendor, "VENDOR_ID", add))
	c.ProductID = id16(*product, "PRODUCT_ID", add)
	if c.Label == "" {
		add("LABEL must not be empty")
	} else if len(c.Label) > 32 {
		// NodeLabel is at most 32 bytes (go-fabric
		// cluster/core/basic_information.go:607-609 at v0.52.0).
		add("LABEL is %d bytes, at most 32", len(c.Label))
	} else if !text.Safe(c.Label) {
		add("LABEL must be UTF-8 text without control or bidirectional control characters, got %q", c.Label)
	}
	if dir := filepath.Dir(c.StorePath); dir != "." {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			add("STORE_PATH directory %q does not exist", dir)
		}
	}
	if err := c.Exposure().Validate(); err != nil {
		add("INCLUDE/EXCLUDE %v", err)
	}
	if b, err := strconv.ParseBool(*assist); err != nil {
		add("EXPOSE_ASSIST must be true or false, got %q", *assist)
	} else {
		c.ExposeAssist = b
	}
	if b, err := strconv.ParseBool(*webAdmin); err != nil {
		add("WEB_ADMIN must be true or false, got %q", *webAdmin)
	} else {
		c.WebAdmin = b
	}
	if b, err := strconv.ParseBool(*window); err != nil {
		add("WINDOW_WHILE_UNPAIRED must be true or false, got %q", *window)
	} else {
		c.WindowWhileUnpaired = b
	}
	if b, err := strconv.ParseBool(*cam); err != nil {
		add("CAMERA must be true or false, got %q", *cam)
	} else {
		c.Camera = b
	}
	if v, err := strconv.Atoi(*limit); err != nil || v < 0 || v > MaxNodeLimit {
		add("NODE_LIMIT must be 0..%d, got %q", MaxNodeLimit, *limit)
	} else {
		c.NodeLimit = v
	}
	switch v := strings.TrimSpace(*issue); {
	case v == IssueURLOff || v == "":
	case v == LegacyIssueURL:
		c.IssueURL = DefaultIssueURL
	case validIssueURL(v):
		c.IssueURL = v
	default:
		// No part of the value is echoed: a credential may stand in any of
		// them, a user name or what reads as a scheme included.
		add("ISSUE_URL must be an http or https URL with a host and without a user or password, or %s", IssueURLOff)
	}
	if err := c.LogLevel.UnmarshalText([]byte(*level)); err != nil {
		add("LOG_LEVEL must be debug, info, warn or error, got %q", *level)
	}
	if c.WebListen != "" {
		if err := hostPort(c.WebListen); err != nil {
			add("WEB_LISTEN %v", err)
		}
	}
	for _, a := range c.WebAllow {
		if net.ParseIP(a) == nil {
			add("WEB_ALLOW %q is not an IP address", a)
		}
	}
	if c.Addon && !slices.Equal(c.WebAllow, []string{IngressProxy}) {
		add("WEB_ALLOW in the add-on is the Ingress proxy %s only, got %q", IngressProxy, strings.Join(c.WebAllow, ","))
	}
	// WEB_ADMIN makes whoever reaches the port the administrator, over plain
	// HTTP: off loopback only with WEB_ALLOW naming who that is. An address
	// filter is not authentication; it is the explicit statement. The add-on
	// ignores WEB_ADMIN.
	if c.WebAdmin && !c.Addon && c.WebListen != "" && len(c.WebAllow) == 0 && !loopback(c.WebListen) {
		add("WEB_ADMIN=true on WEB_LISTEN %q, which is not a loopback address, makes every client that reaches it the administrator: set WEB_ALLOW to the administrators' addresses, or bind WEB_LISTEN to loopback (%s)", c.WebListen, DefaultWebListen)
	}
	for _, h := range c.WebAllowedHosts {
		if msg := allowedHost(h); msg != "" {
			add("WEB_ALLOWED_HOSTS %q %s", h, msg)
		}
	}
	if len(issues) > 0 {
		return nil, &ValidationError{Issues: issues}
	}
	return c, nil
}

// checkHAURL says what is wrong with HA_URL, or "": it parses, its scheme
// is ws or wss, it names a host and, if any, a port in range, and it
// carries no user or password — the token is HA_TOKEN's, and a URL is
// logged. No message echoes the URL, which may hold such a part.
func checkHAURL(s string) string {
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return "does not parse as a URL"
	case u.User != nil:
		return "carries a user or password; the token is HA_TOKEN's, and the URL is logged"
	case u.Scheme != "ws" && u.Scheme != "wss":
		return "must be a ws:// or wss:// URL"
	case u.Hostname() == "":
		return "names no host"
	case strings.Contains(u.Hostname(), ":") && !strings.HasPrefix(u.Host, "["):
		// net/url takes ws://::/x, which its http form refuses.
		return "names an IPv6 address without brackets ([::1])"
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return fmt.Sprintf("port must be 1..65535, got %q", p)
		}
	}
	return ""
}

func id16(s, key string, add func(string, ...any)) uint16 {
	v, err := strconv.ParseUint(s, 0, 16)
	if err != nil || v == 0 {
		add("%s must be 1..0xFFFF, got %q", key, s)
		return 0
	}
	return uint16(v)
}

func hostPort(s string) error {
	_, port, err := net.SplitHostPort(s)
	if err != nil {
		return fmt.Errorf("must be host:port, got %q", s)
	}
	p, err := strconv.Atoi(port)
	if err != nil || p < 1 || p > 65535 {
		return fmt.Errorf("port must be 1..65535, got %q", port)
	}
	return nil
}

// loopback reports whether the host of the address hostPort is a
// loopback address or "localhost"; an empty host is every interface.
func loopback(hostPort string) bool {
	h, _, err := net.SplitHostPort(hostPort)
	if err != nil {
		return false
	}
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// allowedHost says what is wrong with a WEB_ALLOWED_HOSTS entry, or "":
// go-fabric-ui's rules for Options.AllowedHosts (fabricui/host.go:105-125
// at v0.37.0), checked here so a wrong value fails at start like every
// other option instead of after the node opened its store. An IP address
// needs no entry: the Host check admits every one.
func allowedHost(h string) string {
	switch {
	case net.ParseIP(strings.Trim(h, "[]")) != nil:
		return "is an IP address, which needs no entry"
	case strings.Contains(h, "://"):
		return "has a scheme; name the host only"
	case strings.ContainsAny(h, ":[]"):
		return "has a port; name the host only"
	case strings.Contains(h, "/"):
		return "has a path; name the host only"
	case strings.Contains(h, "*"):
		return "has a wildcard; name each host"
	case strings.ContainsFunc(h, unicode.IsSpace):
		// White space the list does not split on (\v, \r, U+00A0, …).
		return "has white space"
	}
	return ""
}

// splitInterfaces reads MDNS_INTERFACES: comma- or newline-separated (the
// add-on hands a list one item per line). Blank is every interface; an
// empty name between separators or a name given twice is refused, as
// go-fabric's node.Config.Validate refuses them (node/config.go:1354-1361
// at v0.52.0),
// so the operator reads it here, with the variable's name, first.
func splitInterfaces(s string, add func(string, ...any)) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	for _, f := range strings.Split(strings.ReplaceAll(s, "\n", ","), ",") {
		switch f = strings.TrimSpace(f); {
		case f == "":
			add("MDNS_INTERFACES holds an empty interface name, got %q", s)
		case slices.Contains(out, f):
			add("MDNS_INTERFACES names %q twice", f)
		default:
			out = append(out, f)
		}
	}
	return out
}

// SplitLabels reads a label list: comma- or newline-separated, since a
// label name may hold spaces ("Living room"); empty items dropped.
func SplitLabels(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// ErrHelp is flag.ErrHelp: -h was given.
var ErrHelp = flag.ErrHelp

// IsHelp reports whether err is the -h of [Load].
func IsHelp(err error) bool { return errors.Is(err, flag.ErrHelp) }

// validIssueURL reports whether v is an http or https URL with a host:
// the shape go-fabric-ui opens in a new tab (Options.IssueURL).
// go-fabric-server's checkIssueURL (internal/daemon/guard.go) follows it.
func validIssueURL(v string) bool {
	u, err := url.Parse(v)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}
