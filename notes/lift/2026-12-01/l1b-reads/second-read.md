# L1b second reference read (Opus, Fable role) — go-ha2fabric lift/l1-core vs core 2026.11.3

Base 7fd99bc..HEAD (d83f32f). All line numbers below are at core tag 2026.11.3 unless stated.

## 1. Script mirror (get_states.json:2, entity_registry_list.json:2)

- **fix** `testdata/ha/get_states.json:2`: `script/__init__.py:590-610` is past the file's end (215 lines). The
  entity is in `script/entity.py`: `extra_state_attributes` is 276-290 (last_triggered, mode, current at
  282-284; max only when `supports_max`, last_action only when set) and `is_on` = `script.is_running` is 292-296.
  Replace `script/__init__.py:590-610 (last_triggered, mode, current; on only while it runs)` with
  `script/entity.py:276-296 (last_triggered, mode, current; on only while it runs)`.
  The keys' strings are `script/const.py:24-31` (ScriptEntityStateAttribute). You can add that cite if you want.
- The claim **holds**. last_triggered/mode/current are always present. `max` appears only for parallel/queued
  (`helpers/script.py:1661-1663`). `last_action` appears only once an action has run. The state is on only while
  the script runs. `helpers/script.py:120,127,136` (SINGLE, DEFAULT_SCRIPT_MODE, ATTR_CUR) holds.
- Fixture `script.markise_einfahren` **matches**: state off, `last_triggered: null, mode: single, current: 0`,
  no max/last_action, friendly_name = alias (`_attr_name = self.script.name`, entity.py:274).
- The other C2 cites in the same mirror text hold: automation/entity.py:91-97 (capability id), 305-324,
  scene/entity.py:20-26,34-36, homeassistant/scene.py:375-382.
- `entity_registry_list.json:2` `script/entity.py:253-254`: **holds** (comment + `self._attr_unique_id = key`).
  `homeassistant/scene.py:367-371` (unique_id = scene_config.id) and `automation/entity.py:303` hold.

## 2. entity_registry_list.json against as_partial_dict

- **holds**. The key set of all 34 entries equals `as_partial_dict` (entity_registry.py:403-425): 21 keys,
  none missing or extra, and `has_entity_name` is gone. It was there at 2026.10.3 (369-403).
- `next_name_part`: `_entity_next_name_part` (251-259) returns AREA when the entry has its own area_id, DEVICE
  when it has a device_id, else None. The property is at 339-341 and the dict key at 419. The enum is
  `helpers/registry.py:18-23`: area/device/parent_device. Every fixture entry has `area_id: null`, so "device"
  is right for entries with a device and null for the rest. The key is always present, never absent, and the
  fixture does the same. Optional: no fixture entry has its own area_id, so the "area" value is never exercised.
- `original_name` (398-402, 421) sends `original_name_unprefixed`, else `original_name`. The values are plausible
  as unprefixed: Temperature, Battery, Door, Restart on device entities. Device entities with null
  original_name are has_entity_name main features. Deviceless script/scene/automation carry their full name.
- Note, not a fix: the cameras have no device, a null original_name and friendly_name "Front door"/"Doorbell
  still". That combination is reachable only when the entity's live `name` differs from the registry's stored
  original_name (helpers/entity.py:1189-1205 passes the live name to `async_get_legacy_friendly_name`,
  entity_registry.py:634-660). The L1b-2 fallback covers exactly that case. A more typical fixture would
  carry `original_name: "Front door"`, but the label is the same either way.

## 3. New texts (by_design.md, adapt.go, message.go, changelog.md)

- by_design.md:90-93 (`:196-200`, `:1810-1858`, `:1699`): **holds** (see 5).
- by_design.md:104 `:398-402, :421`: **holds**. "empty for the device's main feature" holds: with a
  has_entity_name main feature, name is None, so original_name is null.
- by_design.md:114-116 `entity_registry.py:329-336` entity_name returns "": **holds** (332-336). The L1b-2
  rationale is sound: friendly_name comes from the live name (entity.py:1189-1209).
- by_design.md:33 label_registry 130-132, :148 media_player/services.py:168-182 (volume_set, volume_level),
  :164 camera/const.py:78-82, :198 camera/entity.py:513-536, :219-220 camera/entity.py:484-494 and
  web_rtc/__init__.py:99-113: **hold**.
- adapt.go: :43 device_registry 750-790, :112-114 entity_registry 393-425 and entity.py 1167-1212,
  :132-133 climate/entity.py:207-239 (temperature_unit at 214), water_heater/entity.py:105-160 and show_temp at
  :23 (water_heater/entity.py:23; climate's import is :21). The entityName comment (398-402, :421,
  entity.py:1189-1209) and :195 entity.py:1212, :201 light/entity.py:193-215 also hold. So do :208 light/const.py:116,
  :213 :152 VALID_BRIGHTNESS, :216 climate/const.py:119-141, :237 water_heater/entity.py:105-124,
  :252-253 const.py:313/:303, :266 light/entity.py:355-405 and light/const.py:111-116. **All hold.**
- message.go, re-pointed lines: auth.py:25-28, messages.py:63-65/107-109/81-104, commands.py:779-785,
  entity_registry 86-88, device_registry 79-81, label_registry 23-26/50-54, events.py:30-50/:46, http.py:157-184,
  core.py 1459-1474/2050-2076/132-145, entity_registry 196-214, 393-425, 427-440, 286-288, 289/:416,
  device_registry 750-790/574/678/575, core_config/unit_system, exposed_entities 454-477/:25 and
  commands.py:315-324 all **hold**. The new HasEntityName comment (key dropped at 2026.11) also **holds**.
- message.go, follow-on cites the diff left unchanged (stale at 2026.11.3) — **fix**:
  - message.go:252 `(:2051-2061, :2104)` → `(:2134-2144, :2194)`. new_entity_id is handled at 2134-2144 and
    `attr.evolve` is at 2194. The old lines now land in the `_async_update_entity` signature.
  - message.go:286 `a child device's entry (:739-755)` → `a child device's entry (:891-910)`.
    ChildDeviceEntry.dict_repr has no manufacturer/model/versions. 739-755 is now `is_composite_device`.
  - message.go:305 `:373-383` → `:536-544` (`_normalize_connections_validator`, mac format only). 373-383 is now
    `DeviceInfoError.__init__`.
  - message.go:311 `:616 in dict_repr` → `:777 in dict_repr`. Reference read A, row 20, already gave 777, but only
    `:412` was re-pointed.
  - (trivial) message.go:225 `:183-224`: line 224 is blank. `:183-223` would be exact, but the current range holds.
- changelog.md: the pin entry **holds**. The Fixed entry **holds**: 2026.11.3 dropped `has_entity_name` from
  the list. The old code then treated every entry as `HasEntityName=false` and fell back to friendly_name,
  which is "device + entity" (entity_registry.py:634-660 with parts DEVICE, ENTITY). That doubled the
  device name and named a main feature by its device name, before composition doubled it. The new code
  matches the description, and the pointer branch keeps the old rule for older versions.

## 4. Sample of re-pointed cites (17 checked)

All **hold**:
- lock/entity.py:63-83 (add_default_code), 228-245
- camera/__init__.py:335-391 (CameraView.get + CameraImageView), :347-357 (401/403), :359-361 (503), 202-211
- camera/webrtc.py:252-303, 333-348, 276-292, 325-339
- commands.py:295-312 (unsubscribe_events), 332-341 (blocking=True), 315-344, 418-434, 707-715, 190 (MATCH_ALL default)
- connection.py:332-352, 377-379, 384-386
- entity_registry.py:2681-2684 and label_registry.py:169-179
- device_registry.py:341-346 and entity_registry.py:203-209
- cover/services.py:58-70, :72-77
- vacuum/services.py:94-111, :106-111, :134-139
- climate/services.py:171-182, 219-224, 34-56, 114-131
- select/services.py:34-38
- valve/services.py:20-32
- media_player/services.py:96-107, 108-113, 114-125, 132-149, 168-182, 183-197
- water_heater/services.py:30-35, 53-70, 96-101, water_heater/entity.py:105-114, 316-337
- light/const.py:172 and config_validation.py:184 (positive_int)
- go2rtc/__init__.py:431 (`#video=h264`)
- camera/entity.py:506-509, 515-536

Small inconsistencies, both acceptable: camera/entity.py 513-536 (by_design, operations) vs 515-536
(roadmap), and http/auth.py 224-228 (operations.md:412) vs 225-229 (ha/camera.go:135).

The re-pointing scan also turned up stale cites that were never re-pointed. Each sits in a file stamped
2026.11.3, or is a bare `:NNN` the analyzer's CONT_RE does not join. **fix**:
- internal/ha/client.go:618 `SUBSCRIBE_ALLOWLIST needs an administrator, :194)` → `:199-205)`. The allowlist
  check is at 199-205; 194 is the handler's signature.
- internal/ha/hatest/hatest.go:358 `core.py Event._as_dict :1397-1412` → `:1459-1474`.
- internal/ha/hatest/camera.go:272 `(:784-787)` → `(:337-340)`. The unknown entity gets 404 when authenticated,
  else 401. 784-787 was the 2026.10.3 camera/__init__.py.
- internal/plan/plan.go:319-320 (carries no tag) `helpers/entity_registry.py:\n// 261-263), which a rename of the entity id keeps (:2051-2061, :2104),`
  → `helpers/entity_registry.py:\n// 286-288 at 2026.11.3), which a rename of the entity id keeps (:2134-2144, :2194),`

docs/reports/* and notes/* still carry the old numbers. Those are historical and stay as they are.

## 5. by_design.md:90/93

- `entity_registry.py:1810-1858`: **holds**. 1810-1811 are the decorators, 1812 is `def async_remove`, 1852-1857
  fires `entity_registry_updated` with action "remove" and 1858 schedules the save. `:196-200`
  (`_EventEntityRegistryUpdatedData_CreateRemove`) holds.
- `:1699`: **holds**. `entity_registry_id = deleted_entity.id` in async_get_or_create's deleted-entity restore
  (1685-1699), keyed by (domain, platform, unique_id).
