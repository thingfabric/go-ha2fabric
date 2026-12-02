# L1b report — home-assistant/core pin 2026.10.3 → 2026.11.3 (2026-12-02)

Plan `README.md` (L1b), brief `notes/briefs/2026-12-02-L1b-core-pin.md`,
decisions L2, L1b-1, L1b-2. Branch `lift/l1-core` from `7fd99bc`. Core
2026.11.3 = `92da9f15`, `git archive 2026.11.3 homeassistant` SHA-256
`94b1beb1…1911` (as go-hamapping).

## Commits

| Item | Commit | Proof (red without) |
| --- | --- | --- |
| Pin text in the current pages; 110 cites moved verbatim re-pointed by span (analyzer `l1b-reads/cite-analyzer.py`: 301 cites — 114 same, 110 moved, 73 changed, 4 ambiguous) | `bf4ee7c` | tests green |
| Reads A/B/C (Opus, reference role), decisions, brief | `5a0c277` | — |
| 74 changed cites re-pointed/reworded per the reads (entity code moved to `<domain>/entity.py`, services to `StrEnum`s, camera split) | `a007dbe`, `3cd21a0` | analyzer 2026.11.3↔2026.11.3: all resolve |
| B1 core #186898: `has_entity_name` gone from `config/entity_registry/list`; `EntityEntry.HasEntityName *bool`, `entityName` both shapes (L1b-1), `friendly_name` without device and name (L1b-2); fixture without the key, `next_name_part` | `ba74cf7` | `TestEntityNameShapes`, `TestEntityNameFixture`, `TestEntityDescription`, `TestUnsafeOnlyRegistryName` |
| `temperature_unit` on climate/water_heater states in `get_states.json` | `09d9a7b` | fixture only (daemon reads the unit from `get_config`) |
| changelog | `d83f32f` | — |
| Review + second read fixes: changelog states the label effect, L1b-2 reasoning, 9 stale bare-`:NNN` cites, script mirror → `script/entity.py:276-296` | `6ac5af5` | `make ci`, `make cite` |

## Reads

- Reference reads A (protocol/camera), B (services/registries), C (10
  stragglers): Opus in the Fable role. Behaviour: B1 (above); climate and
  water_heater `temperature_unit` (fixture); `expose_entity` now answers
  `changed_entity_ids` (daemon calls only the list: none); camera
  capabilities `two_way_audio` (roadmap wording); cover `speed` optional,
  derived `disabled_by`, registry migration 1.24 strips device prefixes
  from user names (no code).
- Opus pre-merge review: 0 high, 2 medium (changelog claimed a doubled
  name — go-hamapping's prefix check never doubled it, the real effect is
  "Device (Entity)" again with one Replace per affected device on the HA
  upgrade; L1b-2 reasoning "label would end empty" was wrong — the label
  is the own device's friendly_name either way, L1b-2 only fixes the
  description's name), 3 low, 2 nits. Mediums fixed in `6ac5af5`.
- Opus second read: fixture keys match `as_partial_dict`; new texts hold;
  9 stale cites the analyzer missed (bare `:NNN`), fixed.

## Guards

`make ci`, `race`, `cover-check`, `fuzz-smoke`, `cite` at `d83f32f`
(implementer); `vuln`, `licenses`, `secrets`, `release`, `docker`,
`addon-image` exit 0 (started at `d83f32f`); `make ci`, `make cite` at
`6ac5af5` (docs, comments, a `_mirrors` string, changelog text).

## Left out / carried

- Review low 5: no end-to-end assertion on a composed node label (the
  tests assert `Description.Name`); candidate for a later test.
- Review low 3: the camera fixture rows (no device, null `original_name`,
  a `friendly_name`) are a rare shape at 2026.11.3; kept as the L1b-2 case.
- `next_name_part: "area"` (entry with its own area) not in the fixture.
- Analyzer limits: bare `:NNN` continuations after prose, top-level
  `script/` resolution — noted for the next pin lift.
- Next: release 0.8.0 on the owner's go (wizard).
