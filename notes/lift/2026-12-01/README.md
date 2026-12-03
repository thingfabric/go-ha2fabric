# Consumer lift wave after the library audit (plan, 2026-12-01)

Decision 3 of the library audit (`go-*/notes/review/2026-11-28/decisions.md`):
one tag per library at the end of its review, then **one consumer lift wave**.
All five libraries are reviewed and tagged:

| Library | Tag | Main |
| --- | --- | --- |
| sukramj.dev/go-ha-catalog | v0.5.0 | `714a14c` |
| sukramj.dev/go-modbus | v0.3.0 | `ba81825` |
| sukramj.dev/go-mqtt | v1.9.0 (no `/v2`) | `c4eb8c0` |
| sukramj.dev/go-hamqtt | v0.42.0 | `2c2ab6b` |
| sukramj.dev/go-hamapping | v0.11.0 | `873c960` |

Upstream at planning time: thingfabric.dev/go-fabric v0.31.0 (newest),
go-fabric-ui v0.16.1; thingfabric/go-fabric#658 still OPEN.

Owner decisions L1–L4 (wizard 2026-12-01) are in `decisions.md`.

## Consumers and their pins today

| Consumer | catalog | modbus | mqtt | hamqtt | hamapping | go-fabric | ui |
| --- | --- | --- | --- | --- | --- | --- | --- |
| thingfabric/go-ha2fabric `4144aba` (v0.7.0) | v0.4.0 | — | (v1.8.0 ind.) | v0.41.0 | v0.10.0 | v0.28.0 | v0.16.0 |
| go-daikin2mqtt `88df8cb` (v0.18.0) | v0.4.0 | — | v1.8.0 | v0.41.0 | — | — | — |
| go-homeconnect2mqtt `8bdfa44` (v0.20.1) | v0.4.0 | — | v1.8.0 | v0.41.0 | — | — | — |
| go-keba2mqtt `93f38aa` (v0.4.0) | v0.4.0 | v0.2.0 | v1.8.0 | v0.41.0 | — | — | — |
| go-mtec2mqtt `8a00494` (v4.1.0) | v0.4.0 | v0.2.0 | v1.8.0 | v0.41.0 | — | — | — |
| go-unifi2mqtt `5d0b507` (v3.1.0) | v0.4.0 | — | v1.8.0 | v0.41.0 | — | — | — |
| go-zendure2mqtt `5a6aacb` (v0.16.0) | v0.4.0 | — | v1.8.0 | v0.41.0 | — | — | — |
| SukramJ/openccu-loom `bfa86788` (v0.111.0) | v0.4.0 | — | v1.8.0 | v0.41.0 | — | v0.30.0 | v0.16.1 |

Not in the wave: go-fabric-server (depends on none of the five; its go-fabric
v0.30+ lift is in its own audit, server decision 7), go-bridgeui,
go-openccu-data, godevccu, go-raumfeld-connect (no dependency on the five).

## Measured breakage (pins lifted in a scratch copy, 2026-12-01)

- **go-ha2fabric** (all six pins at once): `go build`, `go vet` clean; no
  SA1019. Red: `internal/bridge` `TestCoverCommandGates` (expected: ledger
  row 1, api-140, StopMotion without STOP now `INVALID_COMMAND`) and
  `script/cite` `TestRepository` (77 cites naming the old go-fabric v0.28.0,
  go-fabric-ui v0.16.0, go-hamapping v0.10.0 tags).
- **openccu-loom** (catalog, hamqtt, mqtt, go-fabric v0.31.0): build, vet
  clean; one SA1019 (`internal/north/mqtt/discovery_runtime_test.go:47`,
  `publisher.BirthTopic`). Red: `TestCountersAreLabelledWithTheCentralThatOwnsTheNode`,
  `TestAFailedFlushKeepsTheNodeDirty` (`ErrDeviceCollision` from a fixture),
  `TestHubPublisherDeclaresItsPlaneToTheOrphanSweep`,
  `TestRetainedOrphanSweepsArmWhenTheBrokerConnectsLate` (sweep filters),
  `TestCommandStartRollsBackWhatItAlreadySubscribed`,
  `TestTextCommandsKeepEmptyAndBraceLeadingStrings` (cmd/openccu-loom), and a
  `panic: close of closed channel` in the fixture
  `internal/north/mqtt/retain_cleanup_slot_test.go:121` (test side; confirm in L3).
- **Six bridges:** measured by go-hamqtt phase 4 (api-180, `-replace` to
  v0.42.0's tree): daikin 3, homeconnect 8, mtec 2, unifi 11, zendure 2, keba
  green; every failure maps to a ledgered change (circuit gating of go-mqtt
  v1.9.0, `RestartLatch`, sweep filters, birth replay cancelled by `Close`,
  an empty topic). Re-measure at the start of L2.

## Stages

One fresh session per stage (handover sentence at the end of each), all
roles Opus, owner questions through the wizard, one pull request per
repository with squash auto-merge, git identity `SukramJ <me@sukramj.dev>`,
no deprecated identifier left after a pin lift (SA1019 clean), every
direct-dependency bump with a changelog line.

### L0 — go-hamapping cmd-55 (decision L3)

The residual of HM-P2-cmd-55: the generated fan server keeps a raw FanMode
4/6 until the next state because go-fabric's kit `resolveFanMode`
(`fancontrol_server.go:660-682`) never runs — `device/defaults_ports.go:64-68`
returns `notServed` without a `StateSource`. Close it by serving the kit's
fan server through a row port.

1. Feasibility read at go-fabric v0.31.0 (Opus): can a row hand the kit a
   `StateSource` without losing the row's writes/refusals (decisions 99, 100,
   102, 103)? If go-fabric lacks what is needed → upstream issue, cmd-55
   stays carried, L0 ends without a tag and L1 lifts to v0.11.0.
2. Branch `fix/cmd-55-fan-port`, the change with tests red-without
   (`TestFanModeEveryValueAnswered`, `TestFanRockOutsideSupport`, a new
   probe that the attribute reads back the resolved mode), rows' reference
   read + second read, gates (`make ci race test-386 cover-check fuzz-smoke
   vuln licenses`, generate drift), `apidiff` → v0.11.1 or v0.12.0.
3. First notes commit: sup-66 CLOSED (phase-4-register.md "After the
   release": release-on-tag green, release immutable, proxy → `873c960`).
4. Release PR + annotated tag on the owner's go (wizard); watch release-on-tag.

### L1 — go-ha2fabric (decisions L1, L2, L4)

Two pull requests, so the reference reads do not hold up the dependency lift.

**L1a — dependencies and the library ledgers** (branch `lift/l1`, this plan's
commit goes public with it):

- Pins: go-hamapping (L0's tag, else v0.11.0), go-hamqtt v0.42.0,
  go-ha-catalog v0.5.0, go-fabric v0.31.0, go-fabric-ui v0.16.1; go-mqtt
  v1.9.0 by MVS; `go mod tidy`, notices/licenses regenerated.
- `script/cite`: re-point the 77 pinned go-fabric/ui/hamapping cites, by
  file/line/span, each moved line read (not string replace).
- go-hamapping break ledger v0.10.1 → v0.11.0 (phase-4-register.md):
  `OnChange` set before `Build` (pre-69, check `internal/bridge/bridge.go:1223`
  order); `TestCoverCommandGates` expects `INVALID_COMMAND` (api-140);
  close superseded plans (consumer-105, `Build` after `Close` errors); the
  measurement patch shape for carbon_dioxide/pm25/pm10 (`Patch.Value` nil
  without a reading) checked in the daemon's generic path; new row ids
  `media_player/speaker_fixed_volume`, `…/speaker_mute_fixed_volume` (printed
  only: check docs/tests listing row ids); commands newly refused.
- consumer-12: `unknown` stays available (go-hamapping phase 1).
- consumer-104: an outage goes through `Apply(Available:false)` per entity
  (no event press replay on reconnect; test with a new timestamp).
- cmd-51 defence in depth: clamp the water heater's `temperature` in
  `internal/adapt/command.go` to min/max.
- api-155 (go-ha-catalog): `internal/adapt/command.go:367` `LoadMQTT` per
  call → `sync.OnceValue` (as go-hamapping `value.go`).
- consumer-152: re-point the `CONCEPT.md` cite go-hamapping named.
- sup-51: `make licenses` allow-list `Apache-2.0,MIT,BSD-2-Clause,BSD-3-Clause`
  (+ the go-hamapping `--ignore` where it applies), shown red without.
- go-hamqtt items that reach a non-bridge: none known (ha2fabric uses
  go-hamqtt only through go-hamapping/catalog) — verify with a grep.
- Carried, not in L1: thingfabric/go-fabric#658 (drop go-hamapping's
  `coupledOff` arm and `applying` counter once go-fabric fixes and is lifted).
  Closed 2026-12-03: go-fabric v0.32.0 carries the fix, go-hamapping v0.11.2
  (#66) drops the arm and the counter, and this repository lifts both.

**L1b — core pin 2026.10.3 → 2026.11.3** (decision L2, branch `lift/l1-core`
after L1a merged): 136 lines in 42 files outside `notes/` (internal/ha 14
files, internal/bridge 8, docs/reports 4, cmd 3, script/cite 2, adapt 2, …)
plus every `testdata/ha/*.json` `_mirrors` line. Each cite read at the new
tag (Opus reference read, Opus second read — the Fable roles of `CLAUDE.md`
run on Opus under the owner rule); behaviour that moved between the tags
becomes a code/test change or a `docs/by_design.md` entry; `CLAUDE.md`,
`CONCEPT.md` pin lines; `script/cite` core pin. Core 2026.11.3 is exported
from `../core` into the session scratchpad (sha256 `94b1beb1…1911`, as in
go-hamapping).

Each PR: Opus pre-merge read, gates (`make ci`, race, vuln, licenses,
secrets, `make release` dry run with `version-check`), changelog under
`[Unreleased]`. **Release 0.8.0** after L1b on the owner's go (wizard),
annotated tag by the coordinator, watch the release run and the add-on image.

### L2 — the six bridges (decisions L1, L3, L4)

Re-measure first (pins lifted in scratch copies, `go test ./...`, SA1019).
Then ≤2 Opus implementers in parallel on disjoint repositories (one worktree
each), coordinator does the pre-merge read and opens the PRs. Per bridge:
go-mqtt v1.9.0, go-hamqtt v0.42.0, go-ha-catalog v0.5.0 (+ go-modbus v0.3.0
for keba, mtec); the red tests fixed to the ledgered behaviour (never by
loosening the assertion without reading the ledger row); SA1019 clean.

| Item (source) | daikin | homeconnect | keba | mtec | unifi | zendure |
| --- | --- | --- | --- | --- | --- | --- |
| circuit-gated publish tests (hamqtt p4 api-147) | x | x | | | | x |
| `RestartLatch`, sweep filters, empty topic (api-180) | x | x | | x | x | |
| birth replay cancelled by `Close` (hamqtt p0) | | | | | | x |
| `BirthTopic(prefix)` → `Config.BirthTopic` / `Runtime.BirthTopic()` (dec. 72, api-145) | | x | x | x | | x |
| `ConfigTopic.Topic(prefix)` for retraction (hamqtt p0) | | | | | | x |
| `publisher.QoSFromWire` (api-51) | | x | | | | |
| `Identity.Valid` primary identifier (api-162); MAC collisions (dec. 75) | | | | | x | |
| comments naming `AvailabilityConfig` (dec. 71) | | | | | x | |
| `CommandConfig.StopDrain` if shutdown relies on draining (dec. 74) | ? | ? | ? | ? | ? | ? |
| `AckTimeout` ≤ 5 s or `BreakerConfig.SlowPublish` (mqtt api-140); BrokerURL refusal note (api-20) | | x | | | | |
| stale "Breaker counts ErrNotConnected" workarounds (mqtt p1) | | x | | | x | |
| `PublishSize` instead of the 64-byte guess (optional, L3) | x | x | x | x | | |
| `StatePublisher.Reset` dropped with a `Generational` transport (api-103, L3) | ? | ? | ? | ? | ? | ? |
| `WatchBirth` adopted, old runtime closed before the new one watches (conc-104, L3) | ? | ? | ? | ? | ? | ? |
| api-155 `Load*` once per process | | check `internal/hass/payload.go` (already `sync.OnceValue`) | | | | |
| `MODBUS_SLAVE` default (modbus dec. 15, api-20) | | | | x | | |
| go-modbus error classes (`context.Canceled`/`DeadlineExceeded`/`ErrNotConnected` before `os.ErrDeadlineExceeded`; sentinels instead of text) (err-01) | | | x | x | | |
| PM-10: newer catalog than hamqtt requires → `TestCoreCitationsArePinned` skips | note | note | note | note | note | note |

`?` = the implementer measures whether the bridge uses the API and records
yes/no in the PR. Each bridge: changelog, README/operator note where a
default or a refusal changed, then a **minor release** on the owner's go
(one wizard for all six once they are merged), watch each release run.

### L3 — openccu-loom (decisions L1, L3, L4)

Pins: go-hamqtt v0.42.0, go-ha-catalog v0.5.0, go-mqtt v1.9.0, go-fabric
v0.31.0 (no-deprecated rule; read the v0.29.0–v0.31.0 breaks: snapshot SHA
pin, commissioning cancel → `context.Cause`, `AssemblePending`). Loom's own
rule: each direct bump raises the build version and gets a `### Changed`
line; `TestDocPurity` bans phase tags and audit IDs in docs — keep IDs in
the PR text and notes only.

- The six red tests and the fixture panic above (fixture
  `ErrDeviceCollision`, sweep filters, birth replay vs `Close`); the SA1019.
- Restart latch: drop loom's own 30 s latch, rely on
  `InstanceConfig.RestartLatch` (decision L3), shown by a test.
- `QueueDepth` users read `MaxQueued`/`MaxQueuedBytes`; `Dropped` as a
  metric candidate (hamqtt p0).
- `Slug` scope check `slug == "x"` against the hashed fallback (hamqtt
  decision 65).
- `publisher.QoSFromWire` (api-51); test comments naming
  `AvailabilityConfig` (decision 71); `StopDrain` (74); `WatchBirth`/`Reset`
  (L3); api-155 (`device_class_guard.go:59` — check it loads once).
- go-mqtt: operator note on the `BrokerURL` refusal; the one-time
  `subscribe_options_ignored` warning on `protocol_version: "3.1.1"`.

Then **release** on the owner's go (wizard), watch the release run.

### After the wave

Memory and the libraries' registers get a "Lift wave" line (which consumer
took which item, PR and merge commit). Then the go-fabric-server audit
(library decision 5; plan `4e63d73` on `review/p0` in
`../go-fabric-server-review`).
