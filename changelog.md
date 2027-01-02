# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Breaking

- **A container is `unhealthy` when the daemon does not answer, no longer while Home Assistant is away.** Both images ask the daemon on its local socket (`ha2fabric --live`); the plain image's is `/data/run/ha2fabric.sock`. Whoever read "unhealthy" as "Home Assistant away" runs `docker exec <container> /ha2fabric --health`. `--no-healthcheck` for a `WEB_LISTEN` on a specific address is no longer needed. In the add-on the **Watchdog** switch now acts on this check, and the manifest's `watchdog` URL is gone.
- **While Home Assistant is away, or back and not read again, a controller's command fails (`FAILURE`)** instead of being answered with success and dropped. A level of a light that is on, or of a speaker, still answers with success; the device shows Home Assistant's level again. Log: `bridge.command_refused`; the diagnostic report has the result `away`.
- `camera.session_ended` names every end of a live view with its reason and cause; `camera.session_lost` is gone.

### Added

- The status page warns of a node list that was damaged (`nodes_corrupt`), a store that no node has (`store_unlisted`), a passcode that was replaced (`passcode_replaced`) and a delete that did not end (`node_delete_unfinished`).
- `GET /healthz` names what does not run: `degraded` with one line for each node and listener.

### Changed

- **A taken port or an address that is not there yet no longer ends the daemon.** The node or the web UI is tried again, at most a minute apart, and the status page says why it waits; the other nodes run on. An error that does not pass by itself leaves only that node off, with what to do. The same holds for a node that a full disk kept from coming back after an erase.
- **Setting `LISTEN` (the add-on's `port`) to the port of a node created in the web UI moves that node to the next free port** instead of leaving one of the two offline. Its controllers find it there; a firewall rule for the old port needs the new one.
- A daemon whose local socket cannot be opened runs on with a warning, and the health check does not take it for dead.
- `nodes.json` is version 2 and has a last-good copy, `nodes.json.bak`. Files of earlier versions are read as they are. Version 0.22.0 reads the new file and runs every node in it, also one whose delete was not finished.
- A node created in the web UI has a random serial number, so two nodes of one name no longer share a UniqueID. Existing nodes keep their identity.
- A second daemon on the same store ends at once (`ha2fabric.in_use`) and changes no file; the lock is `<store>.daemon.lock`. `--dump-plan` changes no file.
- The last-good copy `selection.json.bak` is renewed at every start.
- Of an entity's waiting commands only the newest that sets the same value is sent: a slider's last position, an unlock instead of the lock before it. When 16 wait, the oldest that sets no value goes first.
- A camera gives each video or snapshot request that no allocated stream covers a stream of its own, at most eight of a kind; after that the request is answered `RESOURCE_EXHAUSTED`. A camera's repeated failure is logged as a warning once per reason.
- Planning a large installation costs memory in proportion to its entities, no longer to entities times devices.
- `bridge.synced` is logged at debug when a sync changed nothing; a state that does not decode is a warning once per entity.
- SIGHUP is an orderly stop. The documented `docker run` has a restart policy; `docs/operations.md`, As a service, has Compose, the update of a container, the owner a bind mount needs and a systemd unit. The start logs the store's whole path.

### Fixed

- **Home Assistant starting or in recovery mode no longer takes the devices away.** The bridge waits until Home Assistant runs; until then the devices stay and are unreachable, and a node that has not started waits. The log says `bridge.waiting`, the status page `ha_recovery_mode`, or `ha_starting` after five minutes.
- **A renamed script, scene or helper keeps its device.** An entity without a Home Assistant device became a new device when its entity id changed. Devices of earlier versions keep their number at the update; numbers that earlier renames left behind are freed.
- **A pattern such as `[!a]` in `INCLUDE` or `EXCLUDE` no longer stops the start.** It is read as before 0.22.0, matching `!` and `a`, and is a warning (`pattern_not_negated`) that names `[^a]`. This replaces the breaking change of 0.22.0.
- A damaged, emptied or missing `nodes.json` no longer switches off the nodes created in the web UI: it is read from its last-good copy, and the damaged file is set aside.
- A create, rename or delete of a node that a power failure or a kill cut short is finished at the next start. A node renamed while it was off gets its name when it starts, and an erased node keeps its new name.
- A data directory that cannot be written no longer ends the start over a damaged or leftover file of the selection or the node list.
- A device that comes to a running node has Home Assistant's state from the first moment; a closed door was an open one before its state followed.
- An entity whose first state comes after the sync gets its device with that state. One that is renamed while the bridge reads Home Assistant keeps its device.
- A change of an attribute the mapping does not read (a media player's buttons, a sensor's options) no longer replaces the device's endpoints.
- A `select` whose state names no option keeps its last mode; it was served as the first option.
- Stopping a cover no longer waits until the movement's service has returned.
- An unlock sent into a connection that no longer answers is not carried out later: a command with a time limit goes out only when Home Assistant answered within the last second, and a connection given up is reset. In the add-on the Supervisor's proxy is in between, and this does not reach behind it.
- Commands that still wait when a node stops are named in the log (`bridge.commands_unsent`).
- A live view whose connection is lost right after it began, or whose camera gets a new endpoint, ends for the controller too, and a silent Home Assistant does not hold the bridge meanwhile. Two controllers that asked a camera for videos that do not overlap left a stream that cannot exist; a stored one is dropped at the start.
- A node whose start go-fabric calls incomplete runs, with a warning, instead of ending the daemon.
- Deleting a node that does not stop holds neither the status pages nor the daemon's stop, and a hanging stop no longer keeps the add-on from writing its backup snapshots. An erase and the status page no longer wait for a selection being saved while Home Assistant does not answer.
- The selection page shows what was saved, also while Home Assistant is away. Overrides lost without a copy are reported at every start, not only the first. A refused token's warning says that the devices are unreachable.
- Add-on: the Supervisor not answering at once no longer ends the start or leaves it hanging; the web UI moves to the add-on's own address once the Supervisor names it.
- Add-on: an empty `label`, as saved before 0.8.0, starts again. `issue_url` empty or `off` turns the link off; removing the option never did.
- Errors of the web server itself are in the daemon's log (`web.server_error`), at most one line a minute of each kind.

## [0.22.0] - 2027-01-01

go-fabric v0.52.0, go-hamapping v0.21.0 and go-fabric-ui v0.37.0. Commands of
different entities no longer wait for each other, a choice in the web UI follows a
renamed entity, and the daemon keeps and restores its stores more strictly. The
store keeps its schema; `selection.json` is version 2.

### Added

- `make workflow-lint` and the CI job "workflow lint": actionlint and zizmor over the workflows. `make test-scripts`: the release gate against a stub.

### Changed

- A release is built only from a commit on `main` that passed every required check, and the images are pushed only after the GitHub release exists. Archives, SBOMs and images are built without write rights, then published as built.
- The add-on's daemon runs under an AppArmor profile of its own: it starts no other program, holds no capability and writes only under `/data`, its folder in `/run` and `/tmp`.
- Dependabot's updates of GitHub Actions and base images wait for a person; only patch updates of Go modules outside the family merge on their own.
- The images' build context leaves out local stores and environment files in every folder.
- `SUPERVISOR_TOKEN` stands in for `HA_TOKEN` only at the Supervisor's own address. An add-on environment with another
  `HA_URL` needs an `HA_TOKEN` and does not start without one.
- The web server closes a connection whose answer is not written within three minutes (event streams stay open), and
  bounds the open connections: 256 in all and 128 from one address, counted apart for loopback clients, and 16 and 4
  for clients `WEB_ALLOW` does not list. More are closed and logged (`web.connections_refused`).
- The hot backup copies, adopts and removes only the daemon's own stores: `STORE_PATH`, `ha2fabric.db` and
  `ha2fabric-*.db`. A foreign `*.db` or `*.snapshot` in the same directory is left alone; a `.snapshot` that an
  earlier version made of a foreign database stays there and can be deleted.
- `BACKUP_SOCKET` needs a directory that belongs to the daemon's user and that no one else may write; `/tmp` is
  refused, and so is a socket another daemon answers on. The daemon then runs without the hot backup. The add-on is
  not affected.
- `ha2fabric.backup.adopted` is logged at warn.
- **Breaking (API of the web UI):** an exposure item's `key` is the entity's registry entry id, or its entity id without an entry; the entity id is the field `entity_id`. A page loaded before a rename still means the same entity.
- The web UI's choices belong to the entity's registry entry and follow a rename of its entity id; an entity that takes the old entity id does not inherit an "on". `selection.json` is version 2; a file of version 1, its `.bak` and a restored backup are taken over at the first sync (`selection.taken_over`, `selection.no_registry_entry`). A daemon up to 0.21.0 reads the new file by the entity ids last seen.
- The commands of one entity run in order, those of different entities side by side: a service that hangs delays its own entity only. At most 16 commands per entity wait.
- An exclude label that can name several Home Assistant labels excludes by each of them (`bridge.label_ambiguous`); an `EXCLUDE` entry that matches no entity is a warning (`bridge.exclude_unmatched`). `INCLUDE` and `EXCLUDE` are read in either case. **Breaking:** a class negated with `!` (`[!a]`) is refused at start; write `[^a]`.
- A controller's write of a camera's `MicrophoneMuted` true is refused with CONSTRAINT_ERROR: the daemon cannot mute the camera.
- The reason a node is pending no longer carries the error's text; the log has it (`bridge.sync_failed`).
- go-fabric v0.52.0 (was v0.51.0). The daemon names the Matter version of its nodes, 1.6, as before; it is not a setting.
- go-hamapping v0.21.0 (was v0.20.0): the mapping takes the daemon's Matter version.
- go-fabric-ui v0.37.0 (was v0.35.0). "Sign out" ends a session with the admin secret; a tab that is signed in asks for
  the secret once more after the update. What only an administrator may read leaves the page when the right goes. The
  questions before a change name their target by name and id.
- The reason a node is pending is shown to administrators only, on the status page and in `GET /api/v1/nodes`.

### Fixed

- A light that a controller dims to off stays off where its colour temperature follows the level: the colour temperature
  was sent after the "off" and switched it on again.
- Web UI: wrong tries of the admin secret count for their source alone; a factory reset closes an open commissioning
  window and removes fabrics that join meanwhile; after a gap in the log stream the whole log is read again.
- A store that other users of the system could read — one created by a version before 0.5.2, copied or restored — is
  set to 0600 at the start, with its companions and its snapshot, and logged (`ha2fabric.store_mode_tightened`).
- A start that fails no longer deletes the snapshots of the last stop, and the snapshot beside a damaged store is
  kept as the copy to come back from (`ha2fabric.store_damaged`).
- The stop copies every store: a `STORE_PATH` not named `*.db`, a store that is a symbolic link, one with a journal
  left by a crash, and one whose node did not stop in time.
- Deleting a node removes its snapshot before its store, so a delete cut short does not bring the node back.
- The documented manual reset names the snapshots, which brought the old controllers back at the next start.
- `nodes.json` and `passcode.json` are written with their directory synced, and temporary files a killed write left
  are removed at the start.
- A refused `PASSCODE` or `ISSUE_URL` is no longer repeated in the error, and `-h` does not print `ISSUE_URL` from the
  environment.
- A command that waited too long is not sent any more (`bridge.command_expired`): 10 seconds for locks, covers, valves, buttons, scripts, scenes and automations, 30 seconds for the rest; locking, closing a valve and stopping a cover are always sent.
- A command reaches only the entity it was meant for: not one that took its entity id meanwhile, and none before Home Assistant was read again after an outage.
- Ten seconds after a call that succeeded the device takes Home Assistant's state once more, so a call without effect does not leave the controller's value standing.
- States that are too large altogether no longer keep every node offline: large attributes are left out, and in the add-on the states are read in parts (`ha.states_in_parts`, `ha.message_too_large`).
- A changed Assist exposure of an entity without a registry entry takes effect within 15 seconds.
- A state in another unit is never shown as a number of the earlier unit; an entity whose state is gone is unreachable at once; after a short outage with a failed read every endpoint is unreachable.
- An "off" from the web UI is kept for an entity that is disabled, hidden or without a state at that moment.
- A re-sync asked for while the bridge ends returns instead of waiting.
- Names, labels and areas of Home Assistant in the plan and the selection list carry no control characters.
- `selection.json` is written durably, its directory included; it and its `.bak` are set to 0600 at a start, and what a killed write left is removed.

## [0.21.0] - 2026-12-30

go-hamapping v0.20.0, go-fabric v0.51.0 and go-hamqtt v0.46.0. The store keeps
its schema.

### Changed

- go-fabric v0.51.0 (was v0.50.0). What it adds is for controllers.
- go-hamapping v0.20.0 (was v0.19.0) and go-hamqtt v0.46.0 (was v0.45.1):
  - A `binary_sensor` whose state is `unknown` is unreachable until its next
    known state. It went on showing the last value, a door as closed or an
    alarm as normal.
  - A cover, a valve and the level of a light or a speaker read null while the
    entity's state is `unknown`, unless the state carries a value.
  - A valve refuses to open for a limited time, because Home Assistant's
    `open_valve` takes no duration; the web UI shows it as partially mapped.
  - An air conditioner refuses a fan mode the entity does not list.
  - On and Off of a switch and a light reach Home Assistant also when an older
    state arrives at the same moment, or while the entity's state is not known.
  - A climate that names a mode it does not list keeps its temperatures.
- After a command that failed, the device takes Home Assistant's state twice, at
  once and half a second later, so an On or Off that failed at once does not
  stay on the device.

### Fixed

- `WEB_LISTEN` set to nothing turns the web UI off, as the documentation says
  and as `--web-listen ""` does. It opened the default address,
  `127.0.0.1:8099`.

## [0.20.0] - 2026-12-28

go-fabric v0.50.0 and go-fabric-ui v0.35.0. A node opens its pairing window on
request. The store keeps its schema.

### Changed

- **A node opens its pairing window on request.** An administrator opens it on
  the web UI's pairing page, which shows the codes; a node nobody is pairing
  accepts no pairing and is not announced. Before, the window was open for as
  long as no controller had paired. `WINDOW_WHILE_UNPAIRED=true` (the add-on's
  `window_while_unpaired`) brings that back, for a setup that pairs with the
  configured `PASSCODE`. A daemon whose web UI cannot open a window (no
  `WEB_ADMIN`, or no web UI) opens it by itself as before.
- go-fabric v0.50.0 (was v0.49.0) and go-fabric-ui v0.35.0 (was v0.34.0). The
  debug log's lines of a request and its answer share a `message_id`.
- `github.com/coder/websocket` v1.8.17 (was v1.8.16), go-hamqtt v0.45.1 (was
  v0.44.0) and go-ha-catalog v0.6.2 (was v0.6.1).

## [0.19.0] - 2026-12-27

go-fabric v0.49.0 and go-fabric-ui v0.34.0. The store keeps its schema.

### Changed

- go-fabric v0.49.0 (was v0.48.0) and go-fabric-ui v0.34.0 (was v0.33.0).
  Pairing: an iPhone's mDNS question that asks for a direct answer gets one; an
  iPhone was seen failing to pair without it. The country code a controller
  sends at commissioning is stored as the node's Location, until its last
  fabric is gone. After a restart the node takes up only the subscriptions it
  held when it stopped, no longer those a controller had ended. Which entities
  are exposed and what reaches Home Assistant is unchanged.

## [0.18.0] - 2026-12-26

go-fabric v0.48.0 and go-fabric-ui v0.33.0. The store keeps its schema.

### Changed

- go-fabric v0.48.0 (was v0.47.0). A controller's write of an access control
  entry whose fabric index is no number is refused; the index was replaced
  before. Which entities are exposed and what reaches Home Assistant is
  unchanged.
- go-fabric-ui v0.33.0 (was v0.32.0), built with newer versions of its libraries.

## [0.17.0] - 2026-12-24

go-fabric v0.47.0, go-fabric-ui v0.32.0 and go-hamapping v0.19.0. Which
entities are exposed and what reaches Home Assistant is unchanged.

**Take a backup before the update.** The store of each node moves to schema 13
at the first start, and 0.16.0 refuses to open it afterwards; the backup is the
only way back.

### Changed

- A failed pairing always counts as one attempt towards the limit that closes the
  pairing window, and a controller that asks just as the window opens is answered
  instead of refused after two seconds.
- When a controller is removed, its events and everything else kept for it are
  gone before another controller can take its place.
- A brightness step of 0 is refused, and so is a step or a move with a rate on a
  light whose level is not known; the light went to the end of its range.
- The web UI words the messages about compatibility and about finding the node on
  the network anew, and its pairing page says "pairing window" throughout.
- The reasons why a lock's opening and a camera without a live stream are not
  mapped are worded anew.
- The archive and the images carry the licence texts of the works they
  contain ([`THIRD-PARTY-NOTICES.md`](THIRD-PARTY-NOTICES.md)).
- go-fabric `v0.45.0` → `v0.47.0`, go-fabric-ui `v0.30.0` → `v0.32.0`,
  go-hamapping `v0.17.0` → `v0.19.0`.

### Fixed

- A light's countdown (OnTime) no longer runs late on a busy machine.

## [0.16.0] - 2026-12-20

go-fabric-ui v0.30.0. Open issue goes through the bug form, and the issue
title tells reports apart.

### Changed

- go-fabric-ui `v0.28.0` → `v0.30.0`: the issue title of a diagnostic
  report names kind, code or outcome, role, failed step, start date and id
  (go-fabric-ui#151), and `@thingfabric/fabric-ui/issue` exports the issue
  schema (go-fabric-ui#154). Contract unchanged (0.26.0), so the daemon's
  code is unchanged; every go-fabric-ui citation was compared between the
  tags and re-pinned (none moved).

### Fixed

- **Open issue** on a diagnostic report opens the bug form and puts the
  issue text into its new **Generated diagnostic report** field instead of
  a free body, which the shared issue guard closed as a bypass; the field
  stands in for the raw log and report uploads. The new default of
  `ISSUE_URL` (the add-on's `issue_url`) is
  `…/issues/new?template=bug_report.yml&title={title}&report={body}`; a
  configured value equal to the old default is read as the new one, since
  Home Assistant keeps an add-on's stored options.

## [0.15.0] - 2026-12-19

go-fabric v0.45.0, go-fabric-ui v0.28.0, go-hamapping v0.17.0. Host
callbacks take a context; the Diagnostics page saves the public JSON
report to attach to an issue.

### Changed

- go-fabric `v0.44.0` → `v0.45.0` and go-fabric-ui `v0.27.0` → `v0.28.0`:
  go-fabric's metrics carry the fabric index and the session type
  (go-fabric issue 824), and the report view downloads a report's public
  variant as JSON and saves it with an issue, whose text asks to attach
  it (go-fabric-ui#146). The daemon implements no metrics port, so its
  code is unchanged; every citation was compared between the tags and
  re-pinned (none moved).
- go-fabric `v0.41.1` → `v0.44.0`, go-fabric-ui `v0.24.1` → `v0.27.0`,
  go-hamapping `v0.16.0` → `v0.17.0`: host callbacks take a context
  first (go-fabric issue 811), and the daemon passes on the context it is
  handed. A controller's command reaches Home Assistant's `call_service`
  with the values of the controller's request (the node's handler
  values, a tracing span), while the command queue, not the answered
  request, still decides when the call is cancelled; a discarded command
  is logged with that context, the web UI's events are published with the
  sync's, and the Operation page's log stream and level change take the
  record's and the request's. What reaches Home Assistant and what a
  controller sees are unchanged. Every go-fabric citation is re-pinned:
  the cited ranges were compared between the tags and moved where their
  lines moved.

## [0.14.1] - 2026-12-16

A patch release: go-fabric v0.41.1 and go-fabric-ui v0.24.1.

### Fixed

- go-fabric `v0.41.1` (was `v0.41.0`): a data race in the start report's
  probes, which `go test -race` showed on macOS, and an IPv4 address with
  its port (`10.20.30.40:5580`) that a report's public variant left in
  free text; the address is now hashed and the port kept.
- go-fabric-ui `v0.24.1` (was `v0.24.0`): the web UI's contract parses
  under a strict OpenAPI loader, and a node's reports refuse an unknown
  endpoint or fabric the same way the report route does.

## [0.14.0] - 2026-12-15

A minor release: diagnostic reports with Home Assistant's side of a command, and the `issue_url` option; go-fabric v0.41.0, go-fabric-ui v0.24.0, go-hamapping v0.16.0.

### Added

- Diagnostic reports. The web UI's
  Diagnostics page lists each node's reports, runs a diagnosis on demand
  and downloads a report in full or in its public variant (go-fabric-ui
  `v0.24.0`). Every node's reports carry go-hamapping's mapping sections
  (command and composition: row, device type, clusters, verdict, the
  mapping's refusals) and the daemon's own: per entity the last Home
  Assistant calls a controller's commands became, with result, error and
  duration, and on a composition report the exposure counts and the build
  refusals (`docs/operations.md`, Diagnostic reports). A failed call is
  recorded by its class (Home Assistant's error code, `timeout`,
  `not-connected`, `no-service`), never by Home Assistant's message or the
  command's payload, which stay in the log.
- `ISSUE_URL` (`--issue-url`, the add-on's `issue_url`): where the web
  UI's "Open issue" files an issue with a report's public variant. Default
  this project's issue form; `off` (in the add-on: removing the option)
  offers only "Copy issue text".

### Changed

- go-fabric `v0.38.2` → `v0.41.0`, go-fabric-ui `v0.23.0` → `v0.24.0`,
  go-hamapping `v0.15.3` → `v0.16.0` (the diagnostic
  sections); github.com/oapi-codegen/runtime `v1.9.1` → `v1.10.0`
  (indirect, through go-fabric-ui). No break reaches the daemon: go-fabric's
  `bridge.OperationalResolver` change is not used here, and
  `fabricui.NodeSource`'s new report methods are served by
  `fabricui.NodeSwitch`. Every go-fabric and go-fabric-ui citation is
  re-pinned: the cited ranges were compared between the tags and moved
  where their lines moved.
- A node the web UI removes, or whose creation fails, also loses its
  store's `.lock` and `.pid` files: go-fabric v0.41.0 takes an instance
  lock on the store (`<store>.lock`, beside `<store>.pid`), and the lock
  file stays after the store closes.

## [0.13.3] - 2026-12-13

A patch release: go-hamapping v0.15.3.

### Changed

- go-hamapping `v0.15.2` → `v0.15.3`: a cover with none of `OPEN`, `CLOSE`
  and `SET_POSITION` (nor a tilt feature) refuses the controller's up/open,
  down/close and go-to-lift 0 % / 100 % with `INVALID_COMMAND` instead of
  a call Home Assistant rejects (go-hamapping changelog [0.15.3]). Covers
  with a lift or tilt feature are unchanged.

## [0.13.2] - 2026-12-13

A patch release: go-hamapping v0.15.2.

### Changed

- go-hamapping `v0.15.1` → `v0.15.2`: a cover that cannot do a lift end
  (`CLOSE` alone asked to open, `OPEN` alone asked to close) refuses it
  with `INVALID_COMMAND` instead of a call Home Assistant rejects, and a
  cover with `SET_POSITION` but without `OPEN` (`CLOSE`) opens (closes)
  with `set_cover_position` 100 (0) (go-hamapping changelog [0.15.2]).
  A cover with the open and close features is unchanged.

## [0.13.1] - 2026-12-13

A patch release: go-hamapping v0.15.1 and the Home Assistant core citations
re-read at 2026.12.2.

### Changed

- Home Assistant core citations re-read and pinned at 2026.12.2 (go-ha-catalog
  v0.6.1's snapshot).
- go-hamapping `v0.15.0` → `v0.15.1`: a cover with one tilt end and no
  `SET_TILT_POSITION` refuses the other end instead of a call Home
  Assistant rejects (go-hamapping changelog [0.15.1]): with `CLOSE_TILT`
  alone UpOrOpen, and with `OPEN_TILT` alone DownOrClose, is answered
  `INVALID_COMMAND` instead of `open_cover_tilt` / `close_cover_tilt`.
  A cover with `SET_TILT_POSITION`, or with both tilt features, is
  unchanged.

## [0.13.0] - 2026-12-13

A minor release: every node starts once its bridge has applied Home
Assistant's first list and stays pending until then (#101); hot add-on
backups (#104); the add-on's hardening — the Supervisor's Unix socket,
an AppArmor profile, the watchdog and a quiet stop (#105, #107, #72); a
cover's own tilt ends; and the libraries go-fabric v0.38.2, go-fabric-ui
v0.23.0, go-hamapping v0.15.0, go-hamqtt v0.44.0 and go-ha-catalog
v0.6.1.

### Added

- **Add-on:** its own AppArmor profile (`addon/apparmor.txt`, #72): s6-overlay,
  `run.sh` and the daemon, the host's network (UDP, TCP, mDNS multicast,
  netlink), the Supervisor's and the backup's Unix sockets, read of the
  image, writes under `/data` (and `/run`, `/tmp` for s6-overlay and
  bashio) only. Parsed, not yet enforced on a real Supervisor.
- **Add-on:** the Supervisor's watchdog (#72): `watchdog:
  "http://[HOST]:[PORT:8486]/livez"`. The new `GET /livez` answers `200`
  whenever the web server serves, independent of the Home Assistant
  connection, so an unreachable Home Assistant does not restart the
  add-on; `/healthz` keeps its meaning. In add-on mode both routes answer
  the Supervisor's probe — a client in `WEB_ALLOW` addressing the listener
  by its own IP address; stand-alone they stay loopback-only.
- **Add-on:** the daemon stays root inside the container, by decision:
  the Supervisor creates its API socket root-owned with mode `0600` and
  lets the mount decide who reaches it (supervisor
  `supervisor/api/sockets.py:79-80` at 35a0ef4), so a privilege drop would
  cut the add-on off from the Supervisor. Its hardening is the AppArmor
  profile and the watchdog (`addon/DOCS.md`, Access).

- **Hot add-on backups** (#104): a Home Assistant backup no longer stops
  the add-on, so a nightly backup costs the controllers no session and no
  subscription. The add-on is backed up `hot`: its pre-backup hook
  (`ha2fabric --backup snapshot`) asks the running daemon over the Unix
  socket `BACKUP_SOCKET` for a consistent snapshot of every store
  (go-fabric's `Node.SnapshotStore`, `<store>.snapshot`), the backup
  leaves the live stores out (`backup_exclude`), and the post-backup hook
  (`--backup remove`) deletes the snapshots. A start adopts a snapshot
  whose store is missing — the state a restore leaves — and removes one
  beside its live store; `SNAPSHOT_ON_STOP` copies the stores at the
  stop, since the Supervisor runs no hook for a stopped add-on; an erase
  and a node's deletion take the node's snapshot with its store
  (`docs/operations.md`, Hot backup).

### Changed

- **Start order** (#101): a node never goes online without Home
  Assistant's device list. The daemon builds every node and comes up at
  once — the web UI included, before any wait — and each node stays
  pending, offline, until its bridge applied Home Assistant's first list;
  its bridge's worker then starts it, so no batch runs beside the node's
  Start. There is no bound any more: with Home Assistant away a node stays
  pending for as long as it is away, instead of starting empty after two
  minutes and telling the controllers the bridge has no devices (#99).
  The status page and `GET /nodes` show `state: pending` with the reason
  (the token refused, Home Assistant not connected, its list not read,
  the read under way) and since when; the node's other routes answer `503
  node_pending`. An erase's come-back is pending when the erase returns;
  an erase of a pending node is refused. `/healthz` and `/livez` are
  unchanged.
- **Create** answers within `createWait` (10 s) as before, but a node
  still pending then is answered pending, never started without its
  list; a Start that fails within that time still rolls the Create back.
- A Start that fails once the first list is applied: the configured node
  ends the daemon with exit 1, as at a start before, only later; a
  registry node is listed not enabled with the new status warning
  `node_start_failed` (log `ha2fabric.node_start`); an erase's come-back
  keeps `node_erase_failed` (log `ha2fabric.node_lost`).
- New log lines `ha2fabric.node_pending` (info when a run begins, with
  its `reason`; warn once when it is still pending after two minutes) and
  `ha2fabric.node_started` (info, with `waited`).
- **Web UI:** go-fabric-ui `v0.22.0` → `v0.23.0`: a pending node (contract
  0.23.0) — `state`, `pending_reason` and `pending_since` in `GET
  /node/status` and `GET /nodes`, the problem code `node_pending`, the
  pages naming a pending node and offering no pairing codes for it.
- **Wire:** go-fabric `v0.38.0` → `v0.38.2`: in v0.38.1 a SQLite
  transaction takes the write lock at its begin (go-fabric#778); v0.38.2
  fixes `controller.Pair` (go-fabric issue 778), which the daemon does not
  link — only its tests' controller does.
- **Add-on:** the daemon reaches the Supervisor over its Unix socket
  (`SUPERVISOR_SOCKET`) when the Supervisor mounts one (#107): the
  WebSocket proxy to Home Assistant, the camera proxy, `GET /info` and
  `GET /addons/self/info` go over the socket, which identifies the add-on
  without a token. Add-on mode is detected by that socket, with
  `SUPERVISOR_TOKEN` as the fallback, so the add-on keeps working once the
  Supervisor stops injecting the token for the deprecated TCP API. Without
  the socket the TCP path stays as before. The client also accepts a
  WebSocket that answers `auth_ok` at once, without asking for a token.
- **Wire:** go-fabric `v0.37.0` → `v0.38.0`. Among its
  changes a controller can see: an InvokeRequest whose command path lacks
  its cluster or its command is answered InvalidAction instead of FAILURE.
- go-hamapping `v0.13.1` → `v0.14.0`: the library's rows on go-fabric's
  typed nullable patches.
- go-hamapping `v0.14.0` → `v0.15.0`, go-hamqtt `v0.43.0` → `v0.44.0`,
  go-ha-catalog `v0.6.0` → `v0.6.1` (go-ha-catalog's Home Assistant
  snapshot 2026.12.2).
- **Cover tilt:** a cover with its own tilt ends — the state attributes
  `open_tilt_position`, `closed_tilt_positions`, `tilt_start_angle` and
  `tilt_end_angle` — folds its tilt onto Matter's one axis by those ends,
  per go-hamapping v0.15.0 (its `docs/by_design.md`, "A two-sided tilt
  folds onto one axis"): the daemon passes the four attributes unchanged
  into the entity's description, and go-hamapping checks them. A cover
  open at 50 and closed at 0 and at 100 reports Home Assistant's tilt 25
  and 75 as half closed (5000) and 50 as open (0). A cover without them
  keeps the default ends: the tilt maps as before, 100 − position. A value
  go-hamapping refuses (no integer, out of range) leaves the tilt position
  unset and a tilt command refused (go-hamapping's
  `TestCoverTiltRefusedEnds`).
- **Cover tilt commands** (go-hamapping v0.15.0): a tilt-only cover with
  OPEN_TILT and CLOSE_TILT answers a controller's UpOrOpen with
  `open_cover_tilt` and DownOrClose with `close_cover_tilt`, where it
  called `set_cover_tilt_position` with 100 and 0 before.
- **Web UI:** go-fabric-ui `v0.21.0` → `v0.22.0`: the surface report's
  level origin, decision reasons and element changes are structured objects in
  `GET /node/surface`, `GET /nodes/{node}/surface`, the endpoint
  decisions and the status's `surface`, and the pages render them from
  their codes. A script that read those fields as text reads
  `level_origin.kind`, `reason.code` and the `before`/`after` objects.
- The camera host takes and passes WebRTC end reasons as go-fabric's
  `WebRTCEndReasonEnum` (#103) and reaches the camera's
  WebRtcTransportProvider through its typed server's `Host` instead of
  asserting the kit server's type. No behaviour
  change.
- The end-to-end tests invoke a command with the endpoint and the
  request that names it; `client.CommandAt` is gone (#106).
- The camera host refuses `SolicitOffer` with go-fabric's
  `contract.StatusInvalidInState` instead of a constant of its own, and the
  end-to-end tests subscribe with `client.SubscribeRequest` (go-fabric: one IM status type, `client.SubscribePaths`
  removed). No behaviour change.

### Removed

- The start's bound of two minutes, the log line `ha2fabric.start_unsynced`
  and the status warning `start_unsynced` (#101): the state they named, a
  node started without its devices, no longer occurs.

### Fixed

- **Add-on:** stopping the add-on no longer logs `sh: invalid number '--'`
  (#105). s6-overlay's signal forwarder passed `--` to busybox's `kill`,
  which refuses it there; the stop itself worked. The image drops the `--`,
  and its build fails if the forwarder changes shape.

## [0.12.0] - 2026-12-11

A fix release for #99: every node starts only after its bridge has applied
the first batch of devices from Home Assistant, so a controller's stored
subscription is re-established over the bridged devices and not over an
empty bridge. With it, the libraries of 0.11.0 return, with go-hamqtt and
go-ha-catalog lifted as well. The store's schema is unchanged since 0.7.0.

### Fixed

- A start no longer tells the paired controllers that the bridge has no
  devices (#99, the known issue of 0.11.1, also in 0.10.0 and 0.11.0):
  the node's start re-establishes their stored subscriptions, and each
  one's first report lists the endpoints present at that moment
  (go-fabric's cookbook "Embed in a daemon", §4 at commit `c07b56ac2`).
  The daemon now connects to Home Assistant first, and each node — the
  configured one, the registry's, a node created in the web UI and one
  coming back after an erase — starts after its bridge's first sync. The
  wait is bounded: one deadline of two minutes for every node at the
  daemon's start, 10 seconds for a node created in the web UI, the rest
  of the erase's 30 seconds for a come-back. When it runs out, the node
  starts without devices, logs `ha2fabric.start_unsynced` and shows the
  status warning `start_unsynced`, and the devices follow once Home
  Assistant answers; for that start the issue recurs. The web UI comes
  up after the nodes have started (`docs/operations.md`, Files).

### Changed

- **Wire:** go-hamapping `v0.12.1` → `v0.13.1` with go-fabric `v0.36.0` →
  `v0.37.0`, as in 0.11.0: a bridged device's BridgedDeviceBasicInformation
  ProductName is the Home Assistant device's `model`, else its
  `model_id`, cut to 32 bytes, and ProductLabel, VendorID and ProductID
  are no longer served on a bridged endpoint. A controller that cached the
  old values shows the new ones after its next read of the bridge.
- go-fabric-ui `v0.20.0` → `v0.21.0`, as in 0.11.0.
- go-hamqtt `v0.42.0` → `v0.43.0` (an opt-in shared device for discovery
  bundles, which this daemon does not use).
- go-ha-catalog `v0.5.0` → `v0.6.0` (accessors that return copies, renamed
  PM4 device classes, schema groups; none of the changed identifiers is
  used here).

## [0.11.1] - 2026-12-10

A rollback release: the libraries of 0.10.0 again, built with Go 1.27.5.
With 0.11.0, Apple Home showed every bridged device with only its
Accessory Information service and no function (#99; go-fabric#754). The
store's schema is unchanged since 0.7.0.

### Changed

- **Wire:** go-hamapping `v0.13.1` → `v0.12.1`, go-fabric `v0.37.0` →
  `v0.36.0` and go-fabric-ui `v0.21.0` → `v0.20.0`, as in 0.10.0. A
  bridged device's BridgedDeviceBasicInformation serves the VendorID,
  ProductID and ProductLabel of 0.10.0 again, and its ProductName is
  derived as in 0.10.0. The citations are those of 0.10.0 again. Go stays
  at 1.27.5.

### Known issues

- On every start the node re-establishes a controller's stored
  subscription before the first sync with Home Assistant has added the
  bridged devices, so the controller is told briefly that the bridge has
  none (go-fabric#754). Apple Home may then add them again as new
  accessories, without their rooms. This is also the case in 0.10.0 and
  0.11.0.

## [0.11.0] - 2026-12-10

A library release with one change a controller sees: go-hamapping
`v0.13.1`, go-fabric `v0.37.0` and go-fabric-ui `v0.21.0`, built with Go
1.27.5. A bridged device's BridgedDeviceBasicInformation names the Home
Assistant device's model as its ProductName and no longer carries names
derived from the device's address or the bridge's own vendor and product
ids. The store's schema is unchanged since 0.7.0.

### Changed

- **Wire:** go-hamapping `v0.12.1` → `v0.13.1` with go-fabric `v0.36.0` →
  `v0.37.0`. A bridged device's BridgedDeviceBasicInformation ProductName
  is the Home Assistant device's `model`, else its `model_id`, cut to 32
  bytes; a device with neither has none. VendorName stays the device's
  manufacturer. go-fabric no longer serves a ProductName or ProductLabel
  derived from the device's address, nor the bridge node's VendorName,
  VendorID or ProductID, on a bridged endpoint: ProductLabel, VendorID and
  ProductID are no longer served there. A controller that cached the old
  values shows the new ones after its next read of the bridge. The
  bridge's own BasicInformation (endpoint 0) is unchanged. go-hamapping
  groups a device's endpoints by an opaque device key in place of the
  addresses go-fabric removed; nothing in this daemon read them.
- go-fabric `v0.37.0` also persists the nonvolatile attributes of the
  servers a node builds (a light's OnOff, level and colour, a cover's
  positions, among others); the first sync with Home Assistant after a
  start sets the current state as before. go-hamapping `v0.13.1` states
  a cover's tilt position as unknown (null) when the cover no longer
  reports SET_TILT_POSITION, so a re-planned cover does not serve the
  stored tilt of its earlier feature set. No other
  break of `v0.37.0` reaches this daemon's code; the citations of
  go-fabric and go-hamapping are read again and re-pinned at the new
  versions.
- go-fabric-ui `v0.20.0` → `v0.21.0`: its controller pages keep the found
  updates server-side and rename a controller node. The bridge serves the
  node pages only, so neither is used here; no route or setting of the
  bridge changes.
- Go 1.27.4 → 1.27.5 (`go.mod`, the workflows, the images' build stage).

## [0.10.0] - 2026-12-08

A library release: go-hamapping `v0.12.1`, go-fabric `v0.36.0` and
go-fabric-ui `v0.20.0`. The Matter identifiers are typed across the three;
what Home Assistant, a controller and the web UI see is unchanged. The
release archives and the image are built for linux/amd64 and linux/arm64
only.

### Changed

- go-fabric-ui `v0.18.2`: the page's Origin check refuses an `Origin`
  that carries `?`, `#`, `%` or a byte outside printable ASCII
  (go-fabric-ui#105). No browser sends one; no route or setting changes.
- go-fabric `v0.34.0` → `v0.36.0` (over `v0.35.0`). The Matter
  identifiers are typed (`datatype`): the configured vendor id is a
  `datatype.VendorID`, the plan's `Verdict.DeviceType` (now 32 bits) and
  `Endpoint` are `datatype` types — the web UI's JSON numbers are
  unchanged. go-fabric's eligibility aliases are gone, so the plan reads
  `contract.EligibilityVerdict`. The node's configuration takes go-fabric's
  sealed variants: the store is a `node.StorePath`, the mDNS responder a
  `node.MDNSResponder` with the configured interfaces. The camera's ICE
  candidates are `webrtctransportprovider.ICECandidateStruct`.
  `internal/arch` admits `datatype` beside the facade. The citations are
  read again and re-pinned at the new versions. What Home Assistant and a
  controller see is unchanged.
- go-fabric-ui `v0.18.2` → `v0.20.0`: its Go API takes the typed
  identifiers (`NodeConfigView.VendorID`); the controller family's Updates
  tab and live transfer progress (0.19.0, 0.20.0) are not used here. No
  route or setting of the bridge changes.
- go-hamapping `v0.11.2` → `v0.12.1`: go-hamapping follows go-fabric
  `v0.36.0`; its `Verdict` embeds `contract.EligibilityVerdict`. What
  reaches Home Assistant is unchanged.

## [0.9.0] - 2026-12-05

A library release: go-hamapping `v0.11.2`, go-fabric `v0.34.0` and
go-fabric-ui `v0.18.1`. The store's schema is unchanged since 0.7.0
(go-fabric `v0.31.0` to `v0.34.0` add no migration). The release archives
and the image are built for linux/amd64 and linux/arm64 only.

### Changed

- go-hamapping `v0.11.1` → `v0.11.2` and go-fabric `v0.31.0` → `v0.32.0`.
  go-fabric reports the OnOff switch a LevelControl "with On/Off" command
  makes as a command's (thingfabric/go-fabric#658), so go-hamapping drops
  its workaround for it; what reaches Home Assistant is unchanged (a level
  command "with On/Off" to the minimum still turns the light off there).
  go-fabric's `WindowSnapshot` gains `Generation` (go-fabric #657), unused here.
- go-fabric `v0.32.0` → `v0.34.0` and go-fabric-ui `v0.16.1` → `v0.18.1`.
  No deprecated go-fabric identifier was in use, so v0.34.0's removals
  change nothing here; the citations are read again at the new versions.
  What a bridge sees: a host's attribute set is one commit, so a
  controller hears one change and one DataVersion step per set
  (thingfabric/go-fabric#695); the batch of a large sync is linear
  (thingfabric/go-fabric#694); releasing an endpoint-number reservation deletes its store
  rows instead of keeping an empty one, read as before, so the store
  needs no migration; an abandoned CASE handshake ends about 44 s after
  its Sigma2's acknowledgement instead of 60–75 s after its Sigma1
  (thingfabric/go-fabric#692). go-fabric-ui's new options (`AdminSecret`,
  `HostSecrets`, `ReplaceOwnWindow`) are opt-in and not used.
- No 32-bit builds any more: the release archives and the image are built
  for linux/amd64 and linux/arm64 only, like the add-on since 0.7.0.

## [0.8.0] - 2026-12-02

The lift wave after the library reviews: go-hamapping `v0.11.1`, go-hamqtt
`v0.42.0`, go-ha-catalog `v0.5.0`, go-fabric `v0.31.0` and go-fabric-ui
`v0.16.1`, the Home Assistant reference `home-assistant/core` 2026.11.3 with
the entity names Home Assistant 2026.11 needs, and the fixes of the
project's own review. The store's schema is unchanged since 0.7.0 (go-fabric
`v0.26.0` to `v0.31.0` add no migration). The add-on is built for amd64 and
aarch64 only (see Removed).

### Added

- The licence and notice texts of everything linked into the daemon —
  each Go module's, Go's own, go-fabric's `NOTICE` with matter.js's, the
  npm licences of go-fabric-ui's web bundle — in a generated `licenses/`
  tree, shipped in the release archives and in both images under
  `/usr/share/doc/go-ha2fabric/`; CI fails when it is stale.
- Release archives and both images carry a build provenance and an SBOM
  (CycloneDX) attestation, checkable with `gh attestation verify`; the
  archives' SBOM is also a release asset.
- `ha2fabric --health` and the plain image's `HEALTHCHECK`
  (`--interval=30s --timeout=5s --start-period=30s --retries=3`, exec
  form): the probe asks the daemon's new `GET /healthz` on `WEB_LISTEN`'s
  port from loopback and exits 0 while Home Assistant is connected, 1
  otherwise; it needs no `HA_URL` or token and prints no address or
  configuration value. `GET /healthz` answers loopback clients only, ahead
  of `WEB_ALLOW`: `200 ok` or `503 unavailable`. Not performable with the
  web UI off, with `WEB_LISTEN` on a specific non-loopback address (run
  the container with `--no-healthcheck`) and in the add-on (#71).
- `SECURITY.md`: report a vulnerability privately through GitHub's
  private vulnerability reporting.

### Changed

- A cover without STOP answers a controller's StopMotion with
  INVALID_COMMAND instead of success; it still calls nothing in Home
  Assistant (go-hamapping `v0.11.1`: a command that cannot be handed on is
  refused).
- **An entity whose state is `unknown` stays reachable**: its nullable
  attributes read null (a lock's LockState, a measurement), an event
  forgets its last value, other attributes keep their last value (a
  switch, a light, a cover, a climate); only `unavailable` makes it
  unreachable, as in matter-hub. Until now `unknown` made the device not
  responding.
- A water heater's `set_temperature` is clamped to the entity's `min_temp`
  and `max_temp` attributes, which Home Assistant does not check itself;
  without them the temperature is sent as it came.
- go-hamapping `v0.10.0` → `v0.11.1` (go-hamapping's changelog 0.11.0 and
  0.11.1), with go-hamqtt `v0.41.0` → `v0.42.0`, go-ha-catalog `v0.4.0` →
  `v0.5.0` and, through them, go-mqtt `v1.9.0` (not linked). What a
  controller sees: a command or write that a row cannot hand on to Home
  Assistant is refused (INVALID_COMMAND or CONSTRAINT_ERROR) instead of
  answered success; a thermostat setpoint write outside the limits is
  refused before it reaches Home Assistant; a fan's FanMode On and Smart
  read back the resolved mode (High, Auto); a carbon dioxide, PM2.5 or
  PM10 sensor reports its air quality; a lock whose state is no lock state
  reports LockState null; RGB lights take a colour temperature; a speaker
  without `VOLUME_SET` shows its volume and refuses LevelControl commands
  (new rows `media_player/speaker_fixed_volume`,
  `…/speaker_mute_fixed_volume`).
- go-fabric `v0.28.0` → `v0.31.0` (go-fabric's changelog 0.29.0–0.31.0):
  an InvokeRequest or WriteRequest without the SuppressResponse or
  TimedRequest flag is no longer refused (matter.js #5047); a camera's End
  queue for refused SolicitOffers and evicted sessions is bounded per
  fabric; a bridge's Stop ends a running Identify countdown. go-fabric-ui
  `v0.16.0` → `v0.16.1`. Indirect: `golang.org/x/net` `v0.63.0`,
  `golang.org/x/sys` `v0.50.0`, `modernc.org/sqlite` `v1.63.0` with
  `modernc.org/libc` `v1.80.1`.
- `make licenses` is an allow-list (Apache-2.0, MIT, BSD-2-Clause,
  BSD-3-Clause, ISC) instead of a deny-list, so a licence go-licenses
  cannot classify fails too; `modernc.org/mathutil` (BSD-3-Clause, not
  classified by its wording) is ignored by name (as go-hamapping).
- go-hamapping `v0.9.0` → `v0.10.0`: the camera row passes the host's
  eviction at the session bounds (`WebRTCSessionEviction`, see Cameras
  below); nothing else changes for a controller.
- go-hamapping `v0.8.0` → `v0.9.0`. What a controller sees:
  - A cover without a position (no SET_POSITION) now reports its position
    from its state (closed 100 %, open 0 %) and serves GoToLiftPercentage
    0 % and 100 % only; a position between is refused with FAILURE instead
    of closing the cover. A tilting cover without SET_TILT_POSITION does
    the same for its tilt. **The FeatureMap of such a cover changes once on
    upgrade** (PositionAwareLift, PositionAwareTilt).
  - A cover that can stop its tilt but has no stop (STOP_TILT without STOP)
    now stops on StopMotion (`cover.stop_cover_tilt`) instead of answering
    success and doing nothing.
  - A thermostat in heat/cool gets its range as one
    `climate.set_temperature` with both bounds, the pair it holds after its
    deadband adjustment; the bridge no longer completes one bound from the
    one it sent before.
  - A climate or water heater without `min_temp` / `max_temp` gets Home
    Assistant's own default bounds; one whose bounds go-fabric cannot
    build is unmappable with a reason instead of failing at the node.
  - The primary endpoint of a device is its entity with the smallest
    stable key, whatever the order Home Assistant lists them in. **A
    battery can move once to another endpoint on upgrade.**
  - When go-fabric refuses an endpoint, only the entity whose declarations
    it refused is left out (go-hamapping's `BuildError.Owner`); the primary
    and the other riders stay. `bridge.build_refused` names it as
    `entity` and the endpoint as `endpoint` (was `riders`).
- go-fabric `v0.26.0` → `v0.27.0`.
- go-fabric `v0.27.0` → `v0.28.0` (go-fabric's changelog 0.28.0): an
  attribute value, event or command response whose encoding fails is
  answered FAILURE for its own path instead of failing the whole read or
  subscription; a reassembly that failed after a sync is redone by the
  next sync, and until then the endpoints before stay served.
- go-fabric-ui `v0.14.1` → `v0.16.0`: the node page's "not in effect"
  notice clears only on `endpoints_changed`, which the bridge publishes
  once a sync whose batch go-fabric applied in full follows the syncs that
  changed the endpoints (see Fixed). The controller routes' status
  changes of 0.15.0 and 0.16.0 do not reach this daemon, which serves no
  controller.
- `github.com/oapi-codegen/runtime` `v1.9.0` → `v1.9.1` (indirect, with
  go-fabric-ui).
- Development tools: golangci-lint `v2.14.0` → `v2.15.0`, govulncheck
  `v1.8.0` → `v1.10.0`.
- Cameras: the WebRTC session bounds and their eviction are go-fabric's
  camera kit's, which the daemon hands them (#83). A camera
  holds at most 8 sessions and a fabric at most 4; a fabric keeps
  `8 / fabrics holding sessions` of them, at most 4. At a bound a new offer
  ends the offering fabric's own session without signalling for a minute,
  or — when the camera is full and the offering fabric is under its share —
  such a session of a fabric over its share; otherwise it is answered
  RESOURCE_EXHAUSTED. Two ecosystems never end each other's sessions; **a
  session beyond a fabric's share can be ended for another fabric**, so a
  third ecosystem's offers bring the camera to 3, 3 and 2. Idle is
  signalling in either direction. The ended session's controller gets `End`
  with OutOfResources instead of reason 12, and the log line is
  `camera.session_ended` with its reason; `camera.session_evicted` is no
  longer logged. A controller's SolicitOffer, which the daemon does not
  serve, can at a bound end a session as an offer does.
- Dependencies moved to their vanity import paths: `sukramj.dev/go-ha-catalog` v0.4.0, `sukramj.dev/go-hamapping` v0.8.0 (now v0.10.0, above), `sukramj.dev/go-hamqtt` v0.41.0.
- Add-on: the web UI binds to the address the Supervisor gives the add-on
  (the Supervisor network's gateway, where the Ingress proxy connects),
  read at start; when it cannot be read, every interface as before, with
  the warning `ha2fabric.web_listen`. The client filter is unchanged.
- Add-on: the `label` option is `str(1,32)` in the schema, so the
  Supervisor's options form refuses an empty or a longer label.
- Base images are pinned by digest: the add-on's Home Assistant base
  `3.24-2026.11.1` instead of `latest`; a local add-on build takes
  `BUILD_ARCH`, not `BUILD_FROM`.
- Images and archives are published only for a tag on `main`; there is no
  manual image build any more (a published image is never rebuilt, a base
  update ships as a patch release), and `:latest` moves only with the
  newest release.
- The image's build no longer names a BuildKit frontend
  (`# syntax=docker/dockerfile:1`, an unpinned image the build ran); CI
  refuses one not pinned by digest, and holds the Go
  version of `go.mod`, both Dockerfiles and every workflow together.
- The Home Assistant reference is `home-assistant/core` 2026.11.3 (was
  2026.10.3): every citation of it in the code, the fixtures and the docs
  is checked against that tag.

### Removed

- **The add-on for armv7.** Home Assistant publishes no armv7 base image
  after `3.22-2025.11.1`, so the add-on is built for amd64 and aarch64
  only; an armv7 installation keeps 0.7.0. The release archives and the
  plain image still cover linux/arm/v7.

### Fixed

- **Entity names against Home Assistant 2026.11**, whose entity registry
  list no longer carries `has_entity_name`: an entity of a device is
  named by its own name again instead of Home Assistant's friendly name,
  so it is labelled "Device (Entity)" as before, and a ModeSelect's
  description loses the device prefix. On the first sync after Home
  Assistant moves to 2026.11 the devices whose label changes are replaced
  once (endpoint numbers are kept, nothing is commissioned again); this
  also covers entities Home Assistant's own migration renamed by dropping
  the device prefix from a user-set name. Older Home Assistant versions
  keep their names.
- An event entity (a remote, a doorbell) whose timestamp moved while Home
  Assistant was away no longer fires a late press after the reconnect:
  the outage reaches each served entity as Home Assistant's `unavailable`
  state through go-hamapping, which forgets the event's last value, so the
  first state after the reconnect is only the new baseline, also after a
  reconnect quicker than the bridge marked the outage. A
  controller's command that fails while Home Assistant is away no longer
  makes its device reachable again with the state from before the outage.
  While Home Assistant is away, a riding entity's measurement (a
  battery, a temperature on another entity's endpoint) reads null, as when
  Home Assistant reports that entity unavailable.
- `endpoints_changed` is no longer published after a sync whose batch
  go-fabric refused in part or whose reassembly failed, so the web UI's
  "not in effect" notice stays until a sync applied everything; the change
  is owed and published by the first sync whose batch returned nil, also
  when that sync's own diff is empty. While every sync fails — an endpoint
  go-fabric keeps refusing, a store that keeps failing — the notice stays,
  as an apply through the page answers; the status page shows
  `sync_error`.
- A Forget whose erasure go-fabric skipped (its typed batch error names the
  call) is made again at the next sync instead of being taken as done;
  until its erasure ran, go-fabric keeps what it stored for the key, the
  endpoint number included.
- Add-on: the daemon gets the stop signal itself
  (`S6_CMD_RECEIVE_SIGNALS=1`), so a stop has the daemon's 25 s budget —
  an erase finishes, the nodes and camera sessions end in order — instead
  of s6-overlay's 3 s before it kills the daemon.
- A Home Assistant reply that is not a result with `success` fails its
  command instead of passing as a success.
- A device whose replacement go-fabric refuses keeps its state,
  reachability and commands on the endpoint still served, until a later
  sync applies it.
- Deleting a node that does not stop is refused (500) and keeps its record
  and files for a second Delete, instead of leaving the node running
  unlisted; the node has left its fabrics already.
- A node create whose record cannot be written stops the started node
  within the stop budget; a node that does not stop keeps its files and
  is stopped with the daemon. An erase stops
  a node an earlier failed erase kept before it resets the current one.
- The web UI's selection shows why an exposed camera is not served while
  the camera option is off, and why an entity whose state is over 256 KiB
  is not mapped.
- A device with very many entities no longer makes each sync slow: its
  signature was quadratic in its entities.
- `WEB_ALLOWED_HOSTS` with white space inside an entry is refused at
  start, as the web UI would refuse it later.
- An ICE candidate's `sdpMid` counts toward the 1 KiB bound with its
  line: Home Assistant's longer candidate is refused as before, a
  controller's is answered CONSTRAINT_ERROR; a line or paragraph separator (U+2028, U+2029) in a
  name becomes a space.
- Docs: the add-on's "Mapped today" lists what go-hamapping v0.8.0 maps
  (scenes, media players, an air conditioner's fan modes and more were
  listed as not mapped); `THIRD-PARTY-NOTICES.md` names `go.mod`'s
  modules and versions; the co-installed add-ons an operator should trust
  (`docs/operations.md`, The web UI). The container image's examples
  run it with `--stop-timeout 30` (Compose: `stop_grace_period: 30s`),
  since Docker kills after 10 s, inside the stop's budget;
  `docs/operations.md` names `SSL_CERT_FILE` / `SSL_CERT_DIR` for `wss://`
  to a Home Assistant with a private certificate authority.

## [0.7.0] - 2026-11-25

The move to go-fabric `v0.26.0` under its new module path
`thingfabric.dev/go-fabric`, with go-fabric-ui `v0.14.1` (now
`thingfabric.dev/go-fabric-ui`) and go-hamapping `v0.7.1`; the project moved
to `github.com/thingfabric/go-ha2fabric`. **Back up before updating:** the
store's upgrade is one-way.
**The images and the add-on repository moved**: pull
`ghcr.io/thingfabric/go-ha2fabric`, and in Home Assistant add the add-on
repository `https://github.com/thingfabric/go-ha2fabric` (Changed).
**Stand-alone with `WEB_ADMIN=true` on a listener that is not loopback
and no `WEB_ALLOW`, the daemon no longer starts**:
set `WEB_ALLOW` or a loopback `WEB_LISTEN` before updating (Changed).
**The container image's web UI now listens on loopback** (`127.0.0.1:8099`):
to reach it from the network, run the image with
`-e WEB_LISTEN=0.0.0.0:8099` (and `WEB_ALLOW` for `WEB_ADMIN`) (Changed).

### Added

- `WEB_ALLOWED_HOSTS` (`--web-allowed-hosts`): the DNS names a stand-alone
  web UI answers under besides `localhost` and IP addresses; any other name
  is answered 403 `host_not_allowed` (go-fabric-ui's Host check).

### Changed

- **The project moved to the thingfabric organisation.** The repository is
  `github.com/thingfabric/go-ha2fabric` (the old URLs redirect) and the
  module path `thingfabric.dev/go-ha2fabric`. Breaking for anyone who pulls
  an image by its old name: the images
  are `ghcr.io/thingfabric/go-ha2fabric` and
  `ghcr.io/thingfabric/go-ha2fabric-addon-{arch}` (no `0.7.0` is published
  under `ghcr.io/sukramj/`), and a new installation adds the add-on
  repository `https://github.com/thingfabric/go-ha2fabric`. An add-on
  installed from the old address keeps it and updates in place (the old
  address redirects); removing the old repository and installing from the
  new one installs a different add-on with empty data, so its controllers
  must be paired again.
- **The configured node's passcode is random unless set.** Without
  `PASSCODE` (the add-on's `passcode` option, now optional without a
  default) the node draws a valid passcode on its first start and keeps it
  in `passcode.json` beside the store, as the web UI's nodes do. An
  explicit `20202021`, the public test value and the old default — which
  add-on options saved before 0.7.0 keep — is honoured with the log line
  `ha2fabric.passcode_test_value` and the status warning
  `passcode_test_value`; an add-on installation that never saved its
  options gets a random passcode with the update. A paired node stays
  paired either way. A `passcode.json` that cannot be read or written does
  not stop the daemon: the node runs on a random passcode for that start,
  with the status warning `passcode_not_kept`.
- **In the add-on the web UI's administrator is a Home Assistant
  administrator**: the daemon reads the user's groups the Supervisor sets
  on each Ingress request (`X-Remote-User-Groups`, `system-admin`), which
  needs Supervisor 2026.10.4 or later; the daemon reads the Supervisor's
  version at start (`GET /info`). On an older Supervisor (a pre-release of
  2026.10.4 counts as older), or until the version is read, the web UI is
  the status page only, with the warning `supervisor_too_old` or
  `supervisor_unknown`; below 2026.10.4 the daemon reads the version again
  every 10 minutes, so an updated Supervisor needs no restart. The manifest sets
  `panel_admin: true`.
- **Breaking:** `WEB_ADMIN=true` on a `WEB_LISTEN` that is not loopback
  (`0.0.0.0:8099`) is refused at start without `WEB_ALLOW`
  (exit 2: the whole daemon, the bridge included, not only the web UI);
  the docs say the page is plain HTTP and an address filter is not
  authentication. A
  `WEB_ALLOW` entry that is not an IP address fails the web UI instead of
  being dropped. In the add-on `WEB_ALLOW` defaults to the Ingress proxy
  and takes no other value.
- **Breaking for the container image:** it no longer sets
  `WEB_LISTEN=0.0.0.0:8099`; the web UI takes the binary's default,
  `127.0.0.1:8099`, so the status page is not answered to the whole
  network. Run it with `-e WEB_LISTEN=0.0.0.0:8099` to reach the web UI
  from another machine, with `WEB_ALLOW` naming the administrators'
  addresses for `WEB_ADMIN`. The image declares `5540/tcp` (Matter over
  TCP with `CAMERA`), and a `.dockerignore` keeps the notes and the
  repository's history out of the build context.
- The pairing codes are logged only while the node has no fabric; a paired
  node's `ha2fabric.pairing` line points to the pairing page.
- `HA_URL` must parse as a `ws://` or `wss://` URL with a host (an IPv6
  address in brackets) and no user or password; the log shows it without
  a query. Neither the WebSocket handshake nor the camera proxy's request
  follows a redirect. With `ws://` to a
  host that is neither loopback nor the Supervisor the daemon logs
  `ha2fabric.token_in_clear` and shows the status warning `token_in_clear`.
- `-h` no longer prints an environment `PASSCODE` or `HA_URL` as a flag's
  default.

- go-fabric `v0.22.2` → `v0.26.0`, now `thingfabric.dev/go-fabric`
  (repository `github.com/thingfabric/go-fabric`). The store's schema is
  upgraded from version 7 to 12 at the first start, one-way: an older
  daemon is not expected to open it, so going back means restoring a
  backup taken before the update (`docs/operations.md`, Files). go-fabric
  no longer derives a SerialNumber from the unique id: the root serves none
  (owner decision: none stated), a bridged endpoint its device's (below),
  and the commissionable advertisement now names the node an
  Aggregator explicitly (`DT`), rather than the first bridged device's type
  go-fabric would infer. GeneralCommissioning's `LocationCapability` is
  IndoorOutdoor, go-fabric's new default (was Indoor). A device the bridge
  rebuilds under its key (a changed entity or device) is announced as
  new: its clusters get new data versions and subscribed controllers are
  sent its values, so a controller's cache no longer hides them
  (go-fabric #589). go-fabric's node ends the camera sessions of a
  controller it proved lost (an exchange the node opened went unanswered
  and no session with the controller is left); the daemon closes Home
  Assistant's session with them.
- go-fabric-ui `v0.9.2` → `v0.14.1`, now `thingfabric.dev/go-fabric-ui`
  (repository `github.com/thingfabric/go-fabric-ui`); a problem's `type`
  URI is `https://thingfabric.dev/go-fabric-ui/problems#problem-<code>`,
  its `code` is unchanged. Every request's `Host` is checked; the
  add-on admits every request of the Ingress proxy, whose `Host` is the
  browser's. **Stand-alone without `WEB_ADMIN` the web UI is the status
  page only**: the selection, fabrics, endpoints, diagnostics, pairing and
  the Operation page are the administrator's (owner decision). An
  administrator's request is refused when its `Origin` names a host the
  check does not admit (in the add-on: any other than the page's own). The page's
  event streams end when the daemon stops.
- go-hamapping `v0.4.12` → `v0.7.1`: a bridged endpoint's SerialNumber is
  its Home Assistant device's `serial_number` (cut to 32 bytes; none when
  the device has none) — for a bridge already paired, the attribute
  appears where none was served; a fan's percentage maps to its mode in
  three bands and off to 0 %, a climate entity's fan mode to FanControl's
  percentage, an `auto` preset to a null percentage; labels and the vendor
  are cut by UTF-8 bytes, the vendor name to 32. A cover with tilt is
  served (before, go-fabric refused it and its device's other entities
  with it): Type TiltBlindLift with the end product type its
  device class allows; a tilt-only cover's open, close and position move
  its tilt, and a tilt without `SET_TILT_POSITION` opens
  (`open_cover_tilt`) at 0 % only and closes (`close_cover_tilt`)
  otherwise, as a lift without `SET_POSITION` does. A select with 256 options and a thermostat whose `min_temp` is
  above its `max_temp` are unmappable with a reason instead of refused by
  the node; select labels that repeat are
  numbered.

### Fixed

- A CASE session is installed from the handshake step that established
  it (go-fabric `v0.26.0`): with Matter over TCP on, which `CAMERA` turns
  on, go-fabric names a second route by which one handshake's keys could
  end up under another peer's identity (inferred there, not run).
- A web UI node's key from a long label could be 57 characters, one over
  the documented bound of 56.
- A light command's brightness, colour and colour temperature, a cover's
  position or tilt and a fan's percentage clamp to their range on every
  architecture; an out-of-range value from a controller could become the
  opposite bound (or, for `color_temp_kelvin`, a negative number), notably
  on 386 and arm/v7.
- The camera proxy's base URL is derived only from an `HA_URL` that names a
  host; an unbracketed IPv6 literal such as `ws://::/websocket` is refused
  instead of giving a URL that cannot be fetched.
- A WebRTC session queues at most 64 of the controller's ICE candidates
  until Home Assistant names its session; a call beyond that is answered
  `RESOURCE_EXHAUSTED`.

- A failed reachability change while Home Assistant is away is logged
  (`bridge.unreachable`, Debug) instead of dropped.
- A Home Assistant connection that authenticates and drops at once is
  retried with a back-off that keeps doubling to a minute, instead of every
  second; the back-off starts again only after a connection that stayed up
  longer than a minute.
- A token Home Assistant refuses (`auth_invalid`) is retried after five
  minutes, doubling to hourly, instead of every minute, with the log line
  `ha.token_refused` and the status warning `ha_token_refused`, which
  clears as soon as Home Assistant accepts the token again; the daemon
  keeps running.
- A camera offer whose controller gave up before Home Assistant answered no
  longer leaves Home Assistant's WebRTC session open until the connection
  drops: the subscription is ended once the answer arrives.
- One registry or state entry with a field of an unexpected type (a name
  that is a number) no longer fails every sync: that entry is skipped and
  logged once per list (`ha.entry_skipped`). An entity whose entity or
  device registry entry is skipped is not exposed until it reads again (its
  hidden flag and labels are unknown), and a skipped label entry fails the
  sync while `INCLUDE_LABELS` or `EXCLUDE_LABELS` name labels.
- A command whose caller gave up while it was being written no longer
  closes the Home Assistant connection every node shares.
- A camera holds at most 8 WebRTC sessions: a further offer ends the
  session idle longest (a minute or more), or is answered
  `RESOURCE_EXHAUSTED`. A session has no idle end of its own, so a live
  view stays open as long as its controller keeps it; the sessions of a
  controller that went away end through go-fabric's node (above) or make
  room by the eviction.
- A controller's ICE candidates are bounded after Home Assistant's session
  event too: 64 per call, 256 per session (`RESOURCE_EXHAUSTED` beyond).
- Concurrent snapshots of one camera share one camera proxy request, and a
  still younger than a second is reused for the same size.
- A camera re-offer whose new Home Assistant session fails ends the
  session and tells the controller, instead of leaving it listed without a
  stream; an answer without an SDP ends the session as Home Assistant's
  error does.
- An overrides file (`selection.json`) that does not parse no longer turns
  every entity hidden in the web UI back on: each write keeps the file it
  replaces as `selection.json.bak`, which is read instead and written back
  (losing at most the last change), also when `selection.json` is missing;
  a file of another version is read leniently. Only when neither helps —
  or nothing in the file is understood — does the configured node start
  without overrides, and the status warning now says that entities turned
  off are exposed again. Keys that are not entity ids are ignored, names cut to 256 bytes.
- A `nodes.json` or `passcode.json` that is there with a mode wider than
  0600 (a restored backup, a copy) is set to 0600 when read, and so is a
  copy moved aside as corrupt (`nodes.mode_tightened`).
- `NODE_LIMIT` is documented as what it is, the bound on the nodes the web
  UI creates; a registry with more nodes than the limit starts them all
  and says so (`ha2fabric.node_limit`).
- The stop has one budget of 25 seconds — the web server and the Home
  Assistant connection, then the configured node and the web UI's nodes at
  once — and the add-on's manifest gives it 30 (`timeout: 30`; the
  Supervisor's default 10 could kill it inside a node's stop). An erase in
  progress may finish its reset for up to 20 of those seconds and does not
  bring the node back; the web server's shutdown error is logged
  (`ha2fabric.web_stop`). A second signal ends the process at once; a
  signal during the start exits 0 instead of 1.
- An erase whose reset fails without stopping the node no longer orphans
  it on its port: the node is stopped and comes back, or, when it cannot
  be stopped, is kept for the next erase to reset. Status pages no longer
  wait for an erase.
- `LABEL` must be UTF-8 text without control characters. With `WEB_ADMIN`
  and no `WEB_ALLOW`, the web UI refuses to serve when `WEB_LISTEN`
  (`localhost`, by name) bound an address that is not loopback. The
  add-on's Supervisor check follows no redirect and takes no proxy from
  the environment; the docs say that the Home Assistant connection does
  take one (`HTTP_PROXY`).
- A controller that moves a thermostat's heat/cool range writes two
  setpoints; the second call now carries the first one's new bound instead
  of the stale state's, and a bound that crosses the other moves it along,
  so Home Assistant no longer refuses the first call.
- A burst of Home Assistant events that overflows the bridge's queue no
  longer loses the promised re-sync, the unreachable marking of an outage or
  the forgetting of a removed entity.
- An endpoint go-fabric refuses in a sync's batch is no longer counted as
  served: the status shows `sync_error`, the web UI's reassemble returns it,
  and the next sync adds it again.
- A controller command still queued when its entity leaves the bridge is
  dropped (`bridge.command_unserved`), not sent to Home Assistant.
- An include or exclude label configured by its name keeps working after
  the label is renamed in Home Assistant, while the daemon runs; the warning
  of an exclude label that names no label says it excludes nothing now.
- A stream of Home Assistant events closer than the one-second debounce
  no longer puts the bridge's re-sync off without end: it runs at the
  latest five seconds after the first event. A sync that
  fails while Home Assistant stays connected is tried again after 5
  seconds, doubling to 5 minutes; from the second failure
  in a row the status page shows the warning `sync_failed` with the error. The web UI's reassemble reports a sync that did not
  run, instead of a success. The nodes on the one Home
  Assistant connection share one read of it per event instead of one each.
- The bridge holds only its served entities' states beside the last
  snapshot, not a second copy of every state.
- A stop or an erase no longer waits past its budget for a bridge whose
  camera sessions do not end (`ha2fabric.bridge_stop_overrun`), an erase
  no longer holds the status pages while it waits, and a sync no longer
  waits for a camera's sessions to end.
- A controller's command that the full queue drops, or that has no
  service, puts Home Assistant's state back on the device, as a failed
  call does.
- `bridge.queue_full` and `bridge.command_dropped` are one line per burst
  and then a count every 10 seconds, not one Error line per dropped item. A sync or a command a stop cancels is no longer logged
  as failed.
- An entity go-fabric refuses no longer takes its Home Assistant device's
  other entities off the bridge: it (with what rides on its endpoint) is
  unmappable with go-fabric's reason, and the rest of the device is built
  without it (`bridge.build_refused`).
- A camera's WebRTC sessions end together, within the stop's budget: a
  controller that went away no longer holds the stop for ten seconds per
  session.
- Camera: Home Assistant's ICE candidates are bounded as the
  controller's are — 256 per session, 1 KiB each — and an event the
  relay ignores no longer counts as activity for the eviction.
- Home Assistant's names, manufacturers, models, versions and serials
  reach the controllers without control and bidirectional control
  characters; a web UI name, a node's label and `LABEL` carrying one are
  refused; `--dump-plan` prints such a cell quoted. A registry name made only of such characters falls back
  to the entity's other names, and a node's label already in `nodes.json`
  is used cleaned and logged (`nodes.label_refused`).
- A select's option, a fan's preset and a climate's fan mode go back to
  Home Assistant untrimmed.
- A state over 256 KiB is read without its attributes and logged
  (`ha.state_oversized`, also for a `state_changed`), and its plan line
  says so.
- An entity whose state is over 256 KiB is unmappable ("state over
  256 KiB") until a state under the cap, which brings its endpoint back on
  its number; it is no longer mapped from the state without attributes as
  another device type.
- A message from Home Assistant over the read limit is named in the
  sync's error, not only as a dropped connection.
- Home Assistant's error text is cut to 512 bytes in errors, the log and
  the status.
- The add-on's Supervisor check reads the version every 10 minutes also
  after it passed; a Supervisor downgraded below 2026.10.4 takes the web
  UI's administrator away again.
- A web UI apply racing a node's delete no longer writes the deleted
  node's `selection-<key>.json` again.

## [0.6.3] - 2026-11-12

The bump to go-fabric `v0.22.2`, go-fabric-ui `v0.9.2` and go-hamapping
`v0.4.12`.

### Changed

- go-fabric `v0.22.1` → `v0.22.2` (patch, go-fabric PR 512): a fix in the
  nested module `ble/esphome` only (a C1 write an ESPHome Bluetooth proxy
  answers with a GATT error is reported as the peripheral's disconnect); the
  root module has no code change and this bridge does not use
  `ble/esphome`. Alignment only, no behaviour change.
- go-fabric-ui `v0.9.1` → `v0.9.2`, go-hamapping `v0.4.11` → `v0.4.12`: the dependency only (each on go-fabric `v0.22.2` and Go 1.27.4; the UI contract stays 0.9.0).

## [0.6.2] - 2026-11-12

The bump to go-fabric `v0.22.1`, go-fabric-ui `v0.9.1` and go-hamapping
`v0.4.11`.

### Changed

- Built with Go 1.27.4: `GO-2026-6859` (`net/http`, fixed in 1.27.4); `go.mod`, the workflows and the Dockerfiles move together.
- go-fabric `v0.22.1`; `v0.22.0` is milestone 7 (BLE and Wi-Fi commissioning on the
  device side, `node.Network.BLE` and `node.Network.WiFi.Driver`; not wired
  here, the node stays on the host's network); the mDNS responder joins
  interfaces that come up after start; the removed
  `fabrictest.UseWiFiCommissioning` is not used here. No source change.
- go-fabric `v0.22.1` (patch, issue 507): the reconnect fix in `client/peer`
  for a Thread node behind a border router whose SRV set flips to the border
  router's own host; it reaches this bridge through `node`'s binding client
  (a bound Thread target), the daemon controls no nodes itself.
- go-fabric-ui `v0.9.0` → `v0.9.1`, go-hamapping `v0.4.10` → `v0.4.11`: the dependency only (each on go-fabric `v0.22.1` and Go 1.27.4; the UI contract stays 0.9.0).

## [0.6.1] - 2026-11-10

The bump to go-fabric `v0.21.0`, go-fabric-ui `v0.9.0` and go-hamapping
`v0.4.10`; an erase no longer waits on a controller that never answers.

### Changed

- go-fabric `v0.21.0`: `v0.19.2` bounds the fabric-leaving flush of
  `Node.FactoryReset` and `Node.RemoveFabric` (one report per
  subscription, the Leave event with the attributes owed, without
  retransmissions; go-fabric issue 473); `v0.20.0` and `v0.21.0` are
  controller-side (go-fabric issues 478, 483, 488), and `node`'s
  diagnostics types are now aliases of the new `diag` package, with no
  change for this daemon.
- go-fabric-ui `v0.9.0`: the controller family's Diagnostics tab is not
  mounted here; the node family's `SessionInfo` gains optional fields the
  node side leaves absent.
- go-hamapping `v0.4.10`: the version bump alone.

### Fixed

- An erase no longer waits ~14 s for a report the controller never
  answers (go-fabric 0.19.2, issue 473).

## [0.6.0] - 2026-11-09

The mDNS interface allow-list, `discards` in the status JSON, an erase
that numbers from 2 again and a rename that reaches the controllers at
once, over go-fabric `v0.19.1`, go-fabric-ui `v0.8.0` and go-hamapping
`v0.4.8`.

### Added

- `MDNS_INTERFACES` (`--mdns-interfaces`; the add-on's `mdns_interfaces`):
  the host interfaces the mDNS responder announces and answers on, for
  every node; empty is every interface (go-fabric `node.MDNS.Interfaces`).
  For a dual-homed host behind an mDNS reflector, whose controllers would
  otherwise cache the far network's address too (#40, #41). An empty or
  doubled name is refused at start; go-fabric's diagnosis of the list — a
  name the host lacks, a named container bridge, a named interface without
  an address — is logged at start as `ha2fabric.mdns_interface`.
- `discards` in the status JSON (`counters` on `/api/v1/node/status` and
  every `/api/v1/nodes/<key>/status`) and on the status page, through
  go-fabric-ui `v0.8.0`'s host counters: the controller commands answered
  with success that called nothing (`bridge.command_discarded`), summed
  over every node since the daemon started. 0.5.7's notes promised the
  count on the status page; only the log line was there (#51).

### Changed

- An erased node numbers its bridged endpoints from the first bridged
  number (2) again, as a new installation does, instead of above the old
  high-water mark: go-fabric `v0.19.1`'s `FactoryReset` erases the
  numbering with the endpoint records (go-fabric issue 457, #50). The
  daemon test asserts it.
- Renaming a registry node in the web UI renames the running node's own
  NodeLabel at once — persisted and reported to its controllers —
  instead of at its next start (go-fabric `Node.SetNodeLabel`).
- go-fabric `v0.19.1`, go-fabric-ui `v0.8.0`, go-hamapping `v0.4.8`.

## [0.5.8] - 2026-11-08

The lock relocks after UnlockWithTimeout; Toggle on a mute plug acts, over
go-hamapping `v0.4.7`.

### Fixed

- A lock's UnlockWithTimeout relocks when the timeout is up: go-hamapping
  `v0.4.7` makes the lock row go-fabric's DoorLock server's actuator, so
  the server keeps the auto-relock timer and calls `lock.lock` through the
  row when it fires; `AutoRelockTime` works the same way. The endpoint's
  LockState is the entity's state — null until known, NotFullyLocked for
  `jammed` — and a controller's command changes it only once Home
  Assistant reports it (go-hamapping #23).
- Toggle on a speaker's mute plug calls `volume_mute` with the inverse of
  what the controller sees instead of being discarded (go-hamapping #24);
  `bridge.command_discarded` is left to the action plugs' off family.

### Changed

- go-hamapping `v0.4.7`.

## [0.5.7] - 2026-11-08

Every command of an action plug is bound, over go-hamapping `v0.4.6` (#51).

### Fixed

- Off, Toggle, OffWithEffect, OnWithRecallGlobalScene and OnWithTimedOff on
  a scene's, script's, automation's or button's plug were answered with
  success and reached nothing: no service call, no log line, and Toggle
  stored OnOff true on the endpoint (#51). go-hamapping `v0.4.6` binds the
  on family to the action (`scene.turn_on`, `script.turn_on`,
  `automation.trigger`, `button.press`) and discards the off family
  visibly: the daemon logs `bridge.command_discarded` (`entity`, `cluster`,
  `command`) at info and counts `discards` on the status page
  (`docs/operations.md`). The same release binds Toggle on an air
  conditioner and on media players to `climate.toggle` and
  `media_player.toggle` (`climate/services.yaml:145-151`,
  `media_player/services.yaml:17-24` at 2026.10.3; the service table in
  `internal/adapt`), discards Toggle on a speaker's mute plug, and makes a
  lock's UnlockWithTimeout an `unlock`.

### Changed

- go-hamapping `v0.4.6`.

## [0.5.6] - 2026-11-08

Scripts, scenes and automations as plug-in units, over go-hamapping `v0.4.5`.

### Added

- Scripts, scenes and automations as plugs (the web UI finding of
  2026-11-08): go-hamapping `v0.4.5` maps a `script`, `scene` or
  `automation` to an OnOffPlugInUnit that always reads off; a
  controller's On calls `script.turn_on`, `scene.turn_on` or
  `automation.trigger` on the entity, without data
  (`script/services.yaml:4-8`, `scene/services.yaml:3-14`,
  `automation/services.yaml:22-30` at 2026.10.3).

### Changed

- go-hamapping `v0.4.5` (was `v0.4.4`): the rows `script/plug`,
  `scene/plug` and `automation/plug` with the method `trigger`.

## [0.5.5] - 2026-11-08

Erase for the configured node and the registry nodes, over go-fabric-ui `v0.7.1` (#45).

### Added

- Erase (#45, go-fabric-ui contract 0.7.0): `POST /api/v1/node/maintenance/erase`
  and `/api/v1/nodes/<key>/maintenance/erase` (an administrator, body
  `{"confirm":"erase-node"}`), the Fabrics page's **Erase**, for the
  configured node and every registry node. go-fabric's `FactoryReset`
  removes the node's fabrics (the controllers lose it), erases its store
  and its endpoint records and stops it; the node comes back at once on
  the erased store with its commissioning window open, the same pairing
  codes and its selection, its entities under new endpoint numbers. [Corrected
  in 0.6.0: since go-fabric `v0.19.0` the erase restarts the numbering, and
  the entities come back under the first bridged numbers again.] The
  web UI follows the new node through go-fabric-ui's `NodeSwitch`. Logged
  `ha2fabric.node_erased`; a node that does not come back is logged
  `ha2fabric.node_lost`, the daemon keeps running, and the status pages
  show `node_erase_failed` until the next Erase or a restart brings it
  back.

### Changed

- go-fabric-ui `v0.7.1` (was `v0.6.1`). From 0.7.0: a Re-announce
  button on the diagnostics page, `attestation_error` and `boot_reason`
  on the status page, the sessions' parameters on the diagnostics page,
  and the node stream's `fabric_updated`, `commissioning_complete` and
  `cluster_event`. From 0.7.1: `fabricui.NodeSwitch`, which the erase
  uses; its Commission-page fix (Bluetooth LE) is the controller
  family's, which this daemon does not serve.

## [0.5.4] - 2026-11-07

Covers with OPEN and CLOSE only, over go-hamapping `v0.4.4` (#40, #42).

### Fixed

- Covers with OPEN and CLOSE only (#40, #42): a cover without
  SET_POSITION got `set_cover_position` from a controller's
  GoToLiftPercentage and one without STOP got `stop_cover` from
  StopMotion, which Home Assistant refuses with `ServiceNotSupported` —
  a template cover with open and close scenes could not be moved.
  go-hamapping `v0.4.4` gates the cover's commands on its features:
  without SET_POSITION, GoToLiftPercentage 0 calls `open_cover` and any
  other value `close_cover`; without STOP, StopMotion answers success
  and calls nothing.

### Changed

- go-hamapping `v0.4.4` (was `v0.4.3`): the cover rows' command gates
  above, no other row changes.

## [0.5.3] - 2026-11-07

Several nodes created in the web UI and its Operation page; go-fabric
`v0.18.0`, go-fabric-ui `v0.6.1`, go-hamapping `v0.4.3`.

### Added

- Several nodes, created in the web UI (#36, go-fabric-ui contract 0.6.0): beside the configured node — the add-on options, the
  flags — the web UI's node selector creates, renames and deletes further
  nodes, one per ecosystem with its own device scope. Each is a go-fabric
  node of its own on the next free port above the configured one, with a
  random 12-bit discriminator unique among the nodes, a random valid
  passcode, its store `ha2fabric-<key>.db` and its selection
  `selection-<key>.json`; the registry is `nodes.json` beside the store
  (`{nodes: [{key, label, listen, discriminator, passcode, created_at}]}`,
  `internal/nodes`). Every node's bridge rides the one Home Assistant
  connection (`ha.Fanout`); a new node serves nothing until its entities
  are picked on its selection page. Registry nodes start with the daemon;
  deleting one removes its fabrics (its controllers lose it), its files
  and its record. Each node's status page shows its configuration block,
  never the passcode. `NODE_LIMIT` (`--node-limit`, the add-on's
  `node_limit`, default 8, 0 to 32) bounds how many the UI may create.

- The Operation page of the web UI (go-fabric-ui `v0.5.0`): the daemon's
  recent log, its live stream and a run-time log level (#34). The daemon's
  slog handler tees into go-fabric's `logring` ring in front of the stderr
  text handler; one `slog.LevelVar`, set from `LOG_LEVEL` at start, gates
  both, and `fabricui.Options.Operations` reads and moves it. A level set
  on the page (admin) holds until the daemon restarts.

### Changed

- go-fabric `v0.18.0` (was `v0.17.0`), no code change here. What a
  controller of this daemon sees (go-fabric changelog 0.18.0): the
  OccupancySensing server behind an OccupancySensor is `cluster/sensing`'s
  `Occupancy`, its FeatureMap still the one go-hamapping's row declares (the
  `0x202` default belongs to `cluster/measurement`'s projected server, which
  no row uses; go-hamapping changelog 0.4.3); an mDNS goodbye names only the
  records no published service holds any more, and the node follows the
  host's network interfaces, re-announcing on an interface whose addresses
  changed; a controller's SetUTCTime sets the node's UTC as an offset over
  its clock, never the host clock. golang.org/x/net moves to `v0.62.0` (was
  `v0.61.0`), required by all three modules below.
- go-fabric-ui `v0.6.1` (was `v0.5.0`): `v0.6.0` brought the node registry
  (`fabricui.NodeRegistry`, `POST /nodes`, `PUT /nodes/{key}/label`,
  `DELETE /nodes/{key}`), per-node selection and the configuration block;
  `v0.6.1` is its go-fabric `v0.18.0` bump with no route or contract change
  and no migration (go-fabric-ui changelog 0.6.1).
- go-hamapping `v0.4.3` (was `v0.4.2`): its go-fabric `v0.18.0` bump, no
  row changes.

## [0.5.2] - 2026-11-05

Dependency release: go-fabric `v0.17.0`, go-fabric-ui `v0.5.0`, go-hamapping
`v0.4.2`.

### Changed

- go-fabric `v0.17.0` (was `v0.15.6`). The removed symbols took the routes
  of go-fabric's `docs/guides/migrating-to-the-facade.md` (the facade
  review table): `node.New(cfg)` is `node.New(ctx, cfg)`; `Config.Health`
  is a `*node.Health` (nil off); `Node.PairingCodes()` is
  `Node.SetupPayload()` with `.QR` and `.Manual`; in the end-to-end tests a
  subscription's `Updated` returns an error (go-fabric changelog 0.17.0,
  `SubscribeRequest.Updated`). A cover without `SET_POSITION` (a garage
  door, a Lift-only WindowCovering) now builds and gets its endpoint,
  partially mappable, where go-fabric refused the device before. go-fabric answers DNS-SD with its own responder, so
  github.com/grandcat/zeroconf and github.com/cenkalti/backoff leave the
  module graph.
- go-fabric-ui `v0.5.0` (was `v0.2.9`). `*node.Node` remains the
  `NodeSource`: the methods the interface gained (`ReadCluster`,
  `ReadAttribute`, `Events`, `Endpoints`, `OnHealthSample`,
  `OnDiagnosticEvent`) are go-fabric `v0.17.0`'s own, so the web UI shows
  each endpoint's attributes and the node's event log with no change
  here. The daemon serves one node (the default key) and attaches no
  `Operations` port, so the Operation page's tab stays hidden.
- go-hamapping `v0.4.2` (was `v0.4.1`): its go-fabric `v0.17.0` bump, no
  row changes.
- The add-on's side panel is titled **Fabric Bridge** (was `Matter Server`,
  `panel_title` in `addon/config.yaml`): the add-on is the bridge, not the
  server Home Assistant's Matter integration talks to, and "Matter" stays out
  of names (README, "Why 'Matter' is not in the name").

## [0.5.1] - 2026-11-01

Dependency release: go-fabric `v0.15.6`, go-fabric-ui `v0.2.9`, go-hamapping
`v0.4.1`.

### Changed

- go-hamapping `v0.4.1` (was `v0.4.0`): its go-fabric `v0.15.6` bump, no
  row changes.
- go-fabric `v0.15.6` (was `v0.15.5`), which answers the two questions of
  go-fabric #356: `internal/camera` takes `camera.ErrPayloadTooLarge` from
  `cluster/camera` and no longer imports go-fabric's `bridge` (the import
  guard holds it to `cluster/camera`), and a camera's refused `SolicitOffer`
  answers INVALID_IN_STATE instead of FAILURE, since the kit passes a port's
  `contract.StatusError` through.
- go-fabric-ui `v0.2.9` (was `v0.2.8`; oapi-codegen runtime `v1.8.0`): the
  web UI's client no longer rejects the whole `GET /node/surface` answer
  when go-fabric adds a field to the surface report (go-fabric-ui #27).

## [0.5.0] - 2026-10-31

The camera relay, on go-hamapping `v0.4.0`'s camera row.

### Added

- Cameras, opt-in (`CAMERA`, add-on option `camera`, default off): a
  camera entity with the `STREAM` feature becomes a Matter Camera. The
  daemon relays the WebRTC signalling — the controller's offer and
  candidates to `camera/webrtc/offer` and `camera/webrtc/candidate`, Home
  Assistant's answer and candidates to the controller's requestor,
  `EndSession` as `unsubscribe_events` — and serves a snapshot from the
  camera proxy. The stream is Home Assistant's (go2rtc or a native WebRTC
  camera). Off by default under go-fabric's ecosystem gate, until a live
  test with Apple Home has passed.
- With `CAMERA` on, the node also accepts Matter over TCP on its port: a
  signal carrying an SDP needs the controller's TCP session.

### Changed

- go-hamapping `v0.4.0`.

- go-fabric `v0.15.5`: the camera's signals to the controller's requestor
  (`camera.Provider.Offer`, `Answer`, `IceCandidates`, `End`; go-fabric #351,
  the blocker of roadmap R6), colour conversions with the same values on
  arm64 as on amd64 (the add-on's aarch64 image), and test fixes.
- The add-on's side panel is titled **Matter Server** (`panel_title` in
  `addon/config.yaml`); the bridge label controllers show stays `Matter Bridge`.
  The Supervisor reads the title from `config.yaml` only (contributors
  reference, apps/configuration: "The title of the app in the sidebar"), so
  there is no option for it.

## [0.4.0] - 2026-10-31

The roadmap rows R1–R5: the entities go-hamapping `v0.3.0`
maps now reach a controller, and a controller's commands on them reach
Home Assistant.

### Added

- Sensors: carbon dioxide, carbon monoxide, PM1, PM2.5, PM10, volatile
  organic compounds, nitrogen dioxide, ozone and radon as an air quality
  sensor; apparent power, reactive power, frequency and power factor as an
  electrical sensor; volume flow rate as a flow sensor; moisture as a soil
  sensor; a `cold` binary sensor as a water freeze detector.
- `button`: an on/off plug whose On presses the button (`button.press`).
- `event`: a generic switch; every new event is a short press.
- `select`: a mode select with the entity's options; choosing a mode calls
  `select.select_option`.
- `climate` with fan modes, turn on and turn off: a room air conditioner —
  power (`climate.turn_on`, `climate.turn_off`), the thermostat, the fan
  mode (`climate.set_fan_mode`) and the current humidity.
- `vacuum` with start: a robotic vacuum cleaner — idle or cleaning
  (`vacuum.start`, `vacuum.return_to_base`), pause, resume and go home
  (`vacuum.pause`, `vacuum.start`, `vacuum.return_to_base`).
- `valve`: a water valve — open and close (`valve.open_valve`,
  `valve.close_valve`).
- `water_heater`: a heating-only thermostat — off and on
  (`water_heater.set_operation_mode`, or `water_heater.turn_on` /
  `turn_off` where the heater has them) and the target temperature
  (`water_heater.set_temperature`); the limits from `min_temp` and
  `max_temp` in the installation's unit.
- `media_player`: a TV is a video player (power, play, pause, stop, the
  volume and power keys); every other player a speaker (power or mute,
  and the volume as a level: `media_player.volume_set`, rounded to two
  places — `docs/by_design.md` "Volume as a level").

### Changed

- go-hamapping `v0.2.1` → `v0.3.0`: the rows above, each with what it
  leaves out as a caveat (`docs/roadmap.md` R1–R5).

## [0.3.7] - 2026-10-30

Dependency release: go-fabric `v0.15.4`, go-fabric-ui `v0.2.8`.

### Changed

- go-fabric `v0.15.3` → `v0.15.4`: `node.Observers.OnSurfaceChanged` announces
  an endpoint whose served surface an assembly changed; a withheld key's
  record leaves `Node.Surface().Withheld` on `Remove` and `Forget`; two test
  flakes (go-fabric #306). Nothing composed changes.
- go-fabric-ui `v0.2.7` → `v0.2.8`: `surface_changed` comes from the node's
  observer, so a reassembly the host runs on its own reaches the stream too;
  the status page's warning count text is neutral; the Surface page shows the
  root endpoint.

## [0.3.6] - 2026-10-30

Dependency release: go-fabric `v0.15.3`, go-fabric-ui `v0.2.7`.

### Changed

- go-fabric `v0.15.2` → `v0.15.3`: `surface.Warn`, the verdict of a policy that
  keeps an element and flags it; a controller profile's Reported or Inherited
  row is a `Warn` decision. Nothing composed changes.
- go-fabric-ui `v0.2.6` → `v0.2.7`: the node's surface report gets its own page
  (`GET /node/surface`: effective surface per endpoint, decisions, withheld
  elements, announced changes), a Surface tab in the shell, the stream event
  `surface_changed` and a marker on the Endpoints page for an endpoint whose
  surface changed; the status page counts warnings by the `Warn` verdict.

## [0.3.5] - 2026-10-30

Dependency release: go-fabric `v0.15.2`, go-fabric-ui `v0.2.6`.

### Changed

- go-fabric `v0.15.1` → `v0.15.2`: `surface.Report.Extensions` lists the enabled ahead-of-matter.js register IDs in the node's surface report, for go-fabric-ui's status page (its 0.2.6). Nothing composed changes.
- go-fabric-ui `v0.2.5` → `v0.2.6`: the node status page shows the surface
  policies the node composes under — the specification level with its
  origin, the controller profiles, the enabled extensions — and, when
  non-zero, the counts of withheld elements, profile warnings and
  announced surface changes (`GET /node/status` gains `surface`).

## [0.3.4] - 2026-10-30

The store's fabrics in the log at start, and what a lost store means.

### Added

- `ha2fabric.fabrics` at start: the number of fabrics the store holds, and
  per fabric its index, vendor id and label; with none, a hint that no
  controller has paired or the store was lost. Until now an empty store
  showed only through the commissioning window it opens. `docs/operations.md`
  says how a lost store comes back (the add-on's backup) and what a new
  pairing means instead.

## [0.3.3] - 2026-10-30

Dependency release: go-fabric `v0.15.1`, go-fabric-ui `v0.2.5`.

### Changed

- go-fabric `v0.14.0` → `v0.15.1`. The bridge builds and its tests pass
  without a code change. go-fabric v0.15.0 serves each endpoint's surface
  (device types, clusters, features, the global lists) as a value under
  node-level policies (its ADR 0030): a specification level, opt-ins for
  the features it implements ahead of matter.js, and controller profiles,
  all in `node.Config.Surface`, which this bridge leaves at its zero value
  — nothing it composes changes, and go-hamapping's plans select no
  ahead-of-matter.js feature. What this bridge gains: when an endpoint
  comes back after a restart with a different surface (a feature or
  cluster that was not there before), the node raises its and the root's
  ConfigurationVersion in one change and bumps the changed clusters'
  data versions, so a paired controller reloads it; before, such a change
  was silent on the wire. v0.15.1: a bridged endpoint whose device has no
  name keeps its Descriptor (this bridge always names its devices); three
  race-job test flakes fixed in go-fabric.
- go-fabric-ui `v0.2.4` → `v0.2.5`: the selection page hides items whose
  verdict is unmappable — here an entity go-hamapping has no plan for, or
  one without a state — until the toggle above the list shows them, with
  their reason as before.

## [0.3.2] - 2026-10-29

Dependency release: go-fabric `v0.14.0`, go-fabric-ui `v0.2.4`.

### Changed

- go-fabric `v0.13.6` → `v0.14.0`. The bridge builds and its tests pass
  without a code change: none of the breaks in between (`core.Binding`'s
  entry type, `camera.SessionKey`, `jfadef.CommissionerReach`, the removed
  `controller/thread`) touches what it composes. For this bridge: the
  node answers TimeSynchronization's SetUTCTime with connectedhomeip's
  statuses instead of accepting every request (the clock is still not
  set). The node's session intervals stay the Matter defaults. The
  camera, Thread Border Router, Joint Fabric, TLS and
  AmbientContextSensing servers it adds are not composed by this bridge.
- go-fabric-ui `v0.2.3` → `v0.2.4` (the go-fabric `v0.14.0` build and the
  exported `NodeObservers`, which this bridge does not use).

## [0.3.1] - 2026-10-27

Dependency release: go-fabric `v0.13.6`, go-fabric-ui `v0.2.3`, go-hamqtt
`v0.39.0`.

### Changed

- go-fabric `v0.13.3` → `v0.13.6`. For this bridge: the OTA provider's
  Operate ACL entry no longer emits an AccessControlEntryChanged event
  (the node installs it as a local change, as matter.js does). The other
  additions (network-infrastructure and camera cluster servers, the
  `ble/esphome` sub-module) are not composed by this bridge.
- go-fabric-ui `v0.2.2` → `v0.2.3` (build-tooling updates; the bundle is
  byte-identical).
- go-hamqtt `v0.38.0` → `v0.39.0` (new lawn-mower discovery fields; go-mqtt
  `v1.7.0` underneath). No change for the bridge.

## [0.3.0] - 2026-10-27

go-fabric-ui `v0.2.2`: the web UI looks like Home Assistant from the first
frame.

### Changed

- The web UI follows Home Assistant's theme without a flash of the wrong
  palette: inside the Ingress panel the first frame already carries Home
  Assistant's colours and light/dark mode; a theme switch is followed live,
  including a variable a theme stops defining; the label on a primary
  button uses the theme's `--text-primary-color`; checkboxes and
  scrollbars take the theme's colours; the tab row no longer shows a
  scrollbar. Opened outside Home Assistant it uses Home Assistant's default
  light or dark palette by the system setting.
- go-fabric-ui `v0.1.3` → `v0.2.2`. It brings two indirect modules,
  github.com/oapi-codegen/runtime (Apache-2.0) and
  github.com/apapsch/go-jsonmerge/v2 (MIT), recorded in
  `THIRD-PARTY-NOTICES.md`.
- The add-on's side panel is titled **Matter Bridge** (`panel_title`),
  instead of the slug `go-ha2fabric`.
- The default bridge label (`label` option, `LABEL`) is `Matter Bridge`,
  the name controllers show for the bridge. Only the default changes: an
  add-on whose configuration was saved keeps the label stored there; one
  that never saved its configuration runs on the add-on's defaults (the
  Supervisor merges the saved options over them) and takes the new label
  after the update, as does a daemon started without `LABEL`. Either way a
  store created under the old label keeps its UniqueID (go-fabric pins it
  at the first boot), so paired controllers keep the same bridge; a
  controller may show the new name.

## [0.2.3] - 2026-10-26

Follow-ups of the family bump (issue #10): go-fabric-ui `v0.1.3`.

### Changed

- An entity deleted from Home Assistant's entity registry loses its
  endpoint number (go-fabric's `Forget`, logged as `bridge.forget`): created
  again, it is served under a fresh number, as a new device. A disabled,
  hidden or unexposed entity keeps its number as before.

### Fixed

- A label whose name contains a comma ("Living, dining") is one label in
  the web UI's labels column and filter, not two: the column reads the
  item's list field (`Item.Lists["labels"]`, go-fabric-ui `v0.1.3`).

## [0.2.2] - 2026-10-26

The family bump: go-fabric `v0.13.3`, go-fabric-ui `v0.1.2`,
go-hamapping `v0.2.1`.

### Added

- The web UI's status shows the configuration's warnings
  (`fabricui.Options.Warnings`, go-fabric-ui `v0.1.1`): a label value of
  `INCLUDE_LABELS`/`EXCLUDE_LABELS` that names no Home Assistant label
  (`label_unresolved`, the log's `bridge.label_unresolved`), and an
  overrides file that did not parse and was moved aside at start
  (`selection_corrupt`, the log's `selection.corrupt`). Before, both were
  in the log only.

### Changed

- The labels column of the web UI's selection is list-valued
  (`fabricui.Column.Multi`): the filter offers each label and matches an
  entity that carries it, not the combination of an entity's labels.
- A rename in the web UI is the endpoint's node label as typed, without
  the device name (go-hamapping `Options.Name`, verbatim). Before,
  go-hamapping composed it with the device name.
- An entity whose endpoint is removed and added again — turned off and on
  in the web UI, or left out by the rule and let in again — gets its
  endpoint number back (go-fabric `v0.12.1`, `node.Aggregator.Remove`
  keeps the number); go-fabric `v0.13.0` keeps a stored number until
  `Forget`, so the daemon's first-sync `MarkComplete` call is gone.
- The web UI's event stream observes the node itself (go-fabric-ui
  `v0.1.2`); the daemon no longer wires `Events.Observers` into the node's
  configuration.

## [0.2.1] - 2026-10-25

The add-on icon, and a sync that survives a non-string device identifier.

### Added

- The add-on's icon and logo (`addon/icon.png`, `addon/logo.png`, sources
  beside them as SVG): the home on go-fabric-ui's fabric. The add-on store
  showed the Supervisor's default before.

### Fixed

- `config/device_registry/list` no longer fails the sync
  (`bridge.sync_failed`, "cannot unmarshal number into ... identifiers")
  when an integration registers a device identifier or connection whose
  value is not a string. Home Assistant declares both as pairs of strings
  but does not validate the element types, so a number reaches the wire as
  a JSON number; the daemon now reads it as its decimal text.

## [0.2.0] - 2026-10-25

Labels, the family's web UI, and the stable entity identity.

### Added

- Exposure by Home Assistant label: `INCLUDE_LABELS` / `EXCLUDE_LABELS`
  (add-on `include_labels`, `exclude_labels`). A value matches a label's
  name case-insensitively, else its `label_id`; an entity carries its own
  labels and its device's. The order is disabled, hidden, the web UI's
  override, exclude (ids, globs, labels), include (ids, globs, labels),
  Assist. A value that names no label is a warning in the log
  (`bridge.label_unresolved`), not an error.
- `config/label_registry/list` and the `label_registry_updated`
  subscription; a label change re-plans the bridge.
- The web UI is go-fabric-ui `v0.1.0` (`fabricui.Handler`): health,
  pairing and the commissioning window, fabrics, endpoints, diagnostics,
  and the entity selection with preview and per-entity overrides (enable,
  disable, rename) in `selection.json` beside the store
  (`/data/selection.json` in the add-on). Administrator: the Ingress proxy
  in the add-on; stand-alone read-only unless `WEB_ADMIN=true` (the UI's
  token mode).
- The plan (`--dump-plan`, the UI's selection) carries each entity's labels and
  the deciding layer (`source`).

### Changed

- **Endpoint numbers change once at this upgrade.** An endpoint's stable
  key is now the device's registry id and the entity's registry entry id
  (go-hamapping `v0.2.0` `Options.StableKey`), so a renamed entity id keeps
  its endpoint; every existing endpoint gets a new number once, and a
  controller re-learns the bridge. What Apple Home does with the old
  devices was not tried (a real pairing was the owner's
  step), and matter-hub does not say it; matter-hub's code says a lost endpoint number
  makes controllers "treat the recreated device as new and lose groups",
  naming Alexa (`packages/backend/src/services/bridges/bridge-endpoint-manager.ts:968-971`,
  its issue #438 at `:55-58`, at `664575a`). Expect to put the devices into rooms and
  groups again.
- go-fabric `v0.12.0`, go-hamapping `v0.2.0`; the command mapping uses
  go-hamapping's method constants.

### Removed

- `GET /api/health` and `GET /api/plan` (0.1.0's JSON routes): the web UI's
  `GET /api/v1/node/status` (the node's health, endpoints, fabrics, window)
  and `GET /api/v1/node/exposure` (every candidate entity with its verdict,
  labels and deciding layer) replace them.
- The page of 0.1.0 and its QR encoder (`internal/web/assets`, its golden
  test): go-fabric-ui's pairing page replaces them.

## [0.1.0] - 2026-10-25

The first release: the daemon and its Home Assistant add-on.

### Added

- **The bridge.** Home Assistant's entities, read over its WebSocket API,
  served as the bridged endpoints of one go-fabric node (`v0.11.0`) to
  Matter controllers. go-hamapping (`v0.1.0`) decides every device type and
  cluster: lights (on/off, dimmable, colour temperature, extended colour),
  switches, sensors (temperature, humidity, pressure, illuminance, power,
  voltage, current, energy; a battery rides on its device's primary
  endpoint), binary sensors (contact, motion, occupancy, water leak, smoke,
  carbon monoxide), covers, climate, locks and fans.
- **The Home Assistant client** (`internal/ha`): the auth handshake, the
  id-tagged command envelope, ping keepalive, reconnect with back-off and a
  full re-sync after every reconnect; `config/entity_registry/list`,
  `config/device_registry/list`, `config/area_registry/list`, `get_states`,
  `get_config`, `homeassistant/expose_entity/list`; `state_changed`,
  `entity_registry_updated` and `device_registry_updated` move the topology
  at run time; a controller's command leaves as `call_service`.
- **The exposure rule:** an entity is exposed when it is exposed to Assist
  in Home Assistant, or named in `INCLUDE` (entity ids or globs), and not
  named in `EXCLUDE`; disabled and hidden entities never are. The daemon
  never writes Home Assistant's exposure settings. `--dump-plan` prints
  every candidate entity with the rule's word and go-hamapping's verdict.
- **Reachability:** an entity's `unavailable` or `unknown` state makes its
  endpoint unreachable; while Home Assistant is away every endpoint is.
- **The web UI** (Ingress in the add-on): the pairing QR code, rendered in
  the browser, and the manual code, the commissioned fabrics, the
  candidate entities with their verdicts, the Home Assistant connection
  and the node's health; `GET /api/health`, `GET /api/plan`.
- **Configuration** from the environment and flags (`HA_URL`, `HA_TOKEN`,
  `LISTEN`, `PASSCODE`, `DISCRIMINATOR`, `VENDOR_ID`, `PRODUCT_ID`, `LABEL`,
  `STORE_PATH`, `INCLUDE`, `EXCLUDE`, `EXPOSE_ASSIST`, `LOG_LEVEL`,
  `WEB_LISTEN`, `WEB_ALLOW`), validated as a whole; the token is read from
  the environment only and never logged or stored.
- **Packaging:** the Home Assistant add-on (`addon/`, `repository.yaml`,
  host networking, Ingress, the Supervisor's WebSocket proxy), the
  distroless daemon image, release archives for linux amd64, arm64 and
  arm/v7.
- **Guards:** the import guard (`internal/arch`: go-fabric's facade only),
  per-package coverage floors, a fuzz target on the message decoder, the
  gitleaks history scan, both Docker builds in CI, the release dry run and
  the version check (`internal/version`, `addon/config.yaml` and this
  file agree).

The bridge carries the CSA test vendor and go-fabric's test attestation
chain: it is uncertified, and a controller may warn when pairing it.

[Unreleased]: https://github.com/thingfabric/go-ha2fabric/compare/v0.2.1...HEAD
[0.2.1]: https://github.com/thingfabric/go-ha2fabric/releases/tag/v0.2.1
[0.2.0]: https://github.com/thingfabric/go-ha2fabric/releases/tag/v0.2.0
[0.1.0]: https://github.com/thingfabric/go-ha2fabric/releases/tag/v0.1.0
