# Notes C: worklist-C, core 2026.10.3 -> 2026.11.3

Reference reader C (Opus). Read-only; every range was checked with `git show <tag>:path` at both tags.
The automated mapping was wrong for 6 of the 10 cites, because the code moved out of `__init__.py` into new `entity.py` files (lock, event, light, scene).
Where the old range had a slightly loose start or end, the new range below is the exact construct.

| repo file:line | old cite (2026.10.3) | new cite at 2026.11.3 | verdict | replacement text (if wording) |
|---|---|---|---|---|
| docs/operations.md:381 | `homeassistant/components/lock/__init__.py:280-295` (`_async_read_entity_options`) | `homeassistant/components/lock/entity.py:230-245`. Same code; `add_default_code` (old :113-133) is now `lock/entity.py:63-83`, also unchanged apart from `ATTR_CODE` -> `LockServiceArgument.CODE` | wording (file moved; content holds) | lines 381-382: ``carries none (`homeassistant/components/lock/entity.py:63-83,`` / ``230-245` at 2026.11.3). Without a stored code such a call fails in Home`` . `lock/strings.json:106` is still :106 at 2026.11.3 |
| docs/roadmap.md:182 | `lock/__init__.py:280-295` | `lock/entity.py:230-245` (and :113-133 -> `lock/entity.py:63-83`) | wording (file moved; content holds) | lines 182-183: ``  `unlock` or `open` call carries none (`lock/entity.py:63-83,`` / ``  230-245` at 2026.11.3); the daemon's calls carry none`` . The lock, unlock and open handlers still call `add_default_code` (`lock/entity.py:140-168`) |
| internal/bridge/bridge_r5_e2e_test.go:230 | `event/__init__.py:187-194` (`EventEntity.state`, isoformat ms) | `event/entity.py:135-142`. Same code; `_trigger_event` (old :153-168) is now `event/entity.py:101-116`, also unchanged | wording (file moved; content holds) | `// A new timestamp is a press (event/entity.py:101-116,135-142):` |
| internal/adapt/command.go:211 | `water_heater/services.py:90-95` (register set_temperature) | `water_heater/services.py:96-101` (now `WaterHeaterService.SET_TEMPERATURE`) | holds (re-point only) | Advisory, not my cite: the schema `:34-37` on the same line -> `services.py:30-35` |
| internal/adapt/command.go:259 | `water_heater/services.py:96-101` (register set_operation_mode) | `water_heater/services.py:102-107` (now `WaterHeaterService.SET_OPERATION_MODE`) | holds (re-point only) | Advisory, not my cite: `:40-42` -> `:38-40`, and `:78-83` turn_on/turn_off -> `:78-89` (reformatted, still need `ON_OFF`) |
| internal/adapt/adapt.go:111 | `helpers/entity_registry.py:369-403` (`as_partial_dict`) | `helpers/entity_registry.py:393-425` | holds for this sentence. **behaviour** elsewhere: `has_entity_name` is no longer in the payload (see B1) | The sentence "carries no device_class, unit or supported_features" holds; re-point to `393-425` |
| internal/ha/client.go:364 | `websocket_api/auth.py:86-127` | `websocket_api/auth.py:86-128` (`:25-46` unchanged) | holds (re-point only) | The handshake is unchanged. The only change: the revoke callback is now `conn.async_auth_revoked`, and `ActiveConnection` gets `cancel_ws` (auth.py:114,117). That affects revocation after `auth_ok`, not the handshake |
| internal/ha/client.go:730 | `homeassistant/exposed_entities.py:414-442` (`ws_list_exposed_entities`; the old start :414 was really the last line of `ws_expose_entity`, and the handler is :417-442) | `homeassistant/components/homeassistant/exposed_entities.py:452-477` (body identical) | holds (re-point only) | `// 452-477 at 2026.11.3).` Only `expose_entity` (set) changed: it now returns `{"changed_entity_ids": [...]}` (:449) |
| testdata/ha/get_states.json:2 | `light/__init__.py:609-660` (state_attributes) | `light/entity.py:355-405` (body identical). The `:447-469` cite in the same parenthesis (capability_attributes) is now `light/entity.py:193-215`, also identical | wording (file moved; content holds) | `light/entity.py:193-215,355-405 capability and state attributes` |
| testdata/ha/get_states.json:2 | `scene/__init__.py:118-120` (`_async_record_activation`, isoformat) | `scene/entity.py:34-36`; the `:104-110` state property is now `scene/entity.py:20-26` (all identical) | wording (file moved; content holds) | `scene/entity.py:20-26,34-36 (the state is the last activation's isoformat timestamp)` |

Advisory, outside my 10 cites but in the same strings (for the other readers):
- `event/__init__.py:178-206` in get_states `_mirrors` now lives in `event/entity.py`.
- `water_heater/__init__.py:164-225` and `:309-330` now live in `water_heater/entity.py`. In that file `temperature_unit` became `native_temperature_unit`: `entity.py:104-114` capability attributes, and `services.py:62-66` now converts to `entity.native_temperature_unit`. The semantics are unchanged: min_temp and max_temp are shown in the installation's unit, and the service converts from that unit. So the clamp comment at command.go:212-216 still holds; only its cites move.

## B1: behaviour. `has_entity_name` was dropped from `config/entity_registry/list`

- 2026.10.3 `helpers/entity_registry.py:389`: `"has_entity_name": self.has_entity_name,` in `as_partial_dict` (:369-402).
- 2026.11.3: the key is gone from `as_partial_dict` (:393-425). Core commit 6891270c270 "Drop has_entity_name from entity registry websocket payloads (#186898)" also dropped `"hn"` from the display dict. `has_entity_name` remains only in storage (`as_storage_fragment`, :456) and `extended_dict` does not carry it either. `original_name` (:421) is still the unprefixed name: `original_name_unprefixed` if set, else `original_name`.
- Daemon impact: `internal/ha/message.go:262` `HasEntityName bool json:"has_entity_name"` will always decode `false` against 2026.11.3. `internal/adapt/adapt.go:170-174` `entityName` then always falls to `friendly_name`. Two things change:
  1. Every has_entity_name entity gets its full friendly name ("<device> <entity>") instead of `original_name`. go-hamapping then composes it with the device name again ("Kitchen Kitchen Power").
  2. A device's main-feature entity (`original_name` null) gets the device's name instead of "". So go-hamapping no longer names it after the device by its own rule, and the device name may be doubled.
- Core's own rule at 2026.11.3 is `_async_get_full_entity_name`, `helpers/entity_registry.py:528-625`, especially :600-625. The entity part is `name`, else `original_name_unprefixed`, else `original_name`, prefixed by the device name whenever the entry has a device (next_name_part DEVICE). This rule no longer depends on has_entity_name for an entry with a device.
- Proposed change for the owner to decide:
  - In `entityName`, replace the `reg.HasEntityName` case with `reg.DeviceID != ""` (return `text.Clean(reg.OriginalName)`, "" for the main feature); keep `friendly_name` for entries without a device.
  - Drop `HasEntityName` from `ha.EntityEntry`.
  - Edge case: a legacy entity with a device and a null `original_name` now gets "" (named after the device), where it used to get `friendly_name`.
- Files that must change with it:
  - fixture `testdata/ha/entity_registry_list.json`: remove `has_entity_name` (31 true and 3 false). Its `_mirrors` already says `@2026.11.3`, but the content does not match yet; re-point `369-403` -> `393-425`.
  - tests `internal/adapt/adapt_test.go:132,160,481,508-509` and `internal/bridge/fuzz_test.go:79`, which use `HasEntityName: true`.
  - comment `internal/adapt/adapt.go:158-163` (cites `entity_registry.py:369-403`).
  - `docs/by_design.md:103` ("entity with `has_entity_name`, else `friendly_name`").
