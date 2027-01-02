# Resilience audit profile

What a resilience audit of this repository starts from: what a user would lose,
where it is kept, what the documentation promises, and how the code is cut into
slices. It is the input of the owner's `resilience-audit` method, which several
repositories share and which is kept outside this one.

This page describes structure, promises and decisions. It never names an open
finding. "Not stated" means that neither the documentation nor the code answers
the question. Attackers are the subject of the
[security profile](../security/audit-profile.md). Read at `acfa5fa` (v0.22.0),
with go-fabric v0.52.0.

go-ha2fabric is one daemon: it reads Home Assistant over one WebSocket
connection and serves its entities as bridged devices of one or more Matter
nodes, the configured one and those created in the web UI. It runs as a Home
Assistant add-on, a container or a plain binary. What go-fabric keeps inside a
store, and its sessions and subscriptions, are audited in go-fabric, the mapping
in go-hamapping; here only how they are used.

## What a user would lose

1. **A node's fabrics and endpoint numbers** (`ha2fabric.db`,
   `ha2fabric-<key>.db`). Every ecosystem pairs the bridge again; rooms, names
   and automations there are gone. Wrong endpoint numbers show one device as
   another.
2. **The devices as the ecosystems know them**, although the store is intact: a
   node that reports too few devices can cost rooms and groups there.
3. **`nodes.json`**: without it the nodes created in the web UI do not start;
   their stores stay.
4. **The web UI's choices and names** (`selection.json`): entities turned off
   there are exposed again where the configured rule exposes them; a node of the
   web UI exposes nothing.
5. **The passcode of an unpaired node** (`passcode.json`): a new one is drawn.

## State

All in the directory of `STORE_PATH` (add-on and container: `/data`; plain
binary: the working directory) unless the row says otherwise.

| State | Where it is kept | Written when | Can it be recreated | Version mark | Code |
|---|---|---|---|---|---|
| Configured node: fabrics, keys, access control, subscriptions, endpoint numbers, attribute values | `ha2fabric.db`, or the name in `STORE_PATH` | by go-fabric, on each change | no | go-fabric's store schema, 13 | `Config.Node` in `internal/config/node.go`, `served.prepare` in `cmd/ha2fabric/nodes.go` |
| Nodes of the web UI: the same | `ha2fabric-<key>.db` each | the same | no | the same | `fleet.start` in `cmd/ha2fabric/nodes.go` |
| Node registry: key, label, address, discriminator, passcode | `nodes.json` | create, rename, delete; temporary file, sync, rename, directory sync | by hand only | none | `internal/nodes/nodes.go` |
| Passcode of the configured node, when drawn | `passcode.json` | first start without `PASSCODE`; the same way | a new one is drawn; the fabrics do not need it | none | `ConfiguredPasscode` in `internal/nodes/passcode.go` |
| Web UI choices and names of one node | `selection.json`, `selection-<key>.json`; the file before the last write as `.bak` | on a change, and when an entity id moved; the same way | by the user | `version` 2; 1 is taken over, a later one read leniently | `internal/selection/` |
| Backup snapshots | `<store>.snapshot` | before a hot backup; with `SNAPSHOT_ON_STOP` at an orderly stop | from the live store | the store's | `cmd/ha2fabric/backup.go`, `stores.go` |
| Files moved aside | `<file>.corrupt-<unix seconds>` | at a start that could not read the file | does not apply | none | `internal/nodes/`, `internal/selection/` |
| Instance locks | `<store>.lock`, `<store>.pid` | start | yes | none | go-fabric |
| Bridged devices, their values, the last snapshot of Home Assistant | memory | each connection and each event | yes, from Home Assistant | none | `internal/bridge/bridge.go` |
| Ids that the configured labels resolved to, waiting commands, camera sessions, log ring, counters | memory | while running | no; they end with the process | none | `internal/bridge/`, `internal/camera/`, `internal/web/operation.go` |
| Configuration | flags and environment; add-on: `/data/options.json`, written by the Supervisor | by the user | by the user | none | `Load` in `internal/config/config.go`, `script/run.sh`, `addon/config.yaml` |

An endpoint's stable key is the registry id of the entity
(`MapOptions` in `internal/plan/plan.go`), or its entity id without one.

## Supported upgrades

Releases exist from v0.1.0 (2026-10-25) to v0.22.0 (2027-01-01).

| From | To | Way back | Where it is promised |
|---|---|---|---|
| 0.1.0 | 0.2.0: every endpoint gets a new number once | not stated | `changelog.md` |
| before 0.7.0 | 0.7.0 or later: store schema 7 to 12. The add-on's repository and images moved; an installation from the old address updates in place, one installed anew from the new address starts empty | only the backup made before | `docs/operations.md`, Hot backup; `addon/DOCS.md`; `changelog.md` |
| before 0.13.0 | the add-on's backup changes from cold (live stores) to hot (snapshots) | a restore of an older backup: not stated | `changelog.md` |
| before 0.17.0 | 0.17.0 or later: store schema 13 | only the backup made before; an older version refuses the store | `docs/operations.md`, Hot backup; `changelog.md` |
| before 0.22.0 | `selection.json` version 1 to 2, at the first sync | an older version reads the file by the last seen entity ids | `docs/operations.md`, Files |
| any other pair, versions skipped | not stated | not stated | |

The daemon makes no copy of its own before a store is upgraded; the
documentation asks the user for a backup. Home Assistant versions: facts are
read at 2026.12.2 (`CLAUDE.md`); an oldest supported version is not stated. The
add-on's web UI needs Supervisor 2026.10.4 for its administrator
(`supervisorGate`).

## Decided by the owner

Decided on 2027-01-01 and 2027-01-02. Where a table on this page says something else on one of
these points, it describes the state before the decision, and this section
counts.

- **Backup:** it holds the live stores too, and a marker tells a restore from an
  ordinary start, as in go-fabric-server.
- **Home Assistant connected but still starting:** the daemon waits for its state
  `RUNNING`; the devices stay and are unreachable meanwhile.
- **A port that is taken,** the web UI's or a node's: the daemon goes on and tries
  again with a growing pause, with a warning in the log and on the status page.
- **`nodes.json`** gets a last-good copy, as `selection.json` has one, and a
  warning.
- **Upgrade:** from every release since v0.1.0. Versions may be skipped.
- **Power cut, hard end, full disk:** what was confirmed stays, files stay
  readable, and the service goes on without a person or a restart.
- **A missing or emptied store beside other files of an installation:** the daemon
  goes on with a new identity, warns in the log and on the status page, and has a
  setting that makes an existing store mandatory.

## Dependencies

| Needs | If it is gone at start | If it goes while running | Code |
|---|---|---|---|
| Home Assistant | every node is built and stays pending, offline, without a limit; the web UI says why | every device unreachable, commands refused; connected again after 1 s, doubling to 1 min; then everything is read again | `Client.Run` in `internal/ha/client.go`, `served.install`, `Bridge.Disconnected` |
| Home Assistant, connected but with an unusable list | the node stays pending; read again after 5 s, doubling to 5 min | the last devices stay; the same retry | `Bridge.sync` |
| Home Assistant still starting | in the add-on the Supervisor's proxy refuses the connection until it runs; otherwise not stated | the same | not in this repository |
| An accepted token | retried after 5 min, doubling to 1 h; warning on the status page | the same | `Client.Run`, `TokenRefused` |
| Data directory and the configured node's store | a missing directory, a refused or damaged store ends the start | go-fabric | `Load`, `serve` |
| A store of a web UI node | logged, the node is listed as not enabled | go-fabric | `newFleet` |
| Readable `selection.json` | a damaged or missing one is replaced by its `.bak`, else empty with a warning; one that cannot be read ends the start | a refused change is an error and memory stays as the file | `selection.Open`, `Store.Set` |
| Readable `nodes.json` | a damaged one is moved aside and the web UI's nodes do not start; a missing one counts as none | a refused change is an error and memory stays as the file | `nodes.Open`, `Registry.write` |
| Readable, writable `passcode.json` | a passcode for this start only, with a warning | read at start only | `ConfiguredPasscode` |
| Free UDP port of the configured node | the daemon ends with exit 1 once its device list was applied | go-fabric | `served.startFailed`, `run` |
| Free UDP port of a web UI node | logged, listed as not enabled until the daemon restarts | go-fabric | `served.startFailed` |
| Free address of the web UI | the daemon ends with exit 1 | a listener that fails ends the daemon in order, exit 1 | `run` in `cmd/ha2fabric/main.go`, `Server.Run` |
| Backup socket | logged; the daemon runs, and the add-on's part of a backup fails | the same | `listenBackup` |
| Supervisor: the add-on's address | three tries, one second apart; then the web UI listens on every interface | read at start only | `addonWebListen` |
| Supervisor: its version | the web UI has no administrator; read again every 30 s | what was read stays | `supervisorGate.run` |
| Interfaces of `MDNS_INTERFACES` | a finding in the log | go-fabric | `logMDNSInterfaces` |
| Who starts it again | add-on: the Supervisor's watchdog, only when the user turned it on; container: the user's policy, none in the documented command; plain binary: not stated | the same | `addon/config.yaml`, `README.md` |

`/healthz` answers 503 while Home Assistant is not connected, `/livez` only says
that the web server serves. The container's `HEALTHCHECK` asks the first, the
add-on's watchdog the second. Neither reports a node that failed.

## Promises

| Event | What the documentation promises | Where |
|---|---|---|
| Restart | the controllers stay paired and the endpoint numbers stay; a node starts only after its first device list, so no controller is told that the bridge is empty | `docs/operations.md`, Files |
| Home Assistant away | the daemon keeps running; after the reconnect everything is read again | `docs/operations.md`, What the daemon reads and writes |
| Command while Home Assistant is away or slow | not carried out late: 10 s for what opens, moves or triggers, 30 s for the rest; locking, closing a valve and stopping a cover have no limit | `docs/operations.md`, Commands |
| Entity renamed, disabled, hidden or left out and back | the same endpoint number | `docs/operations.md`, The web UI |
| Entity deleted in Home Assistant | its number is given up; created again it is a new device | `docs/by_design.md`, Removal grace |
| Stop | 25 s for the nodes; the add-on allows 30 s; Docker needs `--stop-timeout 30` | `docs/operations.md`, Erase and factory reset |
| Crash during a write of a JSON file | the former file or the new one; temporary files are removed | `docs/operations.md`, Files |
| Hot backup | one consistent copy of each store, all or none; a failed copy fails the add-on's part | `docs/operations.md`, Hot backup |
| Backup of a stopped add-on | holds the copies written at the stop; after a hard end there are none | `docs/operations.md`, Hot backup; the first half in `addon/DOCS.md` |
| Restore | starts from the copies with the same fabrics and endpoint numbers; a controller removed later has its access again | `addon/DOCS.md`; `docs/operations.md`, Hot backup |
| Damaged store beside its snapshot | the snapshot stays, the log names it, a person puts it in place | `docs/operations.md`, A damaged store |
| Erase cut short | repeat it after the next start | `docs/operations.md`, Erase and factory reset |
| Node deletion cut short | the node is still listed, and the deletion can be repeated | `docs/operations.md`, Hot backup |
| A store that lost its fabrics | shown in the log as `ha2fabric.fabrics count=0` with the way back | `docs/operations.md`, Hot backup |
| Power cut or `SIGKILL` and the stores | not stated | |
| Full or read-only disk | not stated | |
| A missing or emptied store beside other files of an installation | not stated | |

## Growth

| What grows with time or use | Limit | Code |
|---|---|---|
| Work waiting for one node | 1024 items and 16 MiB of states; beyond, one full read instead | `Bridge.enqueue`, `maxHeld` |
| Commands waiting for one entity | 16, the oldest goes | `maxWaiting` in `internal/bridge/command.go` |
| One message of Home Assistant, one state | 64 MiB; 256 KiB | `DefaultReadLimit`, `MaxStateBytes` in `internal/ha/` |
| Bridged devices of one node | not stated | `internal/plan/plan.go` |
| Endpoint numbers of devices no longer served | kept; freed only when Home Assistant reports the deletion while connected | `Bridge.noteRemoved`, go-fabric |
| Nodes beside the configured one | 8, at most 32 (`NODE_LIMIT`) | `fleet.Create` |
| Web connections | 256 in all, 128 from one address; 16 and 4 for clients not admitted | `internal/web/web.go`, `connlimit.go` |
| Sessions of one camera, candidates of a session | 8, 4 for one fabric; 256 | `internal/camera/camera.go` |
| Commands kept for diagnostic reports | 8 for each entity | `internal/bridge/diagnostics.go` |
| Log | a ring in memory; no log file | go-fabric `logring` |
| Files moved aside (`.corrupt-…`), stores no node names | never removed | `internal/nodes/`, `internal/selection/` |
| Size of the stores | not stated | go-fabric |

## Checks that already run

| Check | Covers | Does not cover |
|---|---|---|
| `TestHotBackup`, `TestHotBackupRefusals`, `TestBackupHookAnswers`, `TestAddonHotBackup` | snapshots while running and at an orderly stop, adoption, the endpoint numbers after it, the add-on's manifest | fabrics after a restore; a copy made by the manifest's exclude list |
| `TestDamagedStoreKeepsItsSnapshot`, `TestDamagedStoreWithoutASnapshot`, `TestStopCopiesEveryStore`, `TestStopLeavesOutABusyStore` | a store that is no database, a failed start, a busy or linked store | a killed process; an emptied store or snapshot |
| `TestWriteFile…`, `TestTemporaryFiles…`, `TestWriteFails`, `TestReadOnlyDirectory`, `TestDirectoryThatDoesNotSync` | refused and interrupted writes of the JSON files | a full disk |
| `TestCorruptFallsBackToLastGood`, `TestTakeover…`, `TestOtherVersionReadLeniently`, `TestCorruptFile` | damaged, older and newer `selection.json`; damaged `nodes.json` | a missing `nodes.json` |
| `TestNoStartBeforeTheFirstBatch`, `TestStartFailsAfterPending`, `TestStopWhilePending`, `TestRestartPrimesPartsListWithTheBridgedEndpoints` | the start order, a start that fails | Home Assistant connected while it still starts |
| `TestStopWithinBudget`, `TestCloseBoundedByBridge`, `TestAddonStopTimeout`, `TestAddonStopSignal` | the bounds of a stop | the time the snapshots take after it |
| `TestClientReconnects`, `TestClientBackoff…`, `TestClientAuthRefused…`, `TestShortOutageLeavesNothingStale`, `TestOutageReplaysNoPress`, `TestLateCommandIsNotSent` | outages of Home Assistant, late commands | days of outage |
| `TestQueueFull…`, `TestQueuedStatesAreBounded`, `TestManyLargeStatesLeaveTheOrdinary`, `TestConnectionLimit` | bursts and large states | days of running; goroutines, heap, file handles |
| `ci.yml`: race tests on Linux, macOS and Windows, coverage floors, image builds | the above | the add-on image's start and stop, a Supervisor |

No test was found that opens a store written by an earlier release, and none
that ends the process with `SIGKILL`. No workflow runs a soak.

## Accepted by decision

| Limit | Where it is recorded |
|---|---|
| no downgrade of a store: it upgrades one way | `docs/operations.md`, Hot backup |
| a node does not start before its first device list, however long Home Assistant is away | `docs/by_design.md`, Start before Home Assistant answers |
| an endpoint is removed at the next sync without a grace time; its number is kept | `docs/by_design.md`, Removal grace |
| an entity deleted while the daemon was away keeps its number | `docs/operations.md`, The web UI |
| every sync reads everything; no incremental mirror | `CLAUDE.md`, Architecture |
| the daemon does not go back to a snapshot by itself when a store is damaged | `docs/operations.md`, A damaged store |
| choices lost without a good copy fall back to the configured rule, with a warning | `docs/operations.md`, Files |
| a configured node that does not start ends the daemon; a node of the web UI does not | `docs/operations.md`, The start order |
| the watchdog asks for life, not for Home Assistant's connection | `docs/operations.md`, Health |
| a second signal ends the process at once | `docs/operations.md`, Erase and factory reset |

## Slices

Topics are the letters of the method's catalogue.

| # | Slice (event, process) | Files | Topics | Last audit |
|---|---|---|---|---|
| 1 | Upgrade of an installation from any release, the daemon | `internal/config/`, `internal/nodes/`, `internal/selection/`, `internal/surface/`, `internal/version/`, `MapOptions` in `internal/plan/plan.go`, `script/run.sh`, `changelog.md`, go-fabric's `store` | A, K | |
| 2 | Backup and restore: running, stopped, after a failed start and after a hard end | `cmd/ha2fabric/{backup,stores}.go`, `addon/config.yaml`, `addon/DOCS.md`, `script/run.sh` | B, C, K | |
| 3 | Killed process, full or read-only disk, damaged, missing or emptied files | `internal/datadir/`, `internal/nodes/`, `internal/selection/`, `cmd/ha2fabric/{main,stores}.go` | C, I | |
| 4 | Start that fails and stop that takes long, the daemon | `cmd/ha2fabric/{main,nodes,warnings,health}.go`, `internal/web/` | D, G, I | |
| 5 | Delivery: update, watchdog, Supervisor late or gone, add-on and container | `cmd/ha2fabric/supervisor.go`, `script/run.sh`, `addon/`, `Dockerfile` | J, D, E | |
| 6 | Home Assistant lost, restarted, still starting, back with other entities | `internal/ha/` without `camera.go` and `hatest/`, `internal/bridge/bridge.go`, `internal/plan/`, `internal/expose/`, `internal/adapt/adapt.go`, `internal/text/` | E, G, K | |
| 7 | Node created, erased, renamed or deleted, and cut short | `cmd/ha2fabric/nodes.go`, `internal/nodes/`, `internal/exposure/` | C, D, G, K | |
| 8 | Commands during an outage, a slow or silent service | `internal/bridge/{command,drops}.go`, `internal/adapt/command.go` | E, G | |
| 9 | Months of running and ten times the entities | `internal/bridge/`, `internal/ha/{fanout,snapshot,states,frame}.go`, `internal/plan/`, `internal/web/` | F, G, H | |
| 10 | Camera sessions after a lost controller, camera or Home Assistant | `internal/camera/`, `internal/bridge/camera.go`, `internal/ha/{camera,subscription}.go` | E, F, G | |
