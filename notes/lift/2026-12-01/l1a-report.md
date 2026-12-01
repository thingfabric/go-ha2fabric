# L1a report — go-ha2fabric dependencies and the library ledgers (2026-12-01)

Plan `README.md` (L1a), brief `notes/briefs/2026-12-01-L1a-ledger.md`. Branch
`lift/l1`, from `4144aba`.

## Commits

| Item | Commit | Proof (red without) |
| --- | --- | --- |
| Pins: go-hamapping v0.11.1, go-hamqtt v0.42.0, go-ha-catalog v0.5.0, go-fabric v0.31.0, go-fabric-ui v0.16.1 (go-mqtt v1.9.0 by MVS, not linked); `licenses/` regenerated, notices | `77f512b` | build, vet clean; no SA1019 |
| `script/cite`: 93 cites in `make cite`'s paths re-pointed — 52 lines unchanged at the new tag, 15 path-only, 17 moved verbatim (renumbered), 9 changed and read one by one (camera provider/provider_cap comment wording, End queue per fabric; go-hamapping `ports.go`, `plan.go` Ports doc grew; `rows_gen.go` reciprocal row 2412 → 2898; requestor TCP test 465-480 → 470-487); 6 cites the tool does not resolve (`provider.go:…` ambiguous) checked by hand | `dab57c7` | `make cite` was red with 93 |
| consumer-152: `CONCEPT.md` → go-hamapping `CONCEPT.md:19-22, 26-29` at v0.11.1 (sentence holds after doc-65) | `56b1478` | — |
| api-140 `TestCoverCommandGates` expects INVALID_COMMAND | `3486786` | `bridge_c1_e2e_test.go:124 … status InvalidCommand` |
| pre-69 OnChange/OnDiscard before Build | `93255a3` | `TestCommandFunctionsSetBeforeBuild` |
| consumer-105 a failed Build's plan is closed (superseded plans: `closePlans`, already there, now tested) | `199ab08`, `1fc0842` | `TestFailedBuildClosesItsPlan` |
| consumer-104 outage through `Plan.Apply(unavailable)` per served entity; restore during the outage; an unmarked quick outage forgotten by the next sync | `0ea070d`, `43570ee`, `38048d4`, `8302608` | `TestOutageReplaysNoPress`, `TestRestoreDuringOutageKeepsUnreachable`, `TestQuickReconnectReplaysNoPress` |
| consumer-12 `unknown` stays available (reverses H2) | `c04f091`, `867223a` | `TestState` |
| cmd-51 water heater `temperature` clamped to `min_temp`/`max_temp` | `73519a6` | `TestService` (3 cases) |
| api-155 `LoadMQTT` once | `ed3b8f8` | existing tests |
| sup-51 `make licenses` allow-list Apache-2.0, MIT, BSD-2/3-Clause, ISC (`coder/websocket` is ISC, allowed by `CLAUDE.md`), `--ignore modernc.org/mathutil` | `2c0748c` | without `--ignore`: exit 1 |
| Ledger rows needing nothing: measurement `Patch.Value` (the bridge reads `Err` only), new speaker row ids (printed only; no test lists them), go-hamqtt beyond `model` (none) | — | grep |

## Reads

- Opus implementer (items), Opus pre-merge code review: 0 high, 2 medium
  (M1 restore during outage, M2 docs on `unknown`), 3 low, 1 nit — all fixed.
- Opus reference read of the core and matter-hub cites (Fable role, owner
  rule): every cite holds; `basic-information-server.ts:93-95` → `:94-95`
  (`56a262b`), "no data" → `isAvailable`.

## Guards

`make ci`, `race`, `cover-check` at `a19b753` (implementer); `ci`,
`fuzz-smoke`, `vuln`, `licenses`, `secrets`, `release`, `docker`,
`addon-image` exit 0 (run from `1f57a00`, ended at `a19b753`; the later
commits touch `internal/bridge` and docs, covered by the implementer's
`ci`/`race`/`cover-check` at `a19b753`).

## Decisions taken here

- A quick reconnect that no sync saw as an outage now flips the served
  devices unreachable and back within one sync: go-hamapping forgets an
  event baseline only through an unavailable `Apply`.
- `unknown`: non-nullable attributes keep their last value while the device
  is reachable (go-hamapping decides values per row) — recorded in
  `docs/by_design.md`.

## Carried

- L1b core pin 2026.10.3 → 2026.11.3 (branch `lift/l1-core` after this merges).
- thingfabric/go-fabric#658 (`coupledOff` arm) stays carried.
- Possible go-hamapping question: should `unknown` reset non-nullable
  attributes (OnOff etc.)? Not filed.
