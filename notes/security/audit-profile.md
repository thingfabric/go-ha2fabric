# Security audit profile

What a security audit of this repository starts from. It is the input of the
owner's `security-audit` method, which several repositories share and which is
kept outside this one. The page describes structure, assumptions and decisions.
It never names an open finding; a vulnerability is reported as
[`SECURITY.md`](../../SECURITY.md) says, which also sets the scope. The
operator's view (files, ports, the token, the web UI, pairing) is
[`docs/operations.md`](../../docs/operations.md) and is not repeated here.

go-ha2fabric is one daemon, shipped as a Home Assistant add-on, a container
image and a binary. It holds an administrator's access to Home Assistant on one
side and is a Matter bridge on the other.

## What is worth protecting

1. **Control of the home.** Locks, covers, valves, heating, and the scripts,
   scenes and automations a controller can start through Home Assistant.
2. **The access to Home Assistant.** `HA_TOKEN` or `SUPERVISOR_TOKEN`, or the
   Supervisor's API socket. Each acts as an administrator.
3. **The Matter identity.** Each node's store with its keys, fabrics and access
   control, the passcodes in `nodes.json` and `passcode.json`, and the store
   snapshots, which hold the same data.
4. **The exposure decision.** An entity that is hidden, disabled, excluded or
   switched off in the web UI must not reach a controller.
5. **Truth and availability.** The states controllers automate on, and the
   process that serves them.
6. **Personal data.** Entity names, camera stills and signalling, logs and
   diagnostic reports.

## Attackers

| Attacker | Has | In scope |
| --- | --- | --- |
| Device in the LAN | reaches the Matter ports and mDNS, and the web UI where it listens beyond loopback | yes |
| Website in an administrator's browser | requests across origins, DNS rebinding | yes |
| Home Assistant user without administrator rights | opens the add-on through ingress | yes, for everything beyond the status page |
| Commissioned controller | what its fabric's access control admits | yes for entities that are not exposed, services outside the table and resource use; operating an exposed entity is accepted |
| Whoever shapes an entity in Home Assistant | names, states, attributes, option lists, labels | yes, for crashes, resource use, forged log or page content and changed exposure |
| Another add-on on the same Home Assistant | the Supervisor's internal network | yes, apart from the recorded limit under "Accepted by decision" |
| Position between daemon and Home Assistant | reads and changes traffic | yes with `wss://`; accepted with `ws://` |
| Local user on the host | other files and processes | yes, for data files and the backup socket |
| Supply chain | actions, base images, modules | yes |
| Home Assistant administrator, whoever sets options or environment | full control already | no, but a dangerous default is a result |

## Entry points

| Entry point | Default | Protection | Code |
| --- | --- | --- | --- |
| Web UI and API, stand-alone | on, plain HTTP, `127.0.0.1:8099`; status page only | administration only with `WEB_ADMIN` (off): then go-fabric-ui's per-process token, which the status route gives to whoever reaches the port. `WEB_ADMIN` beyond loopback is refused without `WEB_ALLOW`. Host and Origin checks; other DNS names only through `WEB_ALLOWED_HOSTS` | `Server.Run`, `ReadOnly` in `internal/web/web.go`; `webOptions`, `admin` in `cmd/ha2fabric/main.go`; `Load` in `internal/config/config.go` |
| Web UI and API, add-on ingress | on, plain HTTP, port 8486 at the add-on's own address | only the client `172.30.32.2`; administrator only when the proxy's `X-Remote-User-Groups` lists `system-admin` and the Supervisor was read as 2026.10.4 or later; everyone else gets the status page; `panel_admin` | `IngressAdmin`, `From` in `internal/web/web.go`; `supervisorGate`, `addonWebListen` in `cmd/ha2fabric/supervisor.go`; `addon/config.yaml` |
| `GET /healthz`, `GET /livez` | on, no login | loopback client with a loopback Host; in the add-on also an allowed client that names the listener's own address; answers a state word only | `probe` in `internal/web/web.go` |
| Matter over UDP | on, `:5540` on every interface; each further node on its own port above | go-fabric's sessions and access control | `internal/config/node.go`, `Allocate` in `internal/nodes/nodes.go`, `internal/bridge/bridge.go` |
| Matter over TCP | off; on with `CAMERA`, same port | as above | `internal/config/node.go` |
| mDNS | on, every multicast interface unless `MDNS_INTERFACES` names some | go-fabric's parser | `internal/config/node.go` |
| Commissioning window | closed until an administrator opens it, in the add-on and with `WEB_ADMIN`; otherwise open while no fabric is paired; `WINDOW_WHILE_UNPAIRED` off | random passcode per installation, kept in `passcode.json`; trivial codes refused | `Config.WindowOnDemand`; `ConfiguredPasscode` in `internal/nodes/`; `logPairing` |
| Commands and writes of a controller | on for each exposed entity | go-hamapping's mapping, a fixed service table, one target entity per call, a check that the entity is still the one meant, a maximum age, at most 16 waiting for each entity | `onCommand`, `commandLoop` in `internal/bridge/command.go`; `Service` in `internal/adapt/command.go` |
| Camera sessions and stills | off (`CAMERA`) | bounds on sessions, candidates and still size; signalling only, no media through the daemon | `internal/camera/camera.go`, `internal/bridge/camera.go`, `internal/ha/camera.go` |
| Messages from Home Assistant | on | 64 MiB a message, 256 KiB a state, 16 MiB of waiting changes for a node, decoding entry by entry, names cleaned of control characters | `internal/ha/`, `internal/text/`, `internal/adapt/adapt.go` |
| Exposure rule | on, `EXPOSE_ASSIST=true` | fixed order: disabled, hidden, web UI choice, exclude, include, Assist; the Assist list is read again every 15 s | `Rule.Decide` in `internal/expose/`; `internal/plan/` |
| Selection and names from the web UI | administrator | a choice belongs to the registry entry, or to the entity id without one; name bounded and without control characters | `internal/exposure/`, `Store.Set` in `internal/selection/` |
| Create, rename, delete, erase a node | administrator; `NODE_LIMIT` 8, at most 32 | checked label, generated key, port and passcode | `cmd/ha2fabric/nodes.go`, `internal/nodes/` |
| Hot backup socket | off; in the add-on `/run/ha2fabric/backup.sock` | Unix socket with mode 0600 in a directory of its own, no other authentication; writes and removes snapshots at fixed places | `listenBackup`, `hotBackup` in `cmd/ha2fabric/backup.go` |
| Data files at start | on | selection, node list, passcode and store snapshots; an unreadable selection or node list is moved aside; wider modes are set to 0600; a snapshot stays beside a damaged store | `internal/selection/`, `internal/nodes/`, `internal/datadir/`, `cmd/ha2fabric/stores.go` |
| Environment, flags, add-on options | operator | validated together; the token only from the environment | `Load` in `internal/config/config.go`, `addon/config.yaml` |
| Diagnostic report | administrator | no service data; the public variant hashes identifiers | `internal/bridge/diagnostics.go` |

What a controller can trigger is the service table in
`internal/adapt/command.go`: light, switch, fan, cover, lock and unlock,
climate, water heater, vacuum, valve, media player, select, button, script,
scene and automation. There is no service for alarm panels or sirens
([`docs/roadmap.md`](../../docs/roadmap.md), "Not planned"). This repository
has no configuration import or export; the add-on's data moves only through the
backup.

## Outbound connections

| To | Trust, or worth checking | Code |
| --- | --- | --- |
| Home Assistant WebSocket (`HA_URL`) | operator's; `wss://` checked against the system's roots with no option to skip; no redirect followed; proxy from the environment honoured | `internal/ha/client.go` |
| Home Assistant through the Supervisor | add-on only; over `SUPERVISOR_SOCKET` where it exists, otherwise with the token | `internal/ha/client.go`, `cmd/ha2fabric/supervisor.go` |
| Home Assistant camera proxy | only with `CAMERA`; carries the token; entity id in the path; no redirect | `internal/ha/camera.go` |
| Supervisor `/info`, `/addons/self/info` | add-on only; no redirect, no proxy, time and size bounded; the answers decide the administrator gate and the listen address | `supervisorClient`, `supervisorGet` in `cmd/ha2fabric/supervisor.go` |
| Matter controllers | go-fabric's | through `internal/bridge/` |

Values that must not leave: the token in a log line, an error or a URL; a
passcode outside the pairing page and the log of an unpaired node.

## Expected from libraries

The version is the one in `go.mod`. Each row is a property this repository
relies on without checking it itself.

| Module | Expectation |
| --- | --- |
| go-fabric | Access control, privilege and constraints are checked before a cluster handler or port runs |
| go-fabric | With the window on demand, a node without a fabric takes no commissioning until a window is opened |
| go-fabric | Removing a fabric and a factory reset end its sessions and remove its keys |
| go-fabric | A store snapshot is consistent and readable by the owner only |
| go-fabric | Its camera kit holds the session bounds before it calls the port |
| go-fabric | The public variant of a report hashes every identifier it is told of |
| go-fabric-ui | Every route its contract marks `x-admin` asks `Options.Admin` or the token before it acts |
| go-fabric-ui | Host is checked on every route, Origin on every administrator's request |
| go-fabric-ui | Request bodies and the number of event streams are bounded |
| go-fabric-ui | Names from Home Assistant and from controllers are shown as text, never as markup |
| go-fabric-ui | Passcodes and pairing codes are given to administrators only |
| go-hamapping | A command reaches the host once, for the entity its endpoint belongs to |
| go-hamapping | A value outside the attribute's constraint does not reach the host |
| go-hamapping | No entity description or state stops the process |
| go-hamapping | A closed plan refuses commands |
| coder/websocket | The read limit holds before a whole message is in memory |

## Checks that already run

| Check | Covers | Does not cover |
| --- | --- | --- |
| `gosec` through golangci-lint | `cmd/`, `internal/`, `script/` | tests; rule G104 |
| CodeQL | Go and workflows, also weekly | shell, Dockerfiles |
| actionlint and zizmor | the workflows | the shared workflows of the organisation |
| `govulncheck`, `go-licenses`, `gitleaks` | known vulnerabilities in modules, licences, secrets in the history; on push and pull request | operating system packages of the images |
| Fuzzing, a short run in CI | Home Assistant messages, configuration, selection and node files, camera candidates and stills, services, planning, text | HTTP routes, the backup socket |
| Race tests on three systems, coverage floors | the whole module | |
| `TestAdminTable`, `TestRights`, `TestIngressAdmin` | who may use which web route; the administrator routes are read from go-fabric-ui's contract | a real Supervisor |
| `internal/arch` | imports, packages without input or output, where the environment is read, the list of fuzz targets | |

AppArmor enforcement is not testable in CI; `addon/apparmor.txt` says so, and where a denial shows. Both the
profile and a control with a rule left out were run on Home Assistant OS 19.0.rc1, Supervisor 2026.12.5, amd64.

## Accepted by decision

Not findings. An audit may question a decision, and then says so.

| Decision | Where recorded |
| --- | --- |
| "Expose to Assist" is the default rule; hidden and disabled entities stay out | [`CONCEPT.md`](../../CONCEPT.md), "Decided (2026-10-25)"; [`docs/by_design.md`](../../docs/by_design.md), "Exposure model", "Hidden entities" |
| The daemon acts as a Home Assistant administrator; `ws://` is accepted with a warning; a proxy from the environment is honoured | `docs/operations.md`, "The token" |
| Ingress identity rests on the proxy's address, which a co-installed add-on can claim | `docs/operations.md`, "The web UI"; [`addon/DOCS.md`](../../addon/DOCS.md), "Access" |
| The web UI is plain HTTP; with `WEB_ADMIN` whoever reaches the port administers; `WEB_ALLOW` is a filter, not a login | `docs/operations.md`, "The web UI" |
| When the add-on's address cannot be read, the web UI listens on every interface and the client filter remains | `docs/operations.md`, "Ports and addresses" |
| `/healthz` answers through a proxy on the same host that rewrites the Host | `docs/operations.md`, "Health" |
| Host networking | `docs/operations.md`, "Ports and addresses" |
| The add-on's daemon runs as root in its container, confined by its AppArmor profile | `addon/DOCS.md`, "Access" |
| The store holds private keys unencrypted | `docs/operations.md`, "Files" |
| Web UI choices that are lost without a good copy fall back to the configured rule, with a warning | `docs/operations.md`, "Files" |
| A label that does not exist matches nothing, also as an exclusion, with a warning | `docs/by_design.md`, "Unresolved label names" |
| A snapshot without its store is adopted at the next start | `docs/operations.md`, "Hot backup" |
| Without a page that can open a window, an unpaired node keeps its own window open and logs its codes | `docs/operations.md`, "Pairing" |
| The public test passcode is honoured with a warning; test vendor id and test attestation | `addon/DOCS.md`; `docs/operations.md`, "Pairing" |
| No lock code is passed on; Home Assistant uses its stored default code | `docs/operations.md`, "Locks with a code" |
| Scripts, scenes and automations are plugs that a controller starts; Off is answered with success | `docs/operations.md`, "Scripts, scenes and automations" |
| An unknown state keeps the last value, except for binary sensors | `docs/by_design.md`, "Unknown state" |
| A controller cannot mute a camera's microphone; the write is refused | `docs/by_design.md` |
| Cameras are opt-in and signalling only | `docs/by_design.md`, "Cameras behind an option", "Signalling only" |
| Names of one or two characters may stay in a public report's text | `docs/operations.md`, "Diagnostic reports" |
| Patch updates of modules outside the family merge by themselves once the required checks pass | `.github/dependabot.yml` |

## Slices

Topics are the catalogue's: A authentication, B authorization, C sessions and
browsers, D network position, E parsers, F injection, G files, H outbound,
I secrets, J concurrency, K supply chain, L MQTT (not used here), M Matter.

| # | Slice | Files | Topics | Last audit |
| --- | --- | --- | --- | --- |
| 1 | Web access, ingress and configuration | `internal/web/`, `internal/config/`, `main.go`, `supervisor.go`, `health.go` and `warnings.go` in `cmd/ha2fabric/` | A, B, C, D, H, I | 2026-12-31, `ede4a2b` |
| 2 | Home Assistant connection and token | `internal/ha/` without `hatest/`, `camera.go` and `subscription.go` | E, H, I, J | 2026-12-31, `ede4a2b` |
| 3 | Controller commands | `internal/adapt/command.go`, `internal/bridge/command.go`, `internal/bridge/drops.go` | B, F, J | 2026-12-31, `ede4a2b` |
| 4 | What is exposed | `internal/expose/`, `internal/plan/`, `internal/selection/`, `internal/exposure/`, `internal/adapt/` without `command.go`, `internal/text/` | B, E, F, G | 2026-12-31, `ede4a2b` |
| 5 | Nodes, pairing, files and backup | `internal/nodes/`, `nodes.go`, `backup.go` and `syncdir_*.go` in `cmd/ha2fabric/` | A, G, I, J, M | 2026-12-31, `ede4a2b` |
| 6 | Reconciler and reports | `internal/bridge/bridge.go`, `internal/bridge/diagnostics.go` | E, I, J, M | 2026-12-31, `ede4a2b` |
| 7 | Cameras | `internal/camera/`, `internal/bridge/camera.go`, `internal/ha/camera.go`, `internal/ha/subscription.go` | B, E, H, I, J | 2026-12-31, `ede4a2b` |
| 8 | Delivery | `.github/`, `Dockerfile`, `addon/`, `script/`, `Makefile`, `repository.yaml`, `internal/version/` | D, I, K | 2026-12-31, `ede4a2b` |

`internal/ha/hatest/` is test support; slice 2 checks only that nothing shipped
imports it. Matter itself, the web UI's handlers and the mapping are audited in
go-fabric, go-fabric-ui and go-hamapping; here only how they are used.
