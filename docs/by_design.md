# By design

Where go-ha2fabric deliberately behaves differently from
[home-assistant-matter-hub](https://github.com/RiDDiX/home-assistant-matter-hub),
the helper reference for how a Home Assistant bridge behaves. Citations are
`file:line` at its commit `664575a`, paths under `packages/` (and
`packages/backend/src/` for `services/` and `matter/`). matter-hub is never a
reference for Matter behaviour; that is go-fabric's.

## Exposure model

matter-hub filters with matchers: sixteen types (pattern, regex, domain,
platform, entity and device labels and their regexes, a regex over all
fields, area, entity category, device and product name, manufacturer,
device class, and a deprecated `label`;
`common/src/home-assistant-filter.ts:1-19`), an include and an exclude list
and an `includeMode` of `any` or `all` (`:26-33`); an empty include list
matches everything (`services/bridges/bridge-registry.ts:1159-1171`), the
exclude list always combines with `any` (`:1172-1177`). go-ha2fabric starts
from Home Assistant's own Assist exposure and adds include and exclude by
entity id, glob and label: Assist ∪ include − exclude, with labels in both
lists (`internal/expose`). The installation's existing "Expose" setting is
the default answer, and the few lists cover what it does not; matcher
combinations stay out until an owner asks for one.

## Unresolved label names

matter-hub resolves a label value by name, case-insensitively, else makes a
slug of it (NFD, diacritics stripped, lower case, other runs to `_`, none
at either end; `services/bridges/matcher/matches-entity-filter.ts:255-271`)
and compares the slug with the label ids. go-ha2fabric uses an unresolved
value as a label id exactly as given (`expose.Labels.Resolve`) and warns: a
slug of a name is Home Assistant's id generation
(`homeassistant/helpers/label_registry.py:130-132` at 2026.12.2) only for a
label created under that name, so guessing it can match a different label.

## Label refresh

matter-hub polls the registries every 60 s by default
(`backend/src/commands/start/start-options-builder.ts:84-89`,
`services/home-assistant/home-assistant-registry.ts:100-131`); a label rename
that keeps the `label_id` does not enter its fingerprint (`:222-236`).
go-ha2fabric subscribes to `label_registry_updated` beside the entity and
device registry events (`homeassistant/helpers/label_registry.py:23-26`, in
the subscribe allow list `homeassistant/auth/permissions/events.py:46`) and
re-plans after a one-second debounce, renames included.

## Hidden entities

matter-hub excludes a hidden entity unless the `includeHiddenEntities`
feature flag is set (`services/bridges/bridge-registry.ts:1008-1012`).
go-ha2fabric never serves a hidden or disabled entity; not even a web UI
override does (`expose.Rule.Decide`). Hidden is the user's "not in the
UI", and a flag that undoes it is a second switch for the same choice.

## Unknown state

matter-hub keeps an entity reachable while its state is `unknown`
(`matter/behaviors/basic-information-server.ts:94-95`, reachable unless
`unavailable` or no state), and its entity behaviour treats `unknown` as not
available (`isAvailable`,
`matter/behaviors/home-assistant-entity-behavior.ts:44-49`), which each
cluster reads its own way. go-ha2fabric's reachability is the same since the
go-hamapping v0.11 lift, with one exception since v0.20: `unavailable` makes
an entity unreachable (`internal/adapt` `State`,
`homeassistant/const.py:303,313`), and the value `unknown` reaches
go-hamapping, which decides what each attribute makes of it: a nullable
attribute reads null (a lock's LockState, a cover's position, a valve's
CurrentState, a light's level, a measurement), an event forgets its last value, and every other
attribute keeps its last value (a switch, a light's OnOff or a climate keeps
what it served). This accepts a last value rather than an unreachable device:
reachability follows matter-hub's (Home Assistant still reports the entity),
and what a value means is go-hamapping's to decide per row, which an
unreachable `unknown` would hide.

The exception is a `binary_sensor`: its state is all it has, in an attribute
that cannot be null, so the last value would go on reading a door closed or an
alarm normal. go-hamapping makes it unreachable until the next known state.

## Removal grace

matter-hub keeps an endpoint for 300 s after its entity left the registry,
for 300 s after Home Assistant last came up, and until it has read a newer
registry snapshot (`ENDPOINT_REMOVAL_GRACE_MS`,
`services/bridges/bridge-endpoint-manager.ts:55-59`, `:968-999`); the
reason it gives is the stored endpoint number, which goes with the
endpoint, and with it the groups the controllers put the device in. An
entity its filter drops is closed at once and keeps its number for a later
re-inclusion (`:949-965`, its issues #468, #404). go-ha2fabric removes the
endpoint on the next sync, without a grace, and go-fabric keeps the
removed key's number for its re-add (`v0.12.1`, and `v0.13.0` keeps a
stored number until `Forget`), so an entity that comes back gets its
number again (`TestWebUI`). The exception is an entity deleted from the
entity registry (`entity_registry_updated` with action `remove`,
`homeassistant/helpers/entity_registry.py:196-200`, `:1824-1872` at
2026.12.2): the bridge calls go-fabric's `Forget` for its key on the next
sync, so a re-created entity — which Home Assistant gives its old registry
id (`:1703`) — gets a fresh number (`TestRemovedEntityIsForgotten`). A
disabled, hidden or merely unexposed entity keeps its number.

## The identity of an entity without a device

matter-hub keeps identities that survive a rename in a storage of its own,
`entity-identities`, a record per Home Assistant unique id (with platform and
domain) that holds the endpoint id and the entity id its UniqueID is derived
from, used behind the flag
`stableIdentity` (`services/storage/entity-identity-storage.ts:7-20`,
`services/bridges/identity-resolver.ts:39-62`). go-ha2fabric has neither. An
endpoint's stable key, from which go-fabric takes its number and its
UniqueID, holds only ids Home Assistant keeps at a rename: the device's and
the entity's registry ids, and for an entity without a device — a script, a
scene, a helper — its registry id twice. Versions up to 0.22.0 put the entity
id of the time into the key of such an entity. The stored key itself says
which entity it is for, by the registry id it ends in, so the bridge reads the
keys the node holds (go-fabric's `Aggregator.Retained`, `node/reserve.go:
526-577` at `v0.52.0`) and keeps such a key for the entity's life: no device
moves at the update, and none at a rename after it. Where renames under an
older version left several keys for one entity, the one with its present
entity id stays and the others are forgotten (`plan.OwnFrom`).

## Naming

matter-hub names a bridged device by a custom name, then the registry name, else
the registry's `original_name` (both behind `preferEntityRegistryName`), then
`friendly_name`, then the entity id, each cut to 32 bytes
(`matter/behaviors/basic-information-server.ts:41-48`). go-ha2fabric takes the
registry name, else the registry's `original_name`, which the list states
without the device name (`homeassistant/helpers/entity_registry.py:398-402,
:421` at 2026.12.2; empty for the device's main feature), else — without a
registry entry, or without a device and an `original_name` — `friendly_name`
(`internal/adapt` `entityName`), the web UI's rename over all of them, and
go-hamapping composes it with the device name (`device.ComposeNodeLabel`). Where
the list still carries `has_entity_name` (Home Assistant before 2026.11), the
rule of those versions holds: `original_name` with it, `friendly_name` without.

## Entity without a device or name

A registered entity without a device and with a null `original_name` has
no own name in Home Assistant: `RegistryEntry.entity_name` is then ""
(`homeassistant/helpers/entity_registry.py:329-336` at 2026.12.2).
go-ha2fabric takes its `friendly_name` instead, so the entity's own name
is never empty where no device stands for it. The node label does not
change by it: such an entity is grouped under a device of its own named
by its `friendly_name`, which go-hamapping takes for an empty name. What
changes is the name the description carries (a ModeSelect's description
among it), and with it the device's signature once. The case is rare:
Home Assistant states a `friendly_name` only for an entity with a name
(`homeassistant/helpers/entity.py:1209-1210` at 2026.12.2).

## Composition

matter-hub composes devices: user-defined composed entities
(`services/storage/entity-mapping-storage.ts:227-229`) and, by default,
humidity and pressure onto a temperature sensor and power and energy onto a
switch or light, the battery behind `autoBatteryMapping` or
`autoComposedDevices` (`services/bridges/bridge-registry.ts:308-313,
345-350, 446-451, 1038-1106`); with `autoComposedDevices` each becomes a
sub-endpoint of a composed device, without it a cluster on the main
entity's endpoint (`:315-325`). go-ha2fabric composes nothing:
go-hamapping's rows decide, one endpoint per mapped entity, with riders (a
battery) on the device's primary endpoint. The table is the one place a
device shape is decided.

## Where the selection lives

matter-hub stores a bridge's filter with the bridge in its own storage and
re-mounts the endpoints on a change
(`services/bridges/bridge-service.ts:318-330`,
`services/bridges/bridge.ts:399-403`). go-ha2fabric keeps its rule in the add-on
options and only the web UI's per-entity overrides in a file it owns,
`/data/selection.json`, each bound to the entity's registry entry so that it
follows a rename, written atomically beside the node's store, so the
add-on's backup holds both and, for the configured node, the options stay the
single place for the rule. A node the web UI creates has no options: its rule is
its selection alone (`selection-<key>.json`; `docs/operations.md`, Nodes).

## Volume as a level

A speaker's `volume_level` (0 to 1,
`homeassistant/components/media_player/services.py:168-182` at 2026.12.2)
is LevelControl's CurrentLevel 0 to 254 (go-fabric
`cluster/spec/levelcontrol/values.go:14-46` at v0.52.0, `LevelFromUnit` and
`UnitFromLevel`), as matter-hub maps it
(`matter/behaviors/speaker-level-control-server.ts:37-40, 55-59, 85-96,
165-166`). One difference: matter-hub sends `level / 254` as it is;
go-ha2fabric rounds the `volume_set` value to two places
(`internal/adapt/command.go`, the `volume_level` method), so a controller's
level 200 is `0.79` and not `0.7874015…`; a step of one level (0.39 %)
reaches Home Assistant as the nearest hundredth.

## Cameras behind an option

matter-hub exposes the cameras its camera plugin lists by entity id, a plugin it
calls experimental (`backend/src/plugins/builtin/camera/camera-plugin.ts:16-20,
28-29, 131-135`). go-ha2fabric maps every exposed camera with the `STREAM`
feature (`homeassistant/components/camera/const.py:78-82` at 2026.12.2;
`camera/` below is that directory) through go-hamapping's camera row, but only
with `CAMERA=true`, off by default: go-fabric's ecosystem gate keeps camera
clusters out of host devices until a live test with Apple Home has passed
(go-fabric `docs/guides/camera.md:761-776` at v0.52.0). The gate is go-fabric's
rule, and a default that breaks it would ship an unverified device type to every
user.

matter-hub bounds no WebRTC session of a camera: `provideOffer` mints an id and
appends the session to `currentSessions` with no count, per camera or per fabric
(`backend/src/plugins/builtin/camera/webrtc-provider-server.ts:25-35, 88-96,
295-317`), and its relay keeps every session in an unbounded map
(`webrtc-bridge.ts:90, 141, 216`); no session is refused or ended to make room
for another. go-ha2fabric holds a camera to 8 sessions, each one a Home
Assistant WebRTC session and a relay, and a fabric to 4 of them, through
go-fabric's camera kit: a fabric keeps `8 / fabrics holding sessions` of them,
at most 4; at a bound a new offer ends the offering fabric's own session without
signalling for a minute, or — when the camera is full and the offering fabric is
under its share — such a session of a fabric over its share; otherwise it is
answered RESOURCE_EXHAUSTED. One controller ecosystem can neither exhaust Home
Assistant's provider nor take another ecosystem's sessions within that
ecosystem's share.

## Signalling only

matter-hub runs two WebRTC peer connections per session, one to Home
Assistant and one to the controller, and forwards the media between them
(`backend/src/plugins/builtin/camera/webrtc-bridge.ts:114-123`). go-ha2fabric relays the signalling only:
the controller's offer goes to `camera/webrtc/offer`, Home Assistant's
answer and candidates go back through go-fabric's `camera.Provider`
signals, and the controller's peer connection is with Home Assistant's
provider itself (`camera/webrtc.py:264-273`). The stream declaration is
therefore nominal — no stream is encoded here, and the values are those of
go-hamapping's camera row and its caveat (`rows/camera.yaml` at v0.23.0) —
since Home Assistant names no codec, resolution or frame rate
(`camera/entity.py:513-536`). A relay without a media stack needs no
codec of its own and adds no hop to the stream. For the same reason a
controller cannot mute the microphone: Home Assistant has no command for it,
so the write of `MicrophoneMuted` true is refused rather than stored without
effect.

## SolicitOffer not served

matter-hub accepts `SolicitOffer`, answers with a deferred offer and starts a
session, but does not send that offer to the controller yet
(`backend/src/plugins/builtin/camera/webrtc-provider-server.ts:52-86`).
go-ha2fabric refuses it: Home Assistant's WebRTC API takes the client's offer
only (`camera/webrtc.py:252-258`), so the bridge has no offer of its own to
give. The refusal carries INVALID_IN_STATE, which go-fabric's kit answers as is
since `v0.15.6` (`cluster/camera/chime.go:271-279` at v0.52.0, `portError`,
`specserver.CarriesStatus`; go-fabric #356). chip's camera controller starts a
live view with `ProvideOffer`
(`examples/camera-controller/commands/liveview/LiveViewCommands.cpp:40` at
1dc3b69ed5e), which is served.

## ICE servers not relayed

matter-hub uses the controller's ICE servers on its own controller-side peer
(`backend/src/plugins/builtin/camera/webrtc-bridge.ts:417-445`). go-ha2fabric
has no peer and does not pass them on: Home Assistant's provider uses its own,
the configured ones and Home Assistant's STUN default
(`camera/entity.py:484-494`,
`homeassistant/components/web_rtc/__init__.py:99-113`). `camera/webrtc/offer`
takes only the entity and the SDP (`camera/webrtc.py:252-258`), so there is no
field to carry them.

## Start before Home Assistant answers

matter-hub's `runStart` awaits `this.refreshDevices()`
(`services/bridges/bridge.ts:283`) before `await this.server.start()`
(`:304`); when `!this.client.haRunning` or the registry is empty,
`refreshDevices` warns and returns without reconciling
(`services/bridges/bridge-endpoint-manager.ts:775-788`, matter-hub #438),
so `runStart` goes on to `server.start()`. When matter-hub itself starts,
no bridge starts before the first connection: the start handler loads the
Home Assistant client before `startAll`
(`backend/src/commands/start/start-handler.ts:118-121, 173`), and the
client's `initialize` waits for a connection and for Home Assistant's state
`RUNNING`, with a limit on either wait
(`services/home-assistant/home-assistant-client.ts:91-97, 151-193,
195-233`). A bridge started later, while Home Assistant is away, starts
with the endpoints it has. go-ha2fabric also applies its first batch before
the node's Start, and with Home Assistant away it does not start the node
at all: the node stays pending, offline, until its first list is applied,
however long that takes, and the web UI shows the reason
(`docs/operations.md`, Files, the start order): a node started without its
devices tells every re-established subscription that the bridge has none
(#99; go-fabric's cookbook "Embed in a daemon", §4 at `v0.52.0`). A Home
Assistant that is connected and not `RUNNING` is waited for in the same way,
at the start and after every reconnect, and without matter-hub's limit: what
it lists before then is not the installation. So is one in recovery mode,
which says `RUNNING` and lists empty registries (`homeassistant/
bootstrap.py:492-504`, `helpers/registry.py:91-98` at 2026.12.2). The devices
stay meanwhile, unreachable (`docs/operations.md`, What the daemon reads and
writes).
