# Brief — wave 101: asynchronous launch, a node stays offline until its first Home Assistant list; release 0.13.0 (2026-12-12)

Base `main` = `90d1444` (0.12.0: go-fabric v0.37.0, go-fabric-ui v0.21.0,
go-hamapping v0.13.1). One implementer (Opus), one branch, **one pull
request**. No push, no pull request, no tag, no issue: the owner's session
does those. Sections are commits, in this order. What is marked
**unverified** is not written into the repo as fact. Decisions D-1 to D-7
are **open** (at the end, recommendation first); sections 1–6 are written
for the recommended options. The wave does not start before D-1 and D-2
are settled and the prerequisite P1 is released.

## Why (#101)

0.12.0 applies the first batch before `node.Start`, but bounds the wait:
when `first` ends, `launch` starts the node empty and logs
`ha2fabric.start_unsynced` (`cmd/ha2fabric/nodes.go:206-223`). That start
is #99 again for the run (`docs/operations.md:64-68`). A node that stays
offline loses nothing a controller holds; an online, empty one does.
The reporter of #99 confirmed 0.12.0 for the ordinary restart (comment on
#99, 2026-12-11 11:41, **not read for this brief**; from the coordinator).

Two open points of `docs/reports/W99.md` close with this wave:

- "Questions": the web UI comes up after the nodes, so it is unreachable
  for up to the bound. Here it comes up before any wait.
- "Review", not verified: a worker `Batch` concurrent with `Start` after an
  expired bound. The expired bound is gone. **But the same overlap exists on
  0.12.0's ordinary path** and this brief does not let it pass as removed:
  `Synced()` closes inside the first sync (`internal/bridge/bridge.go:907-911`),
  the worker then takes the next work (`:323-327`), and `launch` calls
  `startNode` on another goroutine (`nodes.go:224`). A registry event in
  that window is a second `Batch` beside `Start`. Section 1 removes it by
  construction (D-1).

## Scope

The configured node, registry nodes at the daemon's start, `Create`, the
erase come-back: one path. Removed: `startWait`, `first`,
`ha2fabric.start_unsynced`, the warning `start_unsynced`.

## Out of scope

Persisting the last snapshot to serve a tree without Home Assistant; the
hot backup (go-fabric#763); go-fabric-server #132; the add-on watchdog
(#72); any change in go-fabric or go-fabric-ui from this session (P1, P2
are their own issues).

## Fact lines (read 2026-12-11 for this brief)

go-fabric v0.37.0 (`/Volumes/DevCache/go-mod/thingfabric.dev/go-fabric@v0.37.0`):

- G1 A batch before `Start` only changes the set: `node/aggregator.go:659-660`
  (type doc `:79-81`). `Batch` reads `started` under the aggregator's mutex
  (`:749-750`) and with `!started` does not reassemble (`:764-765`).
- G2 `Start`: lifecycle slot (`node/node.go:1455-1458`, `:1676-1686`);
  `startLocked` starts the bridge at `:1520` and only then `setStarted`
  (`:1535-1537`; `node/aggregator.go:1717-1721`). So a `Batch` that commits
  between `:1520` and `:1536` changes the set and does not reassemble
  (G1). **Unverified:** where inside `n.br.Start` the set is snapshotted,
  and so whether such a change is served before the next changing batch.
  Decision 225 (`node/lifecycle.go:47-52`) is about a part moving, not
  about a batch.
- G3 `Node.Stop` is "idempotent … and safe without Start" (`node/node.go:1650-1651`),
  and waits for a `Start` in progress through the same slot
  (`:1676-1686`). `Start` after a `Stop` is `ErrStopped` (`:1459-1461`).
- G4 What an unstarted node answers: `LocalAddr` empty (`node/node.go:1901-1903`),
  `Health` false before the first verdict (`node/health.go:107-118`),
  `Topology`/`Endpoints` empty (`node/lifecycle.go:252`, `node/endpoints.go:60`),
  `OpenOwnWindow` and `ReadCluster` `ErrNotStarted` (`node/commissioning.go:746-747`,
  `node/served.go:100-101`), `FabricInfos` reads the store (`node/node.go:1979-1988`),
  `SetupPayload` is the configuration's codes (`node/inspect.go:51-53`).
  **Unverified** before `Start`: `Window`, `Surface`, `SessionDiagnostics`,
  `MDNSServices`, `DiagnoseMDNS`, `Observe`, `FactoryReset`.

go-fabric-ui v0.21.0 (`/Volumes/DevCache/go-mod/thingfabric.dev/go-fabric-ui@v0.21.0`),
the newest tag (`go list -m -versions`, 2026-12-11):

- U1 `NodeSwitch` cannot be empty: `NewNodeSwitch` and `Set` panic on nil
  (`fabricui/nodeswitch.go:60-63`, `:72-75`); every method calls through
  `Current()` (`:94`, `:100-206`). Its contract: `Set` "after the new node
  started", "with a live node only" (`:20-23`). The reason given: "the
  handlers decide 'no node' once, when they are built" (`:56-59`).
- U2 The default node cannot be absent beside a registry: "Options.Registry
  needs Options.Node" (`fabricui/handler.go:235-236`).
- U3 A registry entry can be without a node: `NodeEntry.Source` nil "lists
  it as not enabled, and its routes answer as the family's routes without
  a node" (`fabricui/options.go:111-113`); `GET /nodes` then says
  `enabled: false` (`fabricui/handler.go:733`), the node routes 503
  "Node not available" (`handler.go:925-927`), status 200 with `enabled`
  false and the host's warnings (`fabricui/handlers_node.go:159-162`,
  `:178-183`, `:215-218`). A `Source` that changes gets a new handler
  (`fabricui/registry.go:132-134`).
- U4 There is **no pending surface**: `statusResponse` (`handlers_node.go:31-60`
  read) and `deviceNodeSummary` (`handler.go:713-723`) carry `enabled`,
  nothing between off and on; the host's only channel is `Warning`
  (`options.go:411-419`), host-wide on every status page
  (`cmd/ha2fabric/main.go:259-267`).
- U5 `Set` ends the node streams, and the page reads the node again on the
  reconnection (`nodeswitch.go:26-31`).

This repository at `90d1444`:

- H1 Today's order: `client.Run` (`cmd/ha2fabric/main.go:167`), `first`
  (`:168`), `serve` of the configured node blocking (`:170`), exit 1 on its
  error (`:182-183`), `newFleet` blocking per node (`:185`;
  `nodes.go:660-669`), only then `web.New` with `Node: def.sw` (`main.go:198-199`).
  `def.sw` is made in `install`, after `Start` (`nodes.go:237-247`).
- H2 `launch` (`nodes.go:169-229`): `newNode`, `bridge.New`, worker,
  `fan.Add` (`:193`), wait (`:206-212`), `startNode` (`:224`). Its callers:
  `start` (`:143-150`), the erase come-back on `ectx` (`:463`). `Create`
  waits `createWait` (`:761-763`) and removes the files when the start
  fails (`:764-767`).
- H3 `/healthz` is 200 while `client.Connected` (`main.go:198`,
  `internal/web/web.go:127-146`); `--health` prints "not reachable" when
  the web UI does not answer (`cmd/ha2fabric/health.go:59-62`). The plain
  image: start period 30 s, 3 retries of 30 s (`Dockerfile:57`).
- H4 `close` holds `s.mu` while it joins the worker (`nodes.go:562-592`,
  `stopRun` at `:585`); `erase` joins outside it (`:422-426`).
- H5 The bridge: "The node may be started or not" (`internal/bridge/bridge.go:273-274`);
  the worker is one goroutine taking `work` in turn (`:308-334`);
  `Connected` enqueues the sync (`:364-369`); a sync that fails while
  connected retries (`:673-675`); disconnected it returns
  `errNotConnected` (`:653-657`). `Fanout.Add` hands `Connected` at once
  while the connection is up (`internal/ha/fanout.go:43-55`).
- H6 A registry entry lists `Source` only while `s.running()`
  (`nodes.go:732-734`); exposure, reassemble and events are listed
  either way (`:735-739`).

matter-hub at `664575a` (read through the GitHub API at that ref):

- M1 `packages/backend/src/services/bridges/bridge.ts`: `runStart` sets
  `BridgeStatus.Starting` with "The bridge is starting... Please wait."
  (`:279-282`), awaits `refreshDevices()` (`:283`), then
  `await this.server.start()` (`:304`), then `BridgeStatus.Running` (`:306`).
- M2 `bridge-endpoint-manager.ts:775-788`: when `!this.client.haRunning`
  or the registry is empty it warns "HA not running or registry empty,
  deferring reconcile" and returns (`:782-787`), so `runStart` goes on to
  `server.start()`. **Unverified** (as W99's F10): whether `runStart` is
  reached at all while Home Assistant is unreachable, what `root.parts`
  holds then, and where the web UI shows `Starting`.

## 1. The states of a served node, and who drives them (`cmd/ha2fabric/nodes.go`, `internal/bridge`)

| State | Holds | Entered by |
| --- | --- | --- |
| **pending** | node (unstarted), bridge, worker, on the fan-out | `serve`, `Create`, the erase come-back |
| **running** | the same node, started; the switch on it | the bridge's worker, after its first batch (D-1) |
| **failed** | no run; `lost` and its time | a `Start` that returned an error; `newNode` failing in a come-back |
| **erasing** | no run (today's gap, `nodes.go:411-416`) | `erase` |
| **closed** | nothing | `close` |

- `begin` replaces `launch` and `start`: `newNode` → `bridge.New` → worker
  → the run installed as **pending** → `fan.Add`. It returns at once; only
  `newNode`'s error is synchronous (a store that does not open still ends
  the daemon's start, `main.go:182-183`). `first` and `startWait` go.
- **The transition is the worker's** (D-1): new `bridge.Options.Primed
  func(context.Context)`, called once, on the worker, after the first
  sync's batch (after `bridge.go:912`, where `Synced` is closed) and before
  the worker takes further work. `cmd` supplies it: `startNode`, then
  **running** (switch, `live`, the fabrics, pairing and mDNS lines) or
  **failed**. While it runs the worker applies nothing, so no `Batch`
  overlaps `Start` — whatever G2's unverified point turns out to be.
  `internal/bridge` gains no import (`internal/arch`); the reconciler knows
  a callback, not a node's lifecycle.
- `Primed` takes no lock `close` holds across its join (H4): the phase is
  set under a mutex of its own (or `close` joins outside `s.mu`, as `erase`
  does). It starts only when its run is still the current one and its
  context lives; a `Stop` that overtakes it is serialised by go-fabric
  (G3), and `Start` then answers `ErrStopped`, which is a stop, not
  **failed**.
- **Never without Home Assistant** (D-3): no bound, no override. The first
  sync follows the connection (H5); a reconnect while pending needs no code
  — `Connected` enqueues the sync again, a failed read retries.
- **Pending reason**, computed at the read, not stored: the token refused
  (`client.TokenRefused`) / not connected / connected and the first sync
  failing (`bridge.View().SyncFailure`) / connected, reading.
- **`Start` fails after pending** (D-6): the configured node ends the
  daemon with exit 1 through a channel `run` selects on beside `webErr`
  (`main.go:212-221`), after the ordinary stop; a registry node becomes
  **failed**: `ha2fabric.node_start`, not enabled, a warning — as one that
  fails at the start today (`docs/operations.md:766-770`).
- **`Create`** (D-5): allocate, `begin`, record, then wait at most
  `createWait` for **running**. Running: the entry. `Start` failed in that
  time: today's rollback (`nodes.go:764-767`). Still pending: the pending
  entry — never an unsynced start. `f.op` is held as today.
- **Erase** of a running node: as today up to the reset; the come-back is
  `begin` and `erase` returns with the node pending (no wait on `ectx`);
  `lost` only for `newNode`'s error or a later failed `Start`. **Erase of
  a pending node** (D-7): refused with an error that says so; G4 leaves
  `FactoryReset` before `Start` unverified.
- **Stop while pending**: `close` works on a pending run as on a running
  one — the bridge leaves, the worker ends, `stopNode` on the unstarted
  node (G3). No `Start` afterwards. `Delete` of a pending registry node:
  the same, with `leave` skipped or tolerated on an unstarted node (to
  verify at `node/node.go:1947`: `RemoveFabric` before `Start`).
- `Resync` on a pending node is the bridge's (a run exists); `View` too:
  the selection page works while pending.

## 2. `main.go`: the web UI before any wait

- Order: `client.Run` → `serve` (pending) → `newFleet` (every node
  pending, no wait, no per-node deadline) → gate → `web.New` → the select.
  The comment at `main.go:156-162` states it.
- The switch exists before its first started node: with P1 a pending
  switch per `served`, made in `serve`, the same value through pending →
  running → erase → pending (U5 makes the page read again). A registry
  entry lists it as `Source` in every state but **failed**.
- `/healthz` unchanged (D-4): 200 while Home Assistant is connected. The
  probe's "not reachable" during a start no longer happens (H3).

## 3. Logs and warnings (D-2, D-4)

- Retired: `ha2fabric.start_unsynced`, `warningStartUnsynced`,
  `served.unsyncedAt`/`waited`, `nodeRun.unsyncedAt`/`waited`.
- New: `ha2fabric.node_pending` (info, once per run, `reason`);
  the same at warn, once, when a run is still pending after
  `pendingNotice` (2 min, a package variable; it changes nothing but the
  log); `ha2fabric.node_started` (info, `waited`).
- Web UI: with P1 the status and `GET /nodes` carry pending and its reason;
  no `node_pending` warning beside it. **Failed** keeps
  `node_erase_failed` for a come-back and gets `node_start_failed` for a
  registry node.

## 4. Tests

- **T1** `TestLaunchAppliesTheFirstBatchBeforeStart`
  (`cmd/ha2fabric/nodes_test.go:625`) stays, on the `startNode` seam; its
  `start_unsynced` check (`:661`) goes. Bite re-measured: `startNode`
  moved before `fan.Add`.
- **T2** `TestRestartPrimesPartsListWithTheBridgedEndpoints`
  (`internal/bridge/bridge_w99_e2e_test.go:48`) stays; `Prepare` mirrors
  the new steps (`Primed` in place of the wait on `Synced`).
- **T3 replaced** — `TestNoStartBeforeTheFirstBatch`
  (`cmd/ha2fabric/start_test.go`, replacing `:33`): `srv.Down()`
  (`internal/ha/hatest/hatest.go:161`), the daemon starts; the status
  answers at once and says pending; the `startNode` seam has **zero**
  calls after several reconnect attempts and after a first connection that
  is cut before its read; `srv.Up()` → exactly one call per node, the set
  non-empty at the call. Cases: configured, registry, `Create` while down
  (answers within `createWait`, pending), the erase come-back. **Bite
  line**, to be measured and quoted in the report: with 0.12.0's wait
  restored (`case <-first.Done()`, `nodes.go:208`) and a short bound, the
  seam records a `Start` while Home Assistant is down and the test fails
  at "Start before the first batch".
- **T4 replaced** — `TestStartWaitIsOneDeadlineForEveryNode` (`:99`) goes
  with the deadline. New `TestWebUIAnswersWhilePending`: status, `GET
  /nodes`, the selection page and `/healthz` (503) with Home Assistant
  down, within a fraction of a second of the start.
- `TestStopDuringTheStartWait` (`:126`) becomes `TestStopWhilePending`:
  exit 0, no `Start`, the node stopped.
- New, `internal/bridge`: `TestPrimedHoldsTheWorker` — `Primed` blocks, a
  registry event arrives, no second batch begins until it returns. Bite:
  `Primed` called on a goroutine of its own.
- New: a `Start` that fails after pending (configured: exit 1; registry:
  `node_start`, not enabled); erase and delete of a pending node; all under
  `-race`.
- `shortStartWait` and its users (`TestStartWarnings`,
  `TestTokenRefusedWarning`, `docs/reports/W99.md:80-81`) lose it.

## 5. Docs, changelog, version

- `docs/operations.md`: Files, "The start order" (`:54-70`, rewritten:
  no bound, pending, the web UI at once); Logs (`:300` row out, the three
  new rows in); The web UI's warning list (`:631`); Health (`:681-684`:
  the probe during a start); Nodes, Restart and Create (`:766-770`); Erase
  and factory reset (`:800` and the come-back). `addon/DOCS.md:102`.
- `docs/by_design.md:236-246`, "Start before Home Assistant answers":
  rewritten from M1/M2 only, the unverified point kept as unverified.
  Fable reads the finished text against M1/M2.
- `changelog.md` `[0.13.0]`: Changed (no bound; the web UI before the
  nodes; `Create` may answer pending), Removed (`ha2fabric.start_unsynced`,
  `start_unsynced`), Changed for the go-fabric-ui bump (P1).
  `addon/CHANGELOG.md`. 0.13.0 in `internal/version`, `addon/config.yaml`;
  CLAUDE.md state line. **0.13.0, not 0.12.1:** documented log and warning
  names go, a status field arrives, a dependency moves.
- `docs/reports/W101.md`, fixed shape; it quotes T3's bite line.

## 6. Guards and acceptance

Guards, background with a summary log: `make ci`, `make race`,
`make cover-check`, `make fuzz-smoke`, `make vuln licenses secrets`,
`make release` (with `version-check`), `make docker addon-image`.

- With Home Assistant down no node is announced and the web UI says so
  (#101's acceptance); T1 and T2 pass; T3 bites as stated.
- `startNode` has one caller, the `Primed` closure; no `startWait`,
  `first`, `start_unsynced` left (`grep`).
- `internal/arch` unchanged and green.
- Every citation resolves at its pin (`script/cite`).

## Architecture check (CLAUDE.md, "The architecture standard")

- **Better than matter-hub?** Yes, on what was read. matter-hub refreshes
  before `server.start()` (M1) but, with Home Assistant not running,
  defers the reconcile and starts all the same (M2): the server goes
  online with whatever it holds. Here "online" implies "the first list is
  applied", without exception. matter-hub has a `Starting` status (M1);
  pending is its counterpart and carries the reason. Unverified parts of
  M2 stay out of the comparison.
- **Better than 0.12.0?** Yes: the one case in which #99 recurs is removed
  instead of bounded and warned about; the web UI and the probe answer
  during the wait; `Batch` beside `Start` is excluded by construction
  rather than left to a go-fabric property nobody read to the end (G2);
  four entry points share one path with no per-caller bound. The price,
  stated: a `Start` error (a taken port) shows only after Home Assistant
  answered, not at the daemon's start (D-6), and the host stays offline
  as long as Home Assistant is — which is the point.
- **The right cut?** go-fabric: nothing new; it already allows a batch
  before `Start` and a `Stop` without one (G1, G3). go-fabric-ui: owns
  what a page shows for a node that exists and is not online yet — a
  third value between "no node" and "node", today missing (U1, U2, U4);
  that is its change (P1), not a host workaround through a warning or an
  unstarted node behind a switch whose contract says "live". This host:
  owns when a node may go online (the composition root's closure) and why
  it is not. The bridge: owns only the moment its worker is quiescent.
  **This is the best architecture I can state**; the cheaper cut (D-2,
  option b) works at v0.21.0 and is the convenience seam.

## Decisions for the owner (open; recommendation first)

- **D-1 Who calls `Start`.** (a) **Recommended:** the worker, through
  `bridge.Options.Primed` — the only place that can guarantee no batch
  beside `Start`. It reopens W99's rejection of a "started callback"; the
  reason then was ownership of the lifecycle, and the closure stays
  `cmd`'s. (b) A goroutine per run waiting on `Synced()`, as 0.12.0: no
  bridge change, but a second sync can overlap `Start`, and whether that
  is safe is G2's unverified point — it needs go-fabric's answer first (P2).
- **D-2 What the web UI shows while pending.** (a) **Recommended:** a
  pending state in go-fabric-ui (P1) first, then this wave; the pages name
  it, the pairing page offers no codes for a node that cannot be paired.
  Nothing presses: #99 is fixed. (b) v0.21.0 as it is: the switch over the
  unstarted node (allowed by `NewNodeSwitch`, outside its documented
  contract, U1), registry nodes with `Source` nil (U3), and a host warning
  `node_pending`. Works today; shows `enabled: true`, not listening, and
  the configured codes for an offline node (G4), and rests on G4's
  unverified methods.
- **D-3 Does a pending node ever start without Home Assistant?** (a)
  **Recommended: never.** A node without its list has nothing to serve
  (W99 F5), and starting it is #99. (b) An operator override (a setting or
  a "start now" action): a documented way to reproduce #99; the real
  answer to "serve without Home Assistant" is a kept snapshot, left out.
- **D-4 Health while pending.** (a) **Recommended:** `/healthz`
  unchanged — Home Assistant connected. Pending without a connection is
  503 as today; pending with one lasts a read, or shows as `sync_failed`.
  A restart on `unhealthy` does not help a pending node. (b) 503 while any
  node is pending: truthful about the bridge, but one registry node's
  failing sync marks the container.
- **D-5 `Create`.** (a) **Recommended:** wait up to `createWait` for
  running, else answer pending: a taken port still fails the request when
  Home Assistant is up. (b) Always answer at once: one shape, but every
  `Start` error becomes asynchronous.
- **D-6 The configured node's `Start` fails after pending.** (a)
  **Recommended:** exit 1, as today, only later. (b) Keep the daemon up
  with the node failed and a warning: the web UI stays, the bridge is dead
  without a crash to notice.
- **D-7 Names and the erase of a pending node.** (a) **Recommended:**
  retire `ha2fabric.start_unsynced` and `start_unsynced` (the state they
  name no longer exists), new names as section 3; an erase of a pending
  node is refused. (b) Keep the old names for "pending": a name that says
  "started" for a node that did not.

## Prerequisites and open questions

- **P1 go-fabric-ui (its own issue and pull request; a release before this
  wave if D-2 is a).** Needed, shape for its session to decide: a
  `NodeSwitch` that may hold no target — today both constructors panic
  (`fabricui/nodeswitch.go:60-63`, `:72-75`) and "no node" is decided when
  the handler is built (`:56-59`); a pending reason and time the host sets
  on it; the node routes answering 503 with a code of its own instead of
  `handler.go:925-927`'s "Options.Node is nil"; `statusResponse` and
  `deviceNodeSummary` (`handlers_node.go:31`, `handler.go:713-723`)
  carrying pending and the reason; the transition reaching an open page
  (U5 covers `Set`; pending → running for a page that had no stream is
  open); the pages; a contract version.
- **P2 go-fabric (an issue, complete as its CLAUDE.md asks):** is a
  `Batch` between the bridge's start and `setStarted` served (G2)? Needed
  only if D-1 is b; worth filing either way, since 0.12.0 runs that
  window.
- Q1 `RemoveFabric` and `FactoryReset` on an unstarted node (delete and
  erase while pending): read at the tag before coding; a refusal is a
  question to go-fabric.
- Q2 Does `hatest` let a connection be cut before its first read (T3's
  second case)? Not read; if not, the case is built with `Down`/`Up`
  timing or `hatest` gets the hook.
- Q3 The plain image's start period (30 s, H3): unchanged, since the web
  UI now answers at once — confirm, or shorten.
- Q4 Re-pin the cookbook citations once a go-fabric tag contains PR #756
  (W99's open question; untouched here).
