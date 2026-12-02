# Lift wave — owner decisions

| # | Question | Decision (wizard 2026-12-01) |
| --- | --- | --- |
| L1 | Order and cut | **ha2fabric → bridges → loom** (recommendation): L1 go-ha2fabric alone, L2 the six bridges with ≤2 Opus implementers on disjoint repositories, L3 openccu-loom last; fresh session per stage |
| L2 | go-ha2fabric's home-assistant/core pin | **Full pin lift 2026.10.3 → 2026.11.3** (against the recommendation "mirror cites only"): every core cite read at the new tag, own PR L1b after the dependency PR L1a |
| L3 | Optional items | **All four**: `PublishSize` instead of the 64-byte guess (daikin, homeconnect, keba, mtec); `StatePublisher.Reset` dropped / `WatchBirth` adopted where it applies; loom drops its own restart latch; cmd-55 residual (kit fan server through a row port) — a go-hamapping change, so stage L0 before L1 |
| L4 | Releases | **All, ha2fabric included**: go-hamapping (if L0 changes it), go-ha2fabric 0.8.0 after L1b, each bridge and loom after its lift; every tag on the owner's go (wizard) |
| L1b-1 | Entity name after core #186898 (`has_entity_name` dropped from `config/entity_registry/list` at 2026.11.3; `original_name` arrives without the device prefix, null = main feature) | **Both versions** (recommendation): with `has_entity_name` in the payload (HA < 2026.11) the old rule; without it registry `name`, else `original_name`, "" = main feature. No minimum HA version exists, so older installations keep their names |
| L1b-2 | A registered entity without a device and with a null `original_name` | **`friendly_name` fallback** (recommendation): without a device there is no device name to compose with, so the label never ends empty; recorded in `docs/by_design.md` |
