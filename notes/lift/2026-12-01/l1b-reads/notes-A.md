# L1b notes A — core 2026.10.3 → 2026.11.3 (reference read, Opus)

Core split most domain entity classes into `<domain>/entity.py` (camera, light, button, event, select,
climate, vacuum, water_heater, media_player, scene, automation). Paths below are under
`homeassistant/components/` unless they start with `helpers/`. Every range checked by diffing old vs. new text.

## Task 1 — worklist cites (30)

| repo file:line | old cite | new cite at 2026.11.3 | verdict | replacement text (if wording) |
|---|---|---|---|---|
| docs/operations.md:409 | `camera/__init__.py:742-755` | `camera/entity.py:513-536` (camera_capabilities) | holds | — |
| docs/operations.md:442 | `camera/__init__.py:708-718` | `camera/entity.py:484-494` (async_get_webrtc_client_configuration, same body) | holds | — |
| docs/operations.md:444 | `camera/__init__.py:742-755` | `camera/entity.py:513-536` | holds (new `two_way_audio` bool is no codec/resolution/fps) | — |
| docs/roadmap.md:248 | `camera/__init__.py:744-755` | `camera/entity.py:515-536`; dataclass `camera/entity.py:59-64` | wording | `Camera capabilities name the stream types WEB_RTC and HLS and a two-way-audio flag (preview feature) (`camera/entity.py:515-536`); no codec, resolution or frame rate.` |
| docs/by_design.md:184 | `camera/__init__.py:742-755` | `camera/entity.py:513-536` | holds | — |
| docs/by_design.md:205 | `camera/__init__.py:708-718` | `camera/entity.py:484-494` | holds | — |
| internal/ha/subscription.go:136 | `camera/__init__.py:730-733` | `camera/entity.py:506-509` (close_webrtc_session, same body); `camera/webrtc.py:276-278` unchanged | holds | NB worktree already reads `camera/__init__.py:730-733 at 2026.11.3` — wrong number for that tag; make it `camera/entity.py:506-509 at 2026.11.3` |
| internal/ha/subscription.go:138 | `websocket_api/connection.py:258-268` | `websocket_api/connection.py:332-352` (async_handle_close → _async_unsubscribe_all) | holds | — |
| internal/ha/message.go:244 | `helpers/entity_registry.py:369-403` | `helpers/entity_registry.py:393-425`; extended_dict `:405-417` → `:427-440` | behaviour | `has_entity_name` dropped from as_partial_dict — see B1 |
| internal/ha/message.go:306 | `helpers/device_registry.py:412, :616` | `helpers/device_registry.py:575` (BaseDeviceEntry.labels), `:777` (DeviceEntry.dict_repr; ChildDeviceEntry `:904`) | holds | — |
| internal/ha/client.go:515 | `websocket_api/connection.py:258-268` | `websocket_api/connection.py:332-352` | holds (new teardown path only on self-revoked token, `:148-162`; daemon never revokes its token) | — |
| internal/ha/hatest/hatest.go:512 | `helpers/label_registry.py:183-224` | `helpers/label_registry.py:183-223` | holds | — |
| internal/ha/hatest/hatest.go:541 | `helpers/label_registry.py:169-180`; `helpers/entity_registry.py:2529-2532` | `helpers/label_registry.py:169-179`; `helpers/entity_registry.py:2681-2684` | holds | — |
| internal/ha/hatest/hatest.go:574 | `helpers/entity_registry.py:171-175, :1728-1775` | `helpers/entity_registry.py:196-200, :1812-1858` | holds | — |
| testdata/ha/get_states.json:2 | `light/__init__.py:447-469,609-660` | `light/entity.py:193-215,355-406` | holds | — |
| testdata/ha/get_states.json:2 | `button/__init__.py:101-106` | `button/entity.py:53-58` | holds | — |
| testdata/ha/get_states.json:2 | `event/__init__.py:178-206` | `event/entity.py:126-154` | holds | — |
| testdata/ha/get_states.json:2 | `select/__init__.py:108-122` | `select/entity.py:40-54` | holds | — |
| testdata/ha/get_states.json:2 | `climate/__init__.py:239-341` | `climate/entity.py:150-264` | behaviour | new state attribute `temperature_unit` (`climate/entity.py:214-216`, `climate/const.py:197`) — see B2 |
| testdata/ha/get_states.json:2 | `vacuum/__init__.py:156-173` | `vacuum/entity.py:81-98` | holds | — |
| testdata/ha/get_states.json:2 | `water_heater/__init__.py:164-225` | `water_heater/entity.py:105-173` | behaviour | new state attribute `temperature_unit` (`water_heater/entity.py:157-159`) — see B2 |
| testdata/ha/get_states.json:2 | `media_player/__init__.py:858-899` | `media_player/entity.py:711-751` | holds (group_members now also when set without GROUPING, `:735-737`; fixture players have neither) | — |
| testdata/ha/get_states.json:2 | `camera/__init__.py:380-390` | `camera/entity.py:145-156` (+`_attr_camera_entity_capabilities` :147) | holds | — |
| testdata/ha/get_states.json:2 | `camera/__init__.py:561-567` | `camera/entity.py:331-337` | holds | — |
| testdata/ha/get_states.json:2 | `scene/__init__.py:104-110` (and `118-120`) | `scene/entity.py:20-26` (and `34-36`) | holds | — |
| testdata/ha/get_states.json:2 | `homeassistant/scene.py:362-367` | `homeassistant/scene.py:375-382` (keys via `scene/const.py:20-21`, same strings `entity_id`, `id`) | holds | — |
| testdata/ha/get_states.json:2 | `automation/__init__.py:336-342` (and `517-536`) | `automation/entity.py:91-97` (and `305-324`) | holds | — |
| testdata/ha/entity_registry_list.json:2 | `helpers/entity_registry.py:369-403` | `helpers/entity_registry.py:393-425` | behaviour | fixture drops `has_entity_name` — see B1 |
| testdata/ha/entity_registry_list.json:2 | `automation/__init__.py:515` | `automation/entity.py:303` | holds | — |
| testdata/ha/expose_entity_list.json:2 | `homeassistant/exposed_entities.py:414-442` | `homeassistant/exposed_entities.py:452-477` (list handler unchanged) | holds | — |

Full re-pointed fragments for the get_states.json `_mirrors` (only the clauses this list covers):
- `light/entity.py:193-215,355-406 capability and state attributes`
- `button/entity.py:53-58, event/entity.py:126-154, select/entity.py:40-54, climate/entity.py:150-264, vacuum/entity.py:81-98, ... water_heater/entity.py:105-173, media_player/entity.py:711-751`
- `the cameras per camera/entity.py:145-156, :331-337 (state idle), 175-181 and camera/const.py:18 (entity_picture), 380-397 (state_attributes: access_token)` (old `410-416 and 110` → `entity.py:175-181`, `const.py:18`; old `610-627` → `entity.py:380-397`)
- `scene/entity.py:20-26,34-36 (...) and homeassistant/scene.py:375-382 (entity_id, id), automation/entity.py:91-97 (id), 305-324 (...)`
- entity_registry_list.json: `homeassistant/helpers/entity_registry.py:393-425 (RegistryEntry.as_partial_dict); ... automation/entity.py:303 (the automation's id) @2026.11.3`

Same old cites outside this list (seen while reading, for worklist B): `bridge.go:485` label_registry 183-224 → 183-223; `bridge.go:498` entity_registry 1728-1775 → 1812-1858; `adapt.go:161` entity_registry 369-403 (see B1); `operations.md:412` `http/auth.py:225-229` → `224-228` (same text); `by_design.md:206` `web_rtc/__init__.py:97-111` → `99-113` (+2 shift, schema line at :41). `docs/reports/H2.md` cites are historical.

## Behaviour

**B1 — `config/entity_registry/list` no longer carries `has_entity_name`** (main finding)
- 2026.10.3 `helpers/entity_registry.py:389` `"has_entity_name": self.has_entity_name` in as_partial_dict (`:369-402`); 2026.11.3 removed (`:393-425`). The attr still exists on RegistryEntry (`:283`) but is not sent.
- 2026.11.3 names entities uniformly: own name = `name` / `original_name_unprefixed` / `original_name` (`RegistryEntry.entity_name` `:329-336`); the list's `original_name` is already that unprefixed name (`:398-402, :421`; unchanged since 10.3). The device/area prefix is composed by core (`_async_get_full_entity_name` `:528-630`); the state's friendly_name is `async_get_legacy_friendly_name` = device + entity for every device entity unless `compat_name` (`:633-660`; `helpers/entity.py:1189-1209`). Storage 1.24 migration strips the device prefix from user `name`s too (`:1053-1090`).
- Consequence: `ha.EntityEntry.HasEntityName` (`internal/ha/message.go:262`) is always false at 2026.11.3 → `adapt.entityName` (`internal/adapt/adapt.go:164-176`) falls to `friendly_name` for every unnamed entity → device name doubled when go-hamapping composes, and the device's main feature (original_name null) gets the device's name instead of "".
- **Code change**: drop `HasEntityName`; `entityName` = clean(reg.Name), else if reg != nil → clean(reg.OriginalName) (empty = main feature), else friendly_name. Checked against the fixture: script/scene/automation (no device, original_name set) keep the same names; the no-device cameras keep "".
- **Fixture change**: remove `"has_entity_name"` from all 34 entries of `testdata/ha/entity_registry_list.json`; tests that set it: `internal/adapt/adapt_test.go:132,160,481,508-509`, `internal/bridge/fuzz_test.go:79`.
- **Docs**: `docs/by_design.md:103` ("with `has_entity_name`") and `adapt.go:158-163` comment need rewording, e.g. "the user's registry name, else the registry's original_name, which the list states without the device's name (helpers/entity_registry.py:398-402, :421 at 2026.11.3; empty for the device's main feature, which go-hamapping names after the device), else, without a registry entry, the friendly_name (helpers/entity.py:1189-1209)".

**B2 — climate and water_heater states carry `temperature_unit`**
- 2026.10.3 `climate/__init__.py:289-341` / `water_heater/__init__.py:187-225`: no such attribute. 2026.11.3 `climate/entity.py:214-216` and `water_heater/entity.py:157-159`: `temperature_unit: hass.config.units.temperature_unit`, always present. (`temperature_unit` property renamed to `native_temperature_unit`, old name deprecated to 2027.11, `climate/entity.py:267-280`; the values written to state are unchanged.)
- Consequence: daemon none (it takes the unit from get_config, `internal/ha/message.go:365-370`; same value). **Fixture change**: add `"temperature_unit": "°C"` to `climate.hall`, `climate.bedroom_ac`, `water_heater.boiler` in `testdata/ha/get_states.json` (get_config states °C).

**B3 — `homeassistant/expose_entity` result `{"changed_entity_ids": [...]}`** (the known lead)
- 2026.10.3 `homeassistant/exposed_entities.py:405-414` `send_result(msg["id"])`; 2026.11.3 `:430-449` returns `{"changed_entity_ids": [...]}`.
- Consequence: none. The daemon only sends `homeassistant/expose_entity/list` (`internal/ha/client.go:734`); the fake serves only the list (`hatest.go:278`); `hatest.SetExposed` (`hatest.go:557-569`) is a test helper, not a WS command. List handler unchanged (`:452-477`).

**B4 — `camera/capabilities` result gains `two_way_audio`**
- 2026.10.3 `CameraCapabilities(frontend_stream_types)` (`camera/__init__.py:131`, `:755`); 2026.11.3 `camera/entity.py:59-64` adds `two_way_audio: bool = False`, set at `:526-536` only with WEB_RTC + entity capability + preview flag.
- Consequence: none for code (the daemon never calls camera/capabilities); roadmap wording above. Optional by_design note if two-way talk is ever offered.

**No effect (checked)**
- WebSocket auth: revocation now goes through `conn.async_auth_revoked` (`websocket_api/auth.py:118`, `connection.py:148-162`); for a foreign revocation it still cancels the socket as before. Auth-phase message capped at 64 KiB (`websocket_api/http.py:430-431`, `http/const.py:66`); our auth message is tiny.
- `websocket_api/commands.py`: only new commands (subscribe_system_state, dismiss_system_state, explain_target) and line shifts; get_states/get_config/subscribe_events/unsubscribe_events/call_service/ping bodies unchanged.
- camera WebRTC: `camera/webrtc.py` changed only by an appended helper (`:375-387`) and one import line; offer/candidate/teardown lines keep their numbers. Camera proxy views unchanged (`camera/__init__.py:773-870` → `:326-423`). `http/auth.py` import-only (-1 line). `web_rtc` schema marks the credential secret (no output change).
- `config/entity_registry.py`: update-entity path only (enable on disabled device now allowed, `:243-284`); list unchanged. Device list includes child devices at both tags.
