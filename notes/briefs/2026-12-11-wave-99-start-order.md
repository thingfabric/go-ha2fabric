# Brief — wave 99: the first batch before `node.Start`; release 0.12.0 (2026-12-11)

Base `main` = `da64bf2` (0.11.1: go-fabric v0.36.0, go-fabric-ui v0.20.0,
go-hamapping v0.12.1). One implementer (Opus), one branch, **one pull
request**. No push, no pull request, no tag, no issue: the owner's session
does those. Sections are commits, in this order. What is marked
**unverified** is not written into the repo as fact.

## Problem (#99, settled)

`node.Start` re-establishes former subscriptions; each priming report reads
the tree present then (go-fabric `docs/guides/embed-in-a-daemon.md:166-188`
at `c07b56ac2`, PR #756). `launch` starts the node, then makes the bridge
(`cmd/ha2fabric/nodes.go:140-172`); the bridge gets `Connected` only in
`install` (`:177-189`), and `client.Run` starts after every node
(`cmd/ha2fabric/main.go:154-167`). So the priming PartsList is empty on
every start.

## Owner decisions (settled; memory `project-issue-99-rollback.md`)

First batch before `node.Start`; bounded wait for Home Assistant;
configured and registry nodes; a restart test; release 0.12.0; lift back to
0.11.0's libraries. D-A, D-B, D-C: decided, at the end.

## Fact lines (read 2026-12-11)

- F1 A batch before `Start` only changes the set: go-fabric
  `node/aggregator.go:659-660`, same lines at v0.36.0 and v0.37.0.
- F2 `bridge.New`: "The node may be started or not" (`internal/bridge/bridge.go:273-274`).
  `Synced()` "is closed after the first sync finished" (`:359-360`); it is
  closed after the batch (`:907-911`), not on a failed read (`:687-701`)
  and not while disconnected (`:653-657`). No caller outside tests today.
- F3 `Fanout.Add` hands `Connected` at once while the connection is up
  (`internal/ha/fanout.go:43-55`); `Bridge.Connected` enqueues the sync
  (`bridge.go:364-369`). `Fanout.Snapshots` is one shared reader per
  connection (`fanout.go:31-41`, `internal/ha/snapshot.go:108-158`).
- F4 The client reconnects with 1 s doubling to 60 s
  (`internal/ha/client.go:54-55`).
- F5 Stored endpoint numbers survive an absent device: cookbook `:192-196`
  at `c07b56ac2`. The node stores numbers, not endpoints; this host keeps no
  snapshot, so a start without Home Assistant has no tree to serve.
- F6 Seams in `cmd`: `newNode`, `factoryReset`, `stopNode`
  (`nodes.go:83-87`); `Start` is called directly (`:145`).
- F7 fabrictest at v0.37.0, public: `Topology.Prepare` runs "after node.New
  and before its Start, on every start" (`fabrictest/device.go:65-71`, call
  `:277-278`; absent at v0.36.0); `Site.AddNode` passes an empty `Topology`
  (`:150-153`), so `Prepare` needs `AddDevice` with `Configure`
  (`:60-64`). `Network.Filter` (`fabrictest/net.go:119`), `Device.Stop`/
  `Start`, `Device.EndpointOf` (`device.go:609`), `fabrictest.Subscribe`
  (used here four times already).
- F8 go-fabric's test `TestRestartPrimesPartsListFromTheTreeBuiltBeforeStart`
  (`fabrictest/restart_parts_list_test.go:45` at `c07b56ac2`) uses
  `internal/fabrictestseam` only in `assertResumedByDevice` (`:227-228`);
  `restartSilently` (`fabrictest/silent_restart_test.go:27-38`) and
  `waitPersistedSubscription` (`:216-230`) are public API only
  (`n.Store().LoadServerSubscriptions`). They are test-file helpers: copied
  here, not imported.
- F9 PR #756 (`c07b56ac2`) is in no tag; `origin/main` is 15 commits past
  v0.37.0. It changed the cookbook, a comment and the test, no behaviour.
- F10 matter-hub at `664575a`, `packages/backend/src/services/bridges/bridge.ts`:
  `runStart` awaits `this.refreshDevices()` (`:283`) before
  `await this.server.start()` (`:304`). The cookbook's `bridge.ts:74-76` at
  `bf6af34d` is **not** this: at `664575a` those lines are the `data`
  getter, and `bf6af34d` does not resolve in RiDDiX's repository (404).
  `bridge-endpoint-manager.ts:775-788`: when `!this.client.haRunning` or the
  registry is empty, `refreshDevices` warns and returns without reconciling
  (comment `:775-780`, #438), so `runStart` goes on to `server.start()`.
  **Unverified:** whether a bridge's `start()` is reached at all while Home
  Assistant is unreachable, and what `root.parts` holds then.

## 1. Launch order (`cmd/ha2fabric/nodes.go`, `main.go`)

Decision: **no new bridge API.** The first sync stays the worker's
(`Run` → `Connected` → `sync`); `Synced()` (F2) is the signal. Rejected:
`Prime(ctx)` (a second entry into `sync` and a "before Run, never beside
it" threading contract on worker-owned state); `Run` with a started
callback or `Options.Start` (the reconciler would own the node's
lifecycle; that is the composition root's). `internal/bridge` gains no
import (`internal/arch/arch_test.go:111`).

- `launch(base, first)`: `newNode` → `bridge.New` → worker → `fan.Add(br)`
  → wait `br.Synced()` or `first.Done()` → `startNode` → the fabrics,
  pairing and mDNS logs → return. Every failure after `fan.Add` removes the
  bridge and ends the worker. `install` keeps the switch and `live`;
  `fan.Add` moves out of it.
- `first` is the caller's context, the one shape of the bound (section 2).
- `main.go`: `client.Run(rctx, fan)` starts before `serve`; the comment at
  `:147-150` and `launch`'s (`nodes.go:135-138`) state the new order and
  cite cookbook §4/§6 at the pin D-C settles.
- Configured node, `fleet.start` (`nodes.go:614-627`, start-up loop
  `:590-593`), `Create` (`:673-715`) and the erase come-back (`:392`) all go
  through `launch`; no second path.
- New seam `startNode = (*node.Node).Start` beside the three of F6.
- To verify at the tag before coding, not assumed here: that a sync on an
  unstarted node (attribute sets, `SetReachable`, camera hosts) is allowed.
  A refusal is a question to go-fabric, not a workaround.

## 2. The bound (D-A)

- At daemon start: **one** deadline for all nodes, `startWait` = 2 min, a
  package variable as `stopBudget` (`main.go:65-67`), not a setting. It
  covers seven connection attempts (F4). `Create`: the request's context
  capped at 10 s. Erase come-back: `ectx` (`eraseTimeout` 30 s,
  `nodes.go:90`).
- One connection, one read: the nodes wait on the same `Snapshots` (F3).
- On expiry the node starts with what the worker applied (nothing): warn
  `ha2fabric.start_unsynced` (`node`, `waited`, hint: controllers were told
  the bridge has no devices; Apple Home may lose rooms, #99), and a start
  warning for the web UI as `warningPasscodeNotKept` (`main.go:130-134`).
  The worker keeps running; the first sync follows the connection.
- Consequence, stated in the docs: on expiry #99 recurs for that start.
  Numbers are kept (F5), the priming is not.
- A stop during the wait is an ordinary stop (`main.go:155-159`).

## 3. Tests

- **T1** `TestLaunchAppliesTheFirstBatchBeforeStart`
  (`cmd/ha2fabric/nodes_test.go`, `startDaemon` on `hatest`): the
  `startNode` seam records the Aggregator's set at the call. Bite: with
  `Start` before the wait, the set is empty and the test fails. The
  accessor for the set is read from go-fabric `node/aggregator.go` at the
  tag (not read for this brief). Cases: configured node, a registry node,
  the come-back after `Erase`.
- **T2** `TestRestartPrimesPartsListWithTheBridgedEndpoints`
  (`internal/bridge/bridge_w99_e2e_test.go`): `AddDevice` with `Configure`
  = `siteNode` (`bridge_e2e_test.go:342-346`) and `Prepare` = launch's
  steps (F7), as E1 mirrors the erase (`bridge_e1_e2e_test.go:70-80`);
  commission, sustained subscription to the Aggregator's PartsList, wait
  for the stored subscription, silent restart (F8), the next PartsList
  report names every endpoint from before. Second subtest, a
  characterisation: `Prepare` without the wait misses them. Without the
  seam it does not assert who re-established; it asserts what the
  controller is told.
- **T3** `TestStartWithoutHomeAssistantStartsAfterTheBound`: `srv.Down()`
  (`hatest.go:161`), `startWait` short; the node starts, the warning is
  logged; `srv.Up()` → `bridge.synced`.
- **T4** two nodes, one start: one snapshot read (`hatest` request count).

## 4. Dependency lift

- go-fabric v0.37.0, go-fabric-ui v0.21.0, go-hamapping v0.13.1: each is its
  module's newest tag (`go list -m -versions`, 2026-12-11). Go stays 1.27.5.
- Template: `git diff da64bf2 256704d` without `changelog.md`,
  `addon/CHANGELOG.md`, `internal/version`, `addon/config.yaml` (37 files:
  citations, `licenses/`, `internal/adapt`, `internal/camera`). Then
  `script/licenses/generate.sh --check` (macOS: GNU `install -D` shim).
- go-hamqtt v0.43.0 and go-ha-catalog v0.6.0 (pinned: v0.42.0, v0.5.0) are
  lifted too (D-B): read each module's changelog between the pins and adapt
  `internal/adapt` / `internal/expose` where an API moved.
- Order: the lift is the wave's first code commit, so T2 has `Prepare` (F7).

## 5. Docs, changelog, version

- `docs/operations.md`: the start order and the bound (new paragraph near
  `:47`), log table (`:279-299`) with `ha2fabric.start_unsynced`, Restart
  (`:742`). `addon/DOCS.md:102`: one sentence. `CONCEPT.md:23` and
  `README.md:225` only if they state the order.
- `docs/by_design.md`: one row from F10, written from its lines only:
  matter-hub refreshes before `server.start()` and, with Home Assistant not
  running, defers and starts; we wait up to the bound. Fable reads the
  finished row against F10.
- `changelog.md` `[0.12.0]`: Fixed (#99, replacing 0.11.1's Known issue
  `:26-33`); Changed, one line per bump, with the BridgedDeviceBasic-
  Information change of 0.11.0 named again. `addon/CHANGELOG.md` as well.
- 0.12.0 in `internal/version/version.go:20`, `addon/config.yaml`.
- `docs/reports/W99.md`, fixed shape. CLAUDE.md state line: 0.12.0.

## 6. Guards and acceptance

Guards, background with a summary log: `make ci`, `make race`,
`make cover-check`, `make fuzz-smoke`, `make vuln licenses secrets`,
`make release` (with `version-check`), `make docker addon-image`.

- T1 fails on `da64bf2`'s order and passes; T2–T4 pass, also under `-race`.
- No `n.Start` outside `launch`; `internal/arch` unchanged and green.
- `Create` and `Erase` answer within their bounds with Home Assistant down.
- Every citation resolves at its pin (`script/cite`).
- #99 stays open until the reporter confirms on 0.12.0.

## Left out

Persisting the last snapshot to serve a tree without Home Assistant; the
hot backup (go-fabric#763); go-fabric-server #132.

## Decisions (owner, 2026-12-11)

- **D-A** Expiry: start unsynced, as this brief's section 2. The
  asynchronous launch (offline until the first list) is the better
  architecture and gets its own issue and wave; the coordinator files it.
- **D-B** go-hamqtt v0.43.0 and go-ha-catalog v0.6.0 are lifted in this
  wave, in the lift commit, with their `### Changed` lines and notices.
- **D-C** Cookbook citation at commit `c07b56ac2` (go-fabric PR #756).
  go-fabric's `bf6af34d` citation (F10) gets a go-fabric issue from the
  coordinator: lines `:283`, `:304` at `664575a`.
