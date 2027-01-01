# Changelog

Changes to the **go-ha2fabric** Home Assistant add-on. The add-on version
tracks the project release; the project's
[changelog.md](https://github.com/thingfabric/go-ha2fabric/blob/main/changelog.md)
has the details.

## 0.22.0

- **Changed:** a class negated with `!` in `include` or `exclude` (`[!a]`) stops
  the start; write `[^a]`. Both lists are read in either case, and an `exclude`
  entry that matches no entity is named in the log.
- A choice in the web UI follows an entity whose id is renamed. After the update,
  look through the selection page if you renamed entities while the add-on was
  stopped.
- A light that a controller dims to off stays off.
- A command that hangs delays its own entity only. One that waited too long is
  not sent any more; locking, closing a valve and stopping a cover always are.
- An entity whose state is gone shows as unreachable at once.
- Ten seconds after a command the device shows Home Assistant's state again, so a
  command without effect does not leave a wrong value.
- A controller can no longer set a camera's microphone to muted: the add-on cannot
  mute the camera, and now says so.
- The add-on runs under a stricter AppArmor profile. If it stops or a function
  fails with `permission denied` in its log, report it with that log.
- "Sign out" in the web UI ends the session; what only an administrator may read
  leaves the page with the right.
- Updated libraries (go-fabric 0.52.0, go-hamapping 0.21.0, go-fabric-ui 0.37.0).

## 0.21.0

- **Changed:** a binary sensor whose state is `unknown` shows as unreachable
  until its next known state. It went on showing the last value, a door as
  closed or an alarm as normal.
- A cover, a valve and the level of a light or a speaker show no value while
  Home Assistant does not know their state.
- A valve refuses to open for a limited time, because Home Assistant's
  `open_valve` takes no duration.
- An air conditioner refuses a fan mode the entity does not list.
- An On or Off that failed at once no longer stays on the device in the
  controller.
- Updated libraries (go-fabric 0.51.0, go-hamapping 0.20.0).

## 0.20.0

- **Changed:** to pair a node, open its pairing window on the web UI's pairing
  page. Before, the window stayed open as long as nothing was paired. The
  option `window_while_unpaired` brings that back. Existing pairings are not
  affected.
- Updated libraries (go-fabric 0.50.0, go-fabric-ui 0.35.0).

## 0.19.0

- Pairing with an iPhone: the add-on answers a question that asks for a direct
  answer; an iPhone was seen failing to pair without it.
- The country code a controller sends while pairing is kept until the last
  controller is removed.
- After a restart, only the subscriptions that were still active are taken up
  again.
- Updated libraries (go-fabric 0.49.0, go-fabric-ui 0.34.0).

## 0.18.0

- A paired controller's change to the access list is refused when its fabric
  index is no number; the index was replaced before.
- Updated libraries (go-fabric 0.48.0, go-fabric-ui 0.33.0).

## 0.17.0

**Take a backup before the update.** The store is converted at the first start,
and 0.16.0 cannot open it afterwards. Paired controllers and devices stay.

- A failed pairing always counts towards the limit that closes the pairing window.
- A brightness step on a light whose level is not known is refused; the light went
  to the end of its range.
- Clearer messages in the web UI about pairing and about finding the node
  (go-fabric 0.47.0, go-fabric-ui 0.32.0).

## 0.16.0

- **Open issue** on a diagnostic report opens the bug form with the report
  in its **Generated diagnostic report** field, and the issue title tells
  reports apart (kind, code, role, failed step, date, id); go-fabric-ui
  0.30.0.

## 0.15.0

- A diagnostic report can be saved as a file (the public variant, without
  identifiers) to attach to an issue, and opening an issue saves it too
  (go-fabric 0.45.0, go-fabric-ui 0.28.0).

## 0.14.1

- Diagnostic reports: an IPv4 address with its port no longer stays in
  a report's public variant, and a race at startup is gone (go-fabric
  0.41.1, go-fabric-ui 0.24.1).

## 0.14.0

- Diagnostic reports: the web UI's Diagnostics page lists each node's
  reports, runs a diagnosis on demand and downloads a report in full or
  as a public variant without names and addresses, ready for an issue.
  Reports show how each entity was mapped and what Home Assistant
  answered to a controller's commands.
- New option `issue_url`: where "Open issue" files an issue; remove it to
  offer only "Copy issue text".
- Updated libraries (go-fabric 0.41.0, go-fabric-ui 0.24.0,
  go-hamapping 0.16.0).

## 0.13.3

- A cover that cannot open, close or move to a position now refuses those
  commands to the controller instead of a call Home Assistant rejects.
- Updated library (go-hamapping 0.15.3).

## 0.13.2

- A cover that cannot open (or close) now refuses that command to the
  controller instead of a call Home Assistant rejects; a cover with only
  a position moves to 100 (0) instead.
- Updated library (go-hamapping 0.15.2).

## 0.13.1

- A cover with only one tilt end (open or close) and no tilt position
  now refuses the other end to the controller instead of a call Home
  Assistant rejects.
- Updated library (go-hamapping 0.15.1).

## 0.13.0

- A bridge now waits for its entities from Home Assistant without a time
  limit (issue #101): until Home Assistant has answered, the web
  interface shows the bridge as pending, with the reason, and the bridge
  stays offline instead of starting empty after two minutes.
- Home Assistant backups no longer stop the add-on (issue #104): the
  add-on is backed up while it runs, so the controllers keep their
  connection during a nightly backup.
- The add-on talks to the Supervisor over its socket where the
  Supervisor offers one (issue #107), has its own AppArmor profile and
  the Supervisor's watchdog (issue #72), and no longer logs
  `sh: invalid number '--'` when it stops (issue #105).
- A cover that states where its slats are open and closed (for example
  open at 50 and closed at both ends) now shows its tilt by those
  positions in the controllers.
- Updated libraries (go-fabric 0.38.2, go-fabric-ui 0.23.0,
  go-hamapping 0.15.0, go-hamqtt 0.44.0, go-ha-catalog 0.6.1).

## 0.12.0

- Fixes Apple Home losing rooms and functions after a restart of the
  add-on (issue #99): each bridge now starts only after it has read its
  entities from Home Assistant. If Home Assistant does not answer within
  two minutes, the bridge starts without them and the web interface
  shows the warning `start_unsynced`; restart the add-on once Home
  Assistant is up.
- Updated libraries again (go-fabric 0.37.0, go-fabric-ui 0.21.0,
  go-hamapping 0.13.1, go-hamqtt 0.43.0, go-ha-catalog 0.6.0), with the
  product names of 0.11.0.

## 0.11.1

- Goes back to the libraries of 0.10.0 (go-fabric 0.36.0, go-fabric-ui
  0.20.0, go-hamapping 0.12.1). With 0.11.0, Apple Home showed bridged
  devices without their functions (issue #99). Go stays at 1.27.5.
- If Apple Home still shows devices without functions after this update,
  remove the bridge from Apple Home and pair it again.

## 0.11.0

- Updated libraries (go-fabric 0.37.0, go-fabric-ui 0.21.0,
  go-hamapping 0.13.1) and Go 1.27.5.
- A controller now shows a bridged device's model (from Home Assistant)
  as its product name, and no longer product names made up from the
  device's address or the bridge's own vendor and product ids. A
  controller may show the new values after it reads the bridge again.
  A backup before updating is still a good idea.

## 0.10.0

- Updated libraries (go-fabric 0.36.0, go-fabric-ui 0.20.0,
  go-hamapping 0.12.0). Nothing changes for Home Assistant, a controller
  or the web interface; a backup before updating is still a good idea.

## 0.9.0

- Updated libraries (go-fabric 0.34.0, go-fabric-ui 0.18.1,
  go-hamapping 0.11.2). A large Home Assistant syncs faster, a controller
  hears one change per state update instead of several, and a level
  command "with On/Off" to the minimum still turns the light off.
- The bridge's store is not upgraded this time; a backup before updating
  is still a good idea.

## 0.8.0

- **Home Assistant 2026.11 and entity names.** Home Assistant 2026.11 no
  longer says whether an entity is named together with its device; the
  bridge names such an entity "Device (Entity)" again, as before. On the
  first sync after Home Assistant moves to 2026.11 the devices whose label
  changes are replaced once: their endpoint numbers stay, nothing has to be
  paired again. Older Home Assistant versions keep their names.
- An entity whose state is `unknown` stays reachable; only `unavailable`
  makes it not responding in your controller.
- A command the bridge cannot hand on to Home Assistant is refused instead
  of answered with success: a cover without stop, a thermostat setpoint
  outside its limits, a speaker's volume without volume control.
- Updated libraries (go-fabric 0.31.0, go-fabric-ui 0.16.1,
  go-hamapping 0.11.1). Carbon dioxide, PM2.5 and PM10 sensors report their
  air quality; RGB lights take a colour temperature; a fan set to On or
  Smart reads back High or Auto. A cover without a position reports open
  or closed and moves to 0 % and 100 % only, **its features change once
  after the update**; **a battery can move once to another endpoint**.
- Cameras: at most 8 live views per camera and 4 per controller ecosystem.
  At the limit a new view ends one that showed no activity for a minute,
  of the same ecosystem or of one holding more than its share; otherwise
  it is refused.
- A remote or doorbell no longer reports a late press after Home Assistant
  was away, and a command sent while Home Assistant is away no longer
  shows its device as reachable with the state from before.
- The add-on's web UI listens only on the address the Supervisor gives the
  add-on, the label option takes 1 to 32 characters, and a stop gives the
  bridge its full 25 seconds to end in order.
- **No armv7 add-on any more**: Home Assistant publishes no armv7 base
  image; an armv7 installation stays at 0.7.0.
- The bridge's store is not upgraded this time; a backup before updating
  is still a good idea.

## 0.7.0

- **Take a backup before updating.** The add-on's store is upgraded at the
  first start and an older version cannot be expected to open it; to go
  back, restore the backup.
- **The add-on moved.** Its repository is now
  `https://github.com/thingfabric/go-ha2fabric` and its image
  `ghcr.io/thingfabric/go-ha2fabric-addon-{arch}`. **If you added the
  repository under its old address, keep it and update the add-on in
  place**: the old address redirects, and the update keeps the add-on's
  data and its pairings. Do not remove the old repository to add the new
  one: Home Assistant would install the add-on as a different add-on, with
  empty data, and every controller would have to be paired again. New
  installations add `https://github.com/thingfabric/go-ha2fabric`.
- Updated libraries (go-fabric 0.26.0 under its new name thingfabric.dev,
  go-fabric-ui 0.14.1 under thingfabric.dev, go-hamapping 0.7.1). Fans and climate fan modes map
  their percentages more closely; controllers see the bridge advertised as a
  bridge (Aggregator) whichever entity comes first, a bridged device's
  serial number as Home Assistant knows it, and a changed device's new
  values at once. A camera live view stays open as long as the controller
  keeps it; the sessions of a controller the bridge proved lost end, and
  any other abandoned one makes room once a camera holds 8.
- The web UI checks the address it is opened under; through Ingress nothing
  changes for you.
- The web UI's settings are for Home Assistant administrators only; this
  needs Supervisor 2026.10.4 or later, below that the web UI shows the
  status page only until the Supervisor is updated (the add-on notices
  within 10 minutes, no restart needed).
- The `passcode` option is optional now: left empty, the bridge picks a
  random passcode on its first start and keeps it. If you saved the
  add-on's options before 0.7.0, they still hold the old default
  `20202021` and the bridge warns; remove it or choose your own. If you
  never saved them, the update gives the bridge a random passcode, so an
  unpaired bridge shows new pairing codes. A paired bridge stays paired
  either way.
- The pairing codes appear in the log only while the bridge is not paired.

## 0.6.3

- Updated libraries (go-fabric 0.22.2, go-fabric-ui 0.9.2,
  go-hamapping 0.4.12): the releases fix only go-fabric's
  ESPHome Bluetooth proxy support, which the add-on does not use; no change
  in behaviour.

## 0.6.2

- Built with Go 1.27.4 (a security fix in its HTTP server).
- Updated libraries (go-fabric 0.22.1, go-fabric-ui 0.9.1,
  go-hamapping 0.4.11): the mDNS responder joins network
  interfaces that come up after the add-on started, and a bound Thread
  device behind a border router is reached again after the border router
  answered for it with its own host name.

## 0.6.1

- Erase finishes promptly again instead of sometimes waiting about 14
  seconds for a controller that does not answer.
- Updated libraries (go-fabric 0.21.0, go-fabric-ui 0.9.0,
  go-hamapping 0.4.10).

## 0.6.0

- `mdns_interfaces`: the network interfaces the bridge announces itself
  on, for a host on two networks whose router relays mDNS between them;
  empty is every interface.
- The status page counts `discards`: commands a controller sent that did
  nothing, such as an Off on a scene's plug.
- Erase brings the entities back under the first endpoint numbers again.
- Renaming a node in the web UI renames it in its controllers at once.

## 0.5.6

- Scripts, scenes and automations appear as plugs that always read off;
  switching one on in a controller runs the script, activates the scene
  or triggers the automation.

## 0.5.5

- Erase in the web UI: a node leaves its controllers, erases its store and
  comes back at once with its commissioning window open — for the
  configured node and every node created in the page.

## 0.5.4

- A cover with open and close only (a template cover with scenes) can be
  moved from a controller again: a position command opens or closes it,
  and a stop on a cover without stop does nothing instead of failing.

## 0.5.3

- The web UI creates further nodes, one per ecosystem with its own device
  selection; `node_limit` bounds how many (default 8).
- The web UI's Operation page shows the recent log and sets the log level
  until the add-on restarts.
- The bridge follows the host's network interfaces and re-announces itself
  when an address changes (go-fabric 0.18.0).

## 0.5.2

- A cover without a position (a garage door) now reaches your controller
  as a window covering that opens and closes (go-fabric 0.17.0).
- The web UI shows each endpoint's attributes and the node's event log
  (go-fabric-ui 0.5.0).
- The add-on's side panel is titled **Fabric Bridge**.

## 0.5.1

- The web UI keeps working when a newer go-fabric adds a field to the
  node's surface report (go-fabric-ui 0.2.9).
- A camera's refused `SolicitOffer` answers INVALID_IN_STATE instead of
  FAILURE (go-fabric 0.15.6).

## 0.5.0

- Cameras, opt-in: with the option `camera` on, a camera with a live
  stream reaches your controller as a Matter camera; Home Assistant
  (go2rtc) streams, the bridge relays the connection setup. Off by
  default until a live test with Apple Home has passed.
- The side panel is titled **Matter Server**.

## 0.4.0

- More Home Assistant entities reach your controller (go-hamapping 0.3.0):
  air quality, electrical, flow and soil sensors, buttons, event entities,
  selects, air conditioners with fan modes, robot vacuums, water valves,
  water heaters, speakers and TVs. Their controls call the matching Home
  Assistant actions.

## 0.3.7

- Library updates (go-fabric 0.15.4, go-fabric-ui 0.2.8). The Surface tab
  learns of every surface change the node makes, including reassemblies the
  host runs on its own, and shows the root endpoint.

## 0.3.6

- Library updates (go-fabric 0.15.3, go-fabric-ui 0.2.7). The node's surface
  report has its own page (Surface tab): effective surface per endpoint,
  decisions, withheld elements and announced changes.

## 0.3.5

- Library updates (go-fabric 0.15.2, go-fabric-ui 0.2.6). The status page shows
  the node's surface policies: specification level, controller profiles and
  enabled extensions.

## 0.3.4

- The log shows at start how many controllers are paired
  (`ha2fabric.fabrics count=…`). A start with `count=0` and an open
  commissioning window means no controller has paired or the store was
  lost; restoring the add-on from a backup taken while paired brings the
  pairing back.

## 0.3.3

- Library updates (go-fabric 0.15.1, go-fabric-ui 0.2.5). The selection
  page hides entities that cannot be mapped to an endpoint; a toggle above
  the list shows them again. A device whose exposed clusters or features
  change across a restart is announced to paired controllers through its
  ConfigurationVersion, so they reload it instead of showing stale data.

## 0.3.2

- Library updates (go-fabric 0.14.0, go-fabric-ui 0.2.4); nothing changes
  in use.

## 0.3.1

- Library updates (go-fabric 0.13.6, go-fabric-ui 0.2.3, go-hamqtt 0.39.0);
  nothing changes in use.

## 0.3.0

- The side panel is called **Matter Bridge**, and so is the default bridge
  label. If you never saved the add-on's configuration, controllers may
  show the new name after the update; the bridge stays the same and nothing
  has to be paired again. A saved label is kept.
- The web UI follows your Home Assistant theme from the first moment,
  including light and dark mode and custom themes.

## 0.2.3

- An entity deleted from Home Assistant gets a fresh endpoint number when
  it is created again; a disabled or hidden one keeps its number.
- A label name with a comma is one label in the web UI.

## 0.2.2

- The web UI shows the configuration's warnings: a label of
  `include_labels`/`exclude_labels` that names no Home Assistant label, and
  an overrides file that was moved aside at start.
- The labels filter offers single labels and matches an entity that
  carries the chosen one.
- A name typed in the web UI is the device's name in the controller as
  typed, without the device name in front.
- An entity turned off and on again keeps its endpoint number.

## 0.2.1

- The add-on has its icon and logo in the store.
- A device whose integration registered a numeric identifier no longer
  stops the sync (`bridge.sync_failed`, "cannot unmarshal number").

## 0.2.0

- Labels: `include_labels` and `exclude_labels` serve or hide the entities
  that carry a Home Assistant label (by name or id); a device's label counts
  for its entities.
- The web UI is the family's interface: pairing page with the window,
  fabrics, endpoints, diagnostics, and an entity selection that turns single
  entities on or off and renames them (`/data/selection.json`).
- A renamed entity id keeps its endpoint. This upgrade renumbers every
  endpoint once: controllers re-learn the bridged devices.

## 0.1.0

The first release: your exposed Home Assistant entities as one bridge for
Matter controllers, with a web UI showing the pairing code and every
entity's verdict.
