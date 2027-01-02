# Operations

What an operator of go-ha2fabric needs: the files it keeps, the ports and
addresses, mDNS, the token, the logs, the health endpoint, pairing and the
nodes created in the web UI. The
node's side of each is go-fabric's
[operations guide](https://github.com/thingfabric/go-fabric/blob/v0.27.0/docs/guides/operations.md);
this page is the daemon's version. Terms such as fabric, commissioning
window, bridged node and served surface are defined in go-fabric's
[glossary](https://docs.thingfabric.dev/reference/glossary/).

Platforms: the release archives, the plain image and the add-on for
linux amd64 and arm64 (aarch64) only; there are no 32-bit builds. An armv7
add-on installation stays at 0.7.0.

## Files

The daemon keeps two files for its configured node: the node's SQLite
store, `STORE_PATH`, and beside it `selection.json`, the web UI's
per-entity overrides. Each node created in the web UI (Nodes, below) adds
its pair in the same directory, `ha2fabric-<key>.db` and
`selection-<key>.json`, and `nodes.json` lists those nodes. Without `PASSCODE`, `passcode.json`
beside them holds the configured node's random passcode. `ha2fabric.db.daemon.lock`
beside the store is the running daemon's lock: a second daemon on the same
store ends with exit 1 before it changes a file (`ha2fabric.in_use`). The
file stays after a stop and holds nothing; a daemon that was killed leaves no lock.
Give each daemon a data directory of its own: two with different stores in one
directory both start, and then share the selection, the node list and the
passcode, which each of them writes as if it were alone.

| Where | Path |
| --- | --- |
| Add-on | `/data/ha2fabric.db`, the add-on's persistent data directory (`script/run.sh`) |
| Daemon image | `/data/ha2fabric.db`, the image's volume (`Dockerfile`) |
| Stand-alone | `ha2fabric.db` in the working directory, unless `STORE_PATH` says otherwise; started from another directory the daemon finds no store and is a new bridge. `ha2fabric.start` logs the whole path (`store`); As a service, below, sets it |

The store holds the fabrics with their operational keys, the access control
lists, the subscriptions to re-establish and the endpoint numbers of the
bridged entities. Losing it unpairs the bridge from every controller, and
the entities are numbered afresh from the first bridged number (2), as on
a new installation. Keep it on storage that
survives restarts and upgrades, protect it like a key (it holds private
keys unencrypted), back it up with the daemon stopped or hot (Hot backup,
below; the add-on is backed up hot), and never run two copies of one
store. A store that group or others may read — written by a version before
0.5.2, copied, restored — is set to 0600 at the start with its companions
and its snapshot (`ha2fabric.store_mode_tightened`); until then other users
of the system could read its keys, so where one may have, erase the node and
pair it again.

### Hot backup

A running daemon with `BACKUP_SOCKET` writes a consistent copy of every
store — `STORE_PATH`, `ha2fabric.db` and `ha2fabric-*.db` in its directory;
any other file there, a foreign `*.db` or `*.snapshot` too, is left alone —
when asked: `ha2fabric --backup snapshot --backup-socket <socket>`
writes them, `ha2fabric --backup remove --backup-socket <socket>` deletes
them. The copy of `ha2fabric.db` is `ha2fabric.db.snapshot`, of a web UI
node's `ha2fabric-<key>.db` `ha2fabric-<key>.db.snapshot`. The socket is
a Unix socket of mode 0600, removed at the stop. Its directory is created
with mode 0700; one that is there must belong to the daemon's user (or root)
and be writable for no one else, so `/tmp` is refused, and a socket another
daemon answers on is not taken over: in either case the log says so
(`ha2fabric.listener`), and the daemon runs without the socket. The
commands need neither the Home Assistant URL nor its token.
This is go-fabric's recipe (`docs/guides/persistence.md`, "Hot backup of a
running node", at v0.52.0):

- **What is copied.** A running node's store through go-fabric's
  `node.Node.SnapshotStore`: one read transaction, so the copy holds the
  whole store as of one moment; the node's writers wait under the busy
  timeout instead of failing; the copy is compacted and written
  atomically, mode 0600; a pending node's store the same way. A store no
  node holds — a node whose start failed or that did not come back from
  an erase, a store no node names —
  is copied the same way through a handle of its own, which plays back a
  journal a crash left. A store that is a symbolic link is followed; a
  directory under a store's name fails the request. While it runs, no node is created,
  renamed, erased or deleted, and it waits for one that is. The request is
  all or nothing: on a failure the copies already written are removed,
  the command prints the error and exits `1`, and the log says
  `ha2fabric.backup.snapshot_failed`; on success it prints
  `{"files": [...]}` and the log says `ha2fabric.backup.snapshot`. One
  backup's snapshots are written at a time; take one per backup.
  `--backup snapshot` waits up to a minute for the socket, which opens
  once every node is built, before any wait for Home Assistant; a pending
  node's store is copied through `SnapshotStore` as well, which waits for
  a Start under way.
- **Leave the live files out.** The backup excludes `*.db`,
  `*.db-journal`, `*.db-wal` and `*.db-shm` and keeps the `.snapshot`
  files; then `--backup remove` deletes them
  (`ha2fabric.backup.removed`), so no copy of the keys stays beside the
  stores. It exits `0` also when the daemon does not answer: then the
  snapshots stay, and the next start removes them.
- **Restore.** Put the backed-up directory in place without the live
  stores. At its start, before any store opens, the daemon renames each
  snapshot whose store is missing onto the store's name
  (`ha2fabric.backup.adopted`), removing that store's stale companions
  first, and the nodes start with the fabrics, keys and endpoint numbers of
  the snapshot, so the controllers do not pair again. A snapshot beside its
  live store is not adopted but removed (`ha2fabric.backup.snapshot_dropped`)
  once every node is built and SQLite's `quick_check` finds the store sound;
  a start that fails before that leaves every snapshot. A temporary file of
  an interrupted snapshot goes too (the daemon test
  `TestHotBackup` measures the cycle, the endpoint numbers included). The
  controllers a restored snapshot brings back include one that was removed
  after it was written: check the Fabrics page.
- **A damaged store.** A snapshot beside a store that is not sound is the
  good copy and stays: the start names it (`ha2fabric.store_damaged`; for the
  configured node, whose damaged store ends the daemon, the
  `ha2fabric.node` line), the hot backup and the stop leave it as it is and
  count it as that store's, and `--backup remove` spares it. The daemon does
  not go back to it by itself: stop it, move the damaged store and its
  `-journal`, `-wal` and `-shm` away and start again. Without a snapshot the
  damaged file goes into the backup as it is, so the other stores' backup
  does not fail with it.
- **While stopped.** With `SNAPSHOT_ON_STOP=true` the daemon copies every
  store to its snapshot once its nodes stopped
  (`ha2fabric.backup.stop_snapshot`), also one whose node did not stop in
  time: the copy is one consistent read. A store whose node is still being
  created, erased or deleted then is left out
  (`ha2fabric.backup.stop_snapshot_failed`). So a backup that
  excludes the live stores holds them while the daemon is stopped; the
  next start removes them. A daemon that ended without its stop (killed,
  crashed) wrote none: a backup of the stopped add-on then holds no store.
- **Erase and delete.** A snapshot is a copy outside go-fabric's erase: an
  erase deletes the node's snapshot with the reset, a deleted web UI node's
  goes before its store; when it cannot be removed, the delete fails with the
  store still there, and can be repeated. Whoever removes a store file by hand removes its
  `.snapshot` too — a snapshot left without its store is adopted at the
  next start and brings the old fabrics back.

The add-on wires it (`addon/config.yaml`): `backup: hot`, `backup_pre`
and `backup_post` run the two commands inside the running container, and
`backup_exclude` names the four patterns; `script/run.sh` sets
`BACKUP_SOCKET=/run/ha2fabric/backup.sock` and `SNAPSHOT_ON_STOP=true`.
What the Supervisor does with them, read in its source at 2026.12.1
(`supervisor/apps/app.py`): it runs `backup_pre` before and `backup_post`
after the copy only while the add-on runs, each through `docker exec` in
the running container (`_backup_command`, `begin_backup`, `end_backup`,
`:1760-1816`). A `backup_pre` that exits non-zero fails the add-on's part
of the backup before anything of it is written: the add-on is not in the
backup, no `backup_post` runs, and the Supervisor goes on with the other
add-ons (`backup`, `:1915-1946`; `backups/backup.py:710-719, 732-739`).
A `backup_post` that exits non-zero runs after the add-on's archive
(`<slug>.tar[.gz]`) is already written (`backups/backup.py:697-702`, `apps/app.py`
`:1878-1890`); the failure leaves the add-on out of the backup's metadata
(its list of add-ons, `ATTR_ADDONS`, `backups/backup.py:710`), not out of
its bytes. The Supervisor matches every `backup_exclude` pattern against
each file's full path as the Supervisor sees it — the add-on's data
directory on its side, not `/data` inside the container
(`_is_excluded_by_filter`, `:1818-1835`) — with Python's `PurePath.match`,
which compares a relative pattern from the right, so `*.db` names a file
by its name, never by a `/data/…` path. A restore empties `/data` and
copies the backup in (`restore`, `:2045-2056`). The Supervisor logs a
hook's output only when the hook exits non-zero, and then only at debug
level; at error level it logs the add-on and the exit code alone
(`:1763-1770`). The daemon's own lines above are in the add-on's log.

**The upgrade to 0.7.0 is one-way.** go-fabric v0.26.0 upgrades the store's
schema from version 7 to 12 at the first start, and an older daemon is not
expected to open the upgraded file. Take a backup before the update; to go
back to 0.6.x, restore the add-on together with its data from that backup
rather than installing the older version over the upgraded store. The same
holds for 0.17.0 (go-fabric v0.47.0): its first start moves the store to
version 13, and an older daemon refuses it.

A store that has lost its fabrics shows at start as `ha2fabric.fabrics
count=0` (with its own window, `commissioning.own_window.open` too),
although the entities are still listed. Restoring the add-on from a backup
taken while it was paired brings the store and with it the pairing back; the
entities keep their endpoint numbers. Pairing again instead gives the bridge
a new fabric, and every controller sees a new device.

**The start order.** A node starts only after its bridge has read Home
Assistant and applied the first batch of devices: starting re-establishes
the controllers' subscriptions from the store, and each one's first report
reads the endpoints present at that moment (go-fabric's cookbook "Embed in
a daemon", §4 at `v0.52.0`). A node started
before its devices tells every controller that the bridge has none, and
Apple Home may then drop the accessories' rooms (#99). So a node never
starts without them: the daemon builds every node and serves the web UI at
once, and each node stays **pending** — offline, nothing announced — until
its bridge applied Home Assistant's first list; the bridge's worker then
starts it, and no batch runs beside the start. There is no bound: with Home
Assistant away a node stays pending for as long as it is away. The log says
`ha2fabric.node_pending` with the `reason` when a node becomes pending, at
warn once more when it is still pending after two minutes, and
`ha2fabric.node_started` with `waited` when it starts. The web UI's status
page and `GET /api/v1/nodes` show `state: pending` and since when, and to an
administrator the reason: Home Assistant refuses the token, is not
connected, its list could not be read — retrying; the error is in the log
only, `bridge.sync_failed` —, or the list is being read. A Home Assistant
that is connected and still starting, or in recovery mode, is waited for in
the same way (What the daemon reads and writes). The node's other
routes answer `503 node_pending`. A node created in the web UI is answered
within 10 seconds, pending if Home Assistant has not answered by then; an
erased node's come-back is pending when the erase returns. A stop while a node is
pending is an ordinary stop.

**A start that fails** ends neither the daemon nor the other nodes. A reason
that can pass by itself — the port taken, the address not there yet, a full or
read-only disk, a store that is busy — leaves the node pending with that
reason and the status warning `node_start_retrying`, and it is tried again
after a pause that grows from a second to a minute (`ha2fabric.node_retry`,
once for each reason). Any other leaves the node off with `node_start_failed`
and what to do about it (`ha2fabric.node_start`). A start that go-fabric calls
incomplete runs the node, and `node_start_incomplete` names what is missing. A
node created in the web UI is not created when its first start fails. The web
UI's listener and the local socket follow the same rule
(`ha2fabric.listener_retry`, `ha2fabric.listener`; the warnings
`listener_retrying` and `listener_failed`). Only what the configured node
cannot be built without still ends the daemon at its start, with exit 1: its
store, `selection.json`, `nodes.json`, and a refused setting.

`selection.json` is `{"version": 2, "entities": {"<entity_id>": {"enabled":
true, "name": "…", "id": "<registry entry id>"}}}`, written atomically
and synced, the directory too, with mode 0600, and read at start. Its
last-good copy is `selection.json.bak`: before each write the file it replaces
is kept there, and at each start the file that was read. A temporary file (`selection.json.tmp-*`, `selection.json.bak.tmp-*`) that
a killed write left is removed. A file system that does not sync a directory is
logged (`selection.not_synced`) and otherwise accepted. A file or copy that is
there with a wider mode is set to 0600 at start (`selection.mode_tightened`).

Which entity a choice is for:

- **It belongs to the entity's registry entry** (`id`), which Home Assistant
  keeps when an entity id is renamed. So a choice follows a rename, and an
  entity that takes the old entity id does not inherit an "on". The key is
  only the entity id the entity was last seen under (its registry id once
  another entity with a choice has that entity id); the daemon rewrites it at
  the sync after a rename.
- **An entity without a registry entry** (YAML without a `unique_id`) is known
  by its entity id alone; its entry has no `id`. Its "on" holds only for an
  entity without a registry entry: give it a `unique_id`, and it has to be
  turned on again.
- **An "off" whose entity is gone** also holds for the entity that has its
  entity id now, until that one is chosen in the web UI.
- **A file of version 1** (go-ha2fabric up to 0.21.0; also as `.bak`, or
  restored from an older backup) knows entity ids only. The first sync after
  the start binds each choice to the entry its entity id has then
  (`selection.taken_over`); the old file is the last-good copy until the next
  write or start.
  Entity ids without a registry entry are named once in the log
  (`selection.no_registry_entry`); their choices are kept as those of entities
  without an entry, so none of them exposes a registered entity. After an
  entity was renamed while the daemon was stopped, or since the backup was
  made, look through the selection page: a file of version 1 cannot tell.
- **A downgrade to a version up to 0.21.0** reads this file leniently: it warns about
  the version (`selection.version`) and applies every choice under the entity
  id last seen, as it always did; it ignores a choice whose key is a registry
  id. Its next write drops the ids, and choices no longer follow a rename.

A file of a later version (a downgrade) is read leniently: its entities in this
shape apply, the rest is ignored, and the log (`selection.version`) and
the status page (`selection_corrupt`) say so until the next start; saving
the selection rewrites it as version 2; when nothing in it is understood
(`{}`, `null`), the warning says the overrides started empty. A file that
does not parse is renamed to `selection.json.corrupt-<unix seconds>`,
logged (`selection.corrupt`), and the last-good copy is read instead and
written back as `selection.json`, which loses at most the last change; a
missing `selection.json` beside a last-good copy is restored the same way
(`selection.missing`). To start without overrides, clear them in the web
UI, or delete `selection.json` and `selection.json.bak` together: deleting
`selection.json` alone restores the last-good copy. Only when that does not parse either does the
configured node start without overrides — and then entities turned off in
the web UI are exposed again wherever `EXPOSE_ASSIST`, `INCLUDE` and the
labels expose them; the status warning says so. A web UI node's rule is
its selection alone, so without overrides it exposes nothing. Keys that are
neither entity ids nor their entry's `id` are ignored and names longer than 256 bytes cut. The
add-on's backup holds the file with the store.

`nodes.json` is the node registry, `{"version": 2, "nodes": [{"key", "label",
"listen", "discriminator", "passcode", "created_at", "serial", "state",
"label_pending"}]}`: written
atomically and synced, the directory too, with mode 0600 — it holds the
nodes' passcodes, protect it like the store — and read at start, which also
removes a temporary file (`nodes.json.tmp-*`, `passcode.json.tmp-*`) that a
killed write left. A file system that does not sync a directory is logged
(`nodes.not_synced`) and otherwise accepted.

- **What is under way** is in the record. `state` is `creating` from before
  the node's first file until its store exists, and `deleting` from before the
  node leaves its fabrics until its last file is gone; `label_pending` is a name
  the node has not taken yet. So a create, a delete or a rename that a power
  failure or a kill cut short is finished at the next start: the node comes up, is
  removed (`ha2fabric.node_deleted` at warn), or gets its name.
- **`serial`** is a random serial number the node shows its controllers
  (BasicInformation's SerialNumber), so two nodes of one name no longer
  share a UniqueID. A node created by a version up to 0.22.0 has none and keeps the
  identity it has.
- **A damaged file** — it does not parse, or holds a node whose key, address,
  discriminator, passcode or serial number is unusable — is renamed to
  `nodes.json.corrupt-<unix seconds>` and logged (`nodes.corrupt`), and the
  last-good copy `nodes.json.bak`, kept as `selection.json`'s is, is read
  instead and written back; a missing file beside a copy is restored the same way
  (`nodes.missing`). The copy can lack the last change: the status warning
  `nodes_corrupt` says so until the next start. A node that was being deleted
  by the copy's word and whose store is there is kept (`nodes.delete_undone`).
  Without a usable copy the daemon starts with its configured node only.
- **A store that no node has** is never removed. The log
  (`ha2fabric.store_unlisted`) and the status page (`store_unlisted`) name
  each `ha2fabric-*.db` beside the store at every start, and no new node takes
  its key: restore `nodes.json` from a backup that lists it, with the daemon
  stopped, or move the store away. To start without any of these nodes, delete
  them in the web UI; deleting `nodes.json` alone restores the copy.
- **A file without a version** (go-ha2fabric up to 0.22.0) is read as it is and
  rewritten at the next change to a node. **A downgrade** to such a version
  reads this file and runs every node in it, also one whose delete was not
  finished — delete it again there; its next write drops the added fields,
  which a later upgrade does without. There a node shows no serial number, keeps
  its UniqueID and its pairings, and `nodes.json.bak` is not renewed. A file of a later version is read as far
  as this one understands it (`nodes.version`, and the status page).

A `nodes.json`, its copy or `passcode.json` that is there with a wider mode —
restored from a backup, copied from another host — is set to 0600 when it
is read, and so is one moved aside as corrupt (`nodes.mode_tightened`).
A node label in `nodes.json` with a control or bidirectional control character —
written by an older version — is used without those characters and logged
(`nodes.label_refused`); the node starts.
On Windows, which has no POSIX file modes, the ACL of the data
directory protects it, as it does the store: that is the service's
concern.

`passcode.json` is `{"passcode", "created_at"}`, written the same way
(atomically, 0600) on the first start without `PASSCODE`. One that does not
parse or holds an invalid passcode is renamed to
`passcode.json.corrupt-<unix seconds>`, logged (`nodes.passcode_corrupt`),
and a new one is drawn, which the status warning `passcode_replaced` says: the
codes noted before no longer pair the node; a paired node keeps its fabrics, since the passcode
opens only the node's own window (`WINDOW_WHILE_UNPAIRED`). One that
cannot be read, moved aside or written does not stop the daemon: the node
runs on a random passcode for that start only, logged at error
(`ha2fabric.passcode`) and shown as the status warning `passcode_not_kept`,
so an unpaired node's codes change at the next start until the directory
is fixed or `PASSCODE` set.

The daemon stores nothing else: not the token, not Home Assistant's
registry, not the states. Everything it knows about Home Assistant it reads
again on every connection.

## As a service

What starts the daemon again after a crash or a reboot is the host's: the
Supervisor for the add-on (Health), a restart policy for a container, a unit for
the release binary.

**A container** needs `--restart unless-stopped` and `--stop-timeout 30`, as in
the [README](../README.md#stand-alone), or for Compose:

```yaml
services:
  ha2fabric:
    image: ghcr.io/thingfabric/go-ha2fabric
    network_mode: host
    restart: unless-stopped
    stop_grace_period: 30s
    volumes:
      - ha2fabric:/data
    environment:
      HA_URL: ws://homeassistant.local:8123/api/websocket
      HA_TOKEN: ${HA_TOKEN}
volumes:
  ha2fabric:
```

To update it, pull the image, stop and remove the container and create it again
with the same command (`docker compose pull && docker compose up -d`): what the
bridge is lies in the volume. Copy the volume before an update whose changelog
entry calls it one-way. A directory of the host in place of the volume must
belong to the image's user, uid and gid 65532 (`sudo chown 65532:65532
<directory>`); otherwise the store does not open (`permission denied`) and the
daemon exits 1.

**The release binary** under systemd, in
`/etc/systemd/system/ha2fabric.service`:

```ini
[Unit]
Description=go-ha2fabric
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=/usr/local/bin/ha2fabric
# HA_URL, HA_TOKEN and what else is set; mode 0600.
EnvironmentFile=/etc/ha2fabric.env
DynamicUser=yes
StateDirectory=ha2fabric
Environment=STORE_PATH=/var/lib/ha2fabric/ha2fabric.db
Restart=on-failure
RestartSec=5
TimeoutStopSec=30

[Install]
WantedBy=multi-user.target
```

`STORE_PATH` is absolute, since the default is a file in the working directory.
To keep the store of a daemon run by hand, stop it and copy its files (Files)
there before the first start.

## Ports and addresses

| What | Default | Notes |
| --- | --- | --- |
| UDP `LISTEN` | `:5540` | Every Matter message. The add-on's `port` option sets it; change it when another Matter node on the same host uses 5540. |
| UDP each node's `listen` | the next free port above `LISTEN`'s | A node created in the web UI (Nodes, below); the add-on's host networking needs no mapping. It stays the node's, unless `LISTEN` is set to it: then the node gets the next free one, written to `nodes.json`, and `ha2fabric.node_port_moved` and the status warning `node_port_moved` name both. Its controllers find it there over mDNS. |
| TCP `LISTEN` | off; on with `CAMERA` | Matter over TCP on the same port, for a camera's signals (Cameras, below; go-fabric `docs/guides/operations.md:73, 77` at v0.52.0). |
| UDP 5353, `224.0.0.251`, `ff02::fb` | — | mDNS, below. |
| IPv6 on the LAN | required | Matter's operational network is IPv6. |
| TCP `WEB_LISTEN` | `127.0.0.1:8099`, the image's too; add-on `0.0.0.0:8486` | The web UI. Empty disables it. The image keeps it on loopback: `-e WEB_LISTEN=0.0.0.0:8099` (with `WEB_ALLOW` for `WEB_ADMIN`) opens it to the network. Reached by a DNS name, the name must be in `WEB_ALLOWED_HOSTS` (The web UI, below). |
| Outbound WebSocket | `HA_URL`; add-on `ws://supervisor/core/websocket` | Home Assistant's WebSocket API. |
| Outbound HTTP | derived from `HA_URL` | The camera proxy's stills, only with `CAMERA` (Cameras, below). |

**Host networking.** Controllers find the bridge over mDNS and talk to it over
UDP on the LAN, so the daemon needs the host's network: the add-on sets
`host_network: true`, the image runs with `--network host`. A consequence for
the add-on: its web UI listens on the host too. Home Assistant's Ingress
requires that only its proxy, `172.30.32.2`, reaches it ([add-on presentation,
"Ingress"](https://developers.home-assistant.io/docs/apps/presentation#ingress)),
so the add-on sets `WEB_ALLOW=172.30.32.2` and the daemon refuses every other
client with 403. In add-on mode (`SUPERVISOR_SOCKET` naming a path that exists,
or `SUPERVISOR_TOKEN` set; The token, below) the daemon holds that itself:
`WEB_ALLOW` defaults to `172.30.32.2`, and any other value is refused at start.
The add-on also binds the web UI to the address the Supervisor gives it
(`ip_address` of `GET /addons/self/info`, the Supervisor network's gateway,
where the Ingress proxy connects; `ha2fabric.web_listen` in Logs). While it
cannot be read, after five seconds, the web UI listens on every interface, with
that line at warn and the status warning `addon_address_unknown`; the daemon
goes on asking and moves the listener once it knows. The bind takes the
listener off the addresses the LAN reaches; the client filter stays either way. Stand-alone, `WEB_ALLOW` takes any
list of client addresses. A peer on the LAN that forges the source address
`172.30.32.2` cannot complete a connection: that address is on the Supervisor's
internal network (`172.30.32.0/23`), so the host sends its answer there and not
back to the LAN; a host with reverse-path filtering drops such a packet on
arrival already. (An argument from the addresses, not yet measured on Home
Assistant OS.)

## mDNS

The node runs its own DNS-SD responder: `_matterc._udp` while its
commissioning window is open, `_matter._tcp` once a controller has paired,
and the discriminator subtype Apple Home and Google Home browse for. A host
with avahi-daemon keeps it running beside it. Without multicast between the
daemon and the controllers (a container without host networking, a VLAN
boundary, a Wi-Fi network that filters multicast) no controller finds the
bridge.

**Interfaces** (`MDNS_INTERFACES`, the add-on's `mdns_interfaces`; empty is
every multicast-capable interface). The responder announces and answers on
the named host interfaces alone, with their addresses (go-fabric
`node.MDNS.Interfaces` since v0.19.1, `node.MDNSResponder.Interfaces` since
v0.36.0); every node of the daemon, the
configured one and the registry's, uses the same list. The UDP listen
socket is not scoped by it. The case is a dual-homed host behind an mDNS
reflector (go-ha2fabric#40: a Home Assistant OS host on a home VLAN and an
IoT VLAN, whose gateway's mDNS proxy relays the record set it hears on one
VLAN onto the other): the controllers then see the bridge with both
networks' addresses and may try the one they cannot reach. Naming the
interface on the controllers' network keeps the other network's addresses
out of the records. An empty or doubled name is refused at start; a name
the host does not have is allowed (an interface may appear later), and
go-fabric's diagnosis (`Node.DiagnoseMDNS`) reports it, as it reports a
named container bridge (`docker0`, `hassio`, which stays filtered) and a
named interface without an address: at start as one
`ha2fabric.mdns_interface` warning per finding (Logs, below), and on the
web UI's mDNS page.

## The token

The daemon reaches Home Assistant as an administrator:

- **In the add-on** through the Supervisor's proxy (`homeassistant_api: true`),
  which gives an add-on an administrator's rights ([add-on
  communication](https://developers.home-assistant.io/docs/apps/communication)).
  The daemon takes the Supervisor's Unix socket when the Supervisor mounts one:
  `SUPERVISOR_SOCKET` (`/run/supervisor/api/supervisor.sock`) naming a path that
  exists makes add-on mode, and every request to the Supervisor — the WebSocket
  proxy `/core/websocket`, the camera proxy under `/core/api/`, `GET /info`,
  `GET /addons/self/info` — goes over that socket at the paths of
  `http://supervisor/`. The socket identifies the add-on by itself, so no token
  is needed there; the WebSocket proxy still asks for an auth message and
  ignores its token, and the daemon sends an empty one when it has none. A
  connection that answers `auth_ok` at once, without asking, is taken as
  authenticated. Without the socket the daemon takes the TCP path as before,
  authenticated with `SUPERVISOR_TOKEN`, which the Supervisor injects only while
  the add-on keeps its deprecated TCP API; with both, the socket is used and the
  token sent along. The token is never logged or stored, and it goes to the
  Supervisor's address only: with an `HA_URL` of its own the add-on needs an
  `HA_TOKEN`, without which it does not start.
  `HOMEASSISTANT_API_SOCKET` is not used: no Core release binds it yet.
- **Stand-alone** with `HA_TOKEN`, a long-lived access token created on a
  Home Assistant user's profile (Security tab). The user needs to be an
  administrator: `homeassistant/expose_entity/list` is an administrator's
  command
  (`homeassistant/components/homeassistant/exposed_entities.py:585-591`
  at 2026.12.2); the four events the daemon subscribes to are on the
  subscribe allowlist (`homeassistant/auth/permissions/events.py:30-50`).

Either token is read from the environment only — there is no flag for it,
so it never shows in the process list — sent in the WebSocket auth message
(and, with `CAMERA`, as the camera proxy's `Authorization: Bearer` header),
and never logged or written to disk. The daemon only reads Home Assistant
and calls the services of the entities it serves; it never writes the
exposure settings or the registries.

The token is only as private as the hop it crosses. `HA_URL` with
`wss://` sends it over TLS, with the certificate verified; with `ws://` it
crosses the network unencrypted, and anyone who can read or answer for that
host on the network gets an administrator's token. The add-on's hop is the
Supervisor's internal name (`ws://supervisor/core/websocket`). Stand-alone,
use `wss://` where Home Assistant has TLS, or run the daemon on Home
Assistant's host (`ws://127.0.0.1:8123/api/websocket`); with `ws://` to
any other host the daemon starts but logs `ha2fabric.token_in_clear` and
shows the warning `token_in_clear` on every status page. Neither the
WebSocket handshake nor the camera proxy's request follows a redirect: an
`HA_URL` that answers with one fails to connect (`ha.disconnected`, naming
the redirect), so set it to the final address. `HA_URL` must name a host and carry no user or password; the log
shows it without a query. The WebSocket handshake and the camera proxy's
request take a proxy from the environment (`HTTP_PROXY`, `HTTPS_PROXY`,
`NO_PROXY`, Go's rules): set one only for a proxy trusted with the token,
or list Home Assistant's host in `NO_PROXY`. The add-on's call to the
Supervisor (`GET /info`) takes no proxy and follows no redirect.

`wss://` verifies Home Assistant's certificate against the system's roots;
there is no option to skip the check. A certificate from a private
certificate authority (a home CA, a self-signed one) is trusted on Linux
through Go's `SSL_CERT_FILE` (a PEM bundle, in place of the system's) or
`SSL_CERT_DIR` (a directory of them); in the image, mount the bundle and
set the variable (`-v /path/ca.pem:/ca.pem:ro -e SSL_CERT_FILE=/ca.pem`).

## What the daemon reads and writes

| Command | When | Home Assistant core at 2026.12.2 |
| --- | --- | --- |
| `auth` | each connection | `websocket_api/auth.py:25-46` |
| `subscribe_events` `state_changed`, `entity_registry_updated`, `device_registry_updated`, `label_registry_updated`, `core_config_updated` | each connection | `websocket_api/commands.py:192-231`; `helpers/label_registry.py:23-26`; `core.py:589-591, 626-628` |
| `config/entity_registry/list`, `config/device_registry/list`, `config/area_registry/list`, `config/label_registry/list`, `get_states`, `get_config`, `homeassistant/expose_entity/list` | each connection and each registry change, one read shared by every node on the connection, `get_config` first; a sync that failed is retried after 5 s, doubling to 5 minutes | `config/entity_registry.py:43-68`, `config/device_registry.py:75-101`, `config/area_registry.py:23-37`, `config/label_registry.py:26-40`, `websocket_api/commands.py:463-479, 752-760`, `homeassistant/exposed_entities.py:585-610` |
| `entity/source`, `subscribe_entities`, `unsubscribe_events` | in place of `get_states`, once that was too large to arrive (below) | `websocket_api/commands.py:532-625, 947-975, 325-342` |
| `get_config` | every 30 s as well, while Home Assistant is connected and not ready (below) | `websocket_api/commands.py:752-760`, `core_config.py:712-714` |
| `homeassistant/expose_entity/list` | every 15 s as well, with `EXPOSE_ASSIST`, one read shared by the nodes (Exposure without a registry entry) | `homeassistant/exposed_entities.py:182-247, 585-610` |
| `call_service` | a controller's command | `websocket_api/commands.py:345-374` |
| `ping` | every 30 s | `websocket_api/commands.py:824-830` |
| `camera/webrtc/offer`, `camera/webrtc/candidate`, `unsubscribe_events` | a controller's camera session, with `CAMERA` | `camera/webrtc.py:252-303, 333-348`, `websocket_api/commands.py:325-342` |
| `GET /api/camera_proxy/<entity_id>` (HTTP) | a controller's snapshot, with `CAMERA` | `camera/__init__.py:338-394` |

A connection that drops is retried with a back-off that doubles from one
second to one minute; it starts again at one second only after a
connection that stayed up longer than a minute, so a connection that
authenticates and drops at once is not retried every second. A token Home
Assistant refuses (`auth_invalid`) is retried after five minutes, doubling
to hourly, and shown as the status warning `ha_token_refused` until an
authentication succeeds (`ha.token_refused` in the log); the daemon keeps
running, and every device stays and is unreachable. After each reconnect the
daemon reads everything again, the states before the registries.

Home Assistant answers before it is ready. While its state is `NOT_RUNNING`, a
registered entity whose integration is not set up yet has no state (at the start
event Home Assistant writes `unavailable` for each,
`helpers/entity_registry.py:3029-3039`); in recovery mode its
entity, device and label registries are empty
(`bootstrap.py:492-504`, `helpers/registry.py:91-98`). Read as they are,
these lists would take every device off the controllers. The bridge
therefore treats a Home Assistant whose state is not `RUNNING`, or that is in
recovery mode, as one that is away: every device stays and is unreachable,
no command is sent to Home Assistant, none is added or removed, and a node that has not
started waits. It reads again at `core_config_updated`, which Home Assistant
sends when it has started, and every 30 seconds besides. There is no limit to
the wait. The log says `bridge.waiting` once; the status page shows
`ha_recovery_mode` at once and `ha_starting` when the start takes longer than
five minutes. The two intervals are this daemon's judgement.

An entry that does not
decode (a field of an unexpected type) costs that entry, not the whole
list, and `ha.entry_skipped` is logged once per list. A state's entity
stays out until its next state. An entity registry entry's entity, and
every entity of a device registry entry, is not exposed while the entry
does not decode — its hidden and disabled flags and its labels are
unknown — and the web UI shows why. An exposed entity that had no state gets
its device with its first state; when the states Home Assistant lists do not
have it then either, the daemon reads again after 5 s at the earliest,
doubling to 5 minutes. An entry whose id cannot be read
fails the sync. A label registry entry that does not decode fails the
sync while `INCLUDE_LABELS` or `EXCLUDE_LABELS` name labels (an exclude
label would exclude nothing), and is left out otherwise; so is an area.
A state over 256 KiB is read without its attributes (`ha.state_oversized`),
and its entity is unmappable with the plan line "state over 256 KiB": its
endpoint is removed rather than built from a state without its
description, and a state under the cap brings it back on its number.

Home Assistant sends all states in one message and bounds neither their
number nor their attributes, so large attributes of one entity must not cost
the others their state. The daemon holds at most 64 MiB of a message. Beyond
32 MiB each state's attributes may take less the fuller the message is (a
128th of the room left, this daemon's own figure), so large ones are dropped
as above and ordinary ones stay. In the add-on the Supervisor's proxy ends the
connection at a message over 64 MiB (`homeassistant/websocket.py:43` at
35a0ef4). The daemon then reads the states in parts for as long as it runs
(`ha.states_in_parts`, once): `entity/source` for the entity ids and
`subscribe_entities` for 200 of them at a time, fewer when a part is too large
as well; each time costs one reconnect. A state set over Home Assistant's REST
API without an entity behind it is not read then. What to do:
`ha.state_oversized` names each entity with large attributes; make them
smaller at their source — a JSON attributes topic, a template — or
disable the entity. Three things are not covered: a single state of 64 MiB or
more, and one `state_changed` with the old and the new state together that
large, end the connection in the add-on each time; and a registry list that
large fails every sync, with `… exceeds the read limit of 67108864 bytes` on
the status page as `sync_failed`, while the connection stays.
Of the changes waiting to be applied each node holds at most 16 MiB; what
comes beyond is read by the re-sync that `bridge.queue_full` announces.
Home Assistant's error text is cut to 512 bytes in errors, the log and the
status.

## Logs

The daemon logs to standard error in slog's text form, at `LOG_LEVEL`
(`debug`, `info`, `warn`, `error`); the node logs through the same handler.
The web UI's Operation page shows the newest records the daemon keeps in
memory (go-fabric's log ring) and streams new ones; an admin can change the
level there, which moves standard error's level too, until the daemon
restarts.
The lines to know:

| Message | Level | Meaning |
| --- | --- | --- |
| `ha2fabric.fabrics` | info | The fabrics the store holds, at start: `count`, and per fabric its index, vendor id and label. `count=0` means no controller has paired — or the store was lost; see Files. |
| `ha2fabric.pairing` | info | At start and after an erase: the manual code and the QR payload while the node has no fabric; a paired node logs only `fabrics=<n>` and that the codes are on the administrator's pairing page. |
| `ha2fabric.node_pending` | info, warn | A node is pending, offline until its bridge applied Home Assistant's first list (`reason`; `node=<key>` for a registry node); at warn once when it is still pending after two minutes (`waited`). See Files, the start order. |
| `ha2fabric.node_started` | info | A pending node started after its first list was applied (`waited`; `node=<key>` for a registry node). |
| `ha2fabric.node_retry` | warn | A node did not start for a reason that can pass (`error`); it stays pending and is tried again. Once for each reason (Files, A start that fails). |
| `ha2fabric.node_start` | error | A node did not start for a reason that lasts (`error`; `node=<key>` for a registry node): it is off until the daemon restarts, with the status warning `node_start_failed`; the `hint` says what to do. |
| `ha2fabric.node_start_incomplete` | warn | A node runs, and something of its start failed (`error`), a fabric that did not load, say; the status warning has the same name. |
| `ha2fabric.node_port_moved` | warn | At start: a registry node (`node`) had the configured node's address (`from`) and listens on another (`listen`; Ports and addresses). |
| `ha2fabric.node` | error | The configured node could not be built (`error`): its store did not open, say; the daemon exits 1. |
| `ha2fabric.listener_retry` | warn | The `listener`, the web UI's or the local socket, is not open for a reason that can pass (`error`), or failed while it served; it is opened again. Once for each reason; `ha2fabric.listener_open` says when it is open again (`waited`). |
| `ha2fabric.listener` | error | The `listener` cannot be opened for a reason that lasts (`error`); the daemon and its nodes run without it. |
| `ha2fabric.passcode_created` | info | Without `PASSCODE`, the configured node's random passcode was drawn and written to `passcode.json` (`file`); once, on the first start. |
| `ha2fabric.passcode_test_value` | warn | `PASSCODE` is the public test value 20202021 (Pairing). |
| `ha2fabric.token_in_clear` | warn | `HA_URL` is `ws://` to a host that is neither loopback nor the Supervisor (`host`; The token). |
| `ha2fabric.supervisor` | info, warn | Add-on: the Supervisor's `version` and whether the web UI has an `admin` (2026.10.4 or later; a pre-release of 2026.10.4 counts as older); at warn when it is older; read again every 10 minutes (`recheck_in`), also once it passed: a Supervisor downgraded below 2026.10.4 takes the administrator away again. Logged when the version or the verdict changes. |
| `ha2fabric.web_listen` | info, warn | Add-on: the web UI's address, the Supervisor's address of the add-on (`listen`); at warn when it was not read (`error`) and the web UI listens on every interface (Ports and addresses). |
| `web.server_error` | warn | An error of the web server or the local socket's (`error`): an accept that failed, a handler that panicked. One line per minute and kind; `dropped` counts those left out since the last. |
| `web.connections_refused` | warn | The web server closed connections because too many were open (`clients`: `admitted`, `loopback` or `refused`, those `WEB_ALLOW` does not list; the `last` address; how many since the last line, `refused`). At most one line per minute and kind (The web UI). |
| `ha2fabric.supervisor_unreadable` | warn, then debug | Add-on: `GET /info` failed (`error`); retried every 30 s, every 10 minutes once a version was read; until a version is read the web UI is the status page only, and a gate that passed stays open. |
| `ha2fabric.node_erased` | info | A node was erased in the web UI (`node=<key>` for a registry node): `fabrics_removed`, `elapsed`; the node comes back next, with `ha2fabric.fabrics count=0` and `ha2fabric.pairing`. At warn with `error` when the reset failed part-way. |
| `ha2fabric.in_use` | error | Another daemon runs on this `store`; this one changed nothing and exits 1 (Files). |
| `ha2fabric.not_locked` | warn | The daemon could not take its lock beside the `store` (`error`), in a directory it cannot write, say; it goes on without (Files). |
| `ha2fabric.store_unlisted` | warn | At every start: a `store` that no node in `nodes.json` has; its node does not run and the file stays (Files). |
| `ha2fabric.node_delete` | error | At start: a `node` whose delete was cut short could not be removed completely (`error`); it stays listed, off (Nodes). |
| `ha2fabric.node_record` | warn | A `node` runs, and its new name or the end of its create could not be recorded or handed over (`error`); done when it is built next (Files). |
| `nodes.corrupt` | error | `nodes.json` was damaged and was moved aside (`moved_to`); `restored` names the last-good copy read instead, empty when none could be (Files); also on the web UI's status page. |
| `nodes.missing` | error | `nodes.json` was missing beside its last-good copy or one moved aside; `restored` as above (Files); also on the web UI's status page. |
| `nodes.version` | warn | `nodes.json` is of a later version (`version`) and was read as far as it is understood (Files); also on the web UI's status page. |
| `nodes.delete_undone` | warn | The last-good copy says that a `node` was being deleted and its `store` is there: the node is kept (Files). |
| `nodes.not_moved`, `nodes.restore_failed`, `nodes.backup_failed`, `nodes.temporary_files` | warn | As the `selection.` lines of these names, for `nodes.json`. |
| `ha2fabric.node_limit` | warn | At start: `nodes.json` holds more nodes (`nodes`) than `NODE_LIMIT` (`limit`) allows; all start, the web UI creates no more (Nodes). |
| `nodes.label_refused` | warn | A node's label in `nodes.json` (`node`) carries a control or bidirectional control character; the node runs with it cleaned (`label`) until it is renamed in the web UI (Files). |
| `nodes.not_synced` | warn | The data directory did not sync (`error`) after `nodes.json` or `passcode.json` was written or a deleted node's files were removed: the change is made, but a power failure may undo it (Files). |
| `ha2fabric.store_mode_tightened` | warn | At start: a store, one of its companions or its snapshot (`file`) had a mode wider than 0600 (`was`) and was set to 0600; `ha2fabric.store_mode_wide` when that failed (Files). |
| `ha2fabric.store_damaged` | error | A `store` is not sound (`error`); its `snapshot` is kept as the copy to come back from (Hot backup, A damaged store). |
| `ha2fabric.backup.adopted` | warn | At start: a snapshot without its store became the store, as after a restore; the controllers paired when it was written have access (Hot backup). |
| `nodes.mode_tightened` | warn | `nodes.json` or `passcode.json` (`file`) had a mode wider than 0600 (`was`) and was set to 0600 (Files). |
| `ha2fabric.stop_budget` | warn | At stop: the web server or the Home Assistant connection did not end within the budget; the nodes stop anyway (Erase and factory reset). |
| `ha2fabric.stop_overrun` | warn | At stop: a node's stop did not end with its budget; the daemon writes its snapshots (`SNAPSHOT_ON_STOP`) and ends without waiting for it. |
| `ha2fabric.listener_stop` | warn | At stop: the `listener` was not closed cleanly (`error`), e.g. a request still open at its deadline. |
| `ha2fabric.node_lost` | error | The node did not come back after an erase (`node=<key>` for a registry node). The daemon keeps running; the status page shows `node_erase_failed`. See Erase and factory reset. |
| `ha2fabric.mdns_interface` | warn | At start, with `MDNS_INTERFACES` set: go-fabric's diagnosis of the list (`code`: `interface_not_found`, `interface_filtered`, `interface_no_addresses`; `node=<key>` for a registry node). See mDNS. |
| `ha.connected` / `ha.disconnected` | info / warn | The Home Assistant connection. |
| `ha.token_refused` | warn | Home Assistant refused the access token (`auth_invalid`); retried after `retry_in` (five minutes, doubling to an hour). Also the status warning `ha_token_refused`. |
| `ha.entry_skipped` | warn, then debug | An entry of a list (`command`) did not decode and was skipped (`skipped` of `of`, the first `error`); at warn the first time per list. What it means for the entities: What the daemon reads and writes. |
| `ha.states_in_parts` | warn | All states together did not fit one message (`error`); they are read in parts from now on (What the daemon reads and writes). |
| `ha.message_too_large` | warn | A command's result was over 64 MiB and was read past (`max`); the command failed, the connection stays. |
| `ha.state_oversized` | warn, then debug | A state over 256 KiB, or one with large attributes among states that are too large altogether (`entity_id`, `bytes`, `max`), in `get_states` or a `state_changed`; its attributes were dropped, and the entity is unmappable until a state under the cap (its plan line says so). At warn the first time per entity (a `state_changed` once for each node's bridge). |
| `bridge.synced` | info, debug | A sync: candidates, devices, endpoints added, replaced, removed. At debug when it changed no endpoint and the one before it succeeded. |
| `bridge.waiting` | warn | Home Assistant is connected and not ready (`reason`): it is still starting or in recovery mode. Every device stays and is unreachable until it is (What the daemon reads and writes). Logged when the reason changes; the next `bridge.synced` ends it. |
| `bridge.sync_failed` | error | A sync could not read Home Assistant (`error`); the endpoints stay as the last sync left them. A batch go-fabric refused in part (`bridge.batch`) counts as a failed sync too. While Home Assistant stays connected it is tried again after 5 seconds, doubling to 5 minutes, until a sync succeeds; from the second failure in a row the status page shows `sync_failed`. |
| `bridge.queue_full` | error | Home Assistant sent events faster than the bridge applies them; a re-sync follows once the queue is drained. One line at the first dropped event, then one every 10 seconds with the count (`dropped`) while events keep being dropped. |
| `bridge.command_dropped` | error | More than 16 commands of one entity (`entity`) were waiting; the oldest that sets no value was dropped (Commands). Logged as `bridge.queue_full` is: the first (`entity`), then a count every 10 seconds. |
| `ha2fabric.bridge_stop_overrun` | warn | A node's bridge did not end within a stop's or an erase's budget (a camera session whose controller went away); the node is stopped without waiting for it. |
| `bridge.upstream_unusable` | warn | Home Assistant is away; every endpoint is unreachable. |
| `bridge.build_refused` | warn | go-fabric refused one entity's declarations (`entity`, on the endpoint of `endpoint`: the entity itself, or the primary it rides on); that entity is unmappable with the refusal as its reason, and the device's other entities, its endpoint's primary and other riders included, are built without it. |
| `bridge.build_failed` | warn | go-fabric refused a device go-hamapping planned and named no entity; its entities have no endpoint (the plan says why). |
| `bridge.call_service_failed` | warn | A controller's command failed in Home Assistant; the entity's state goes back onto its endpoint. |
| `bridge.command_refused` | warn | A controller's command was answered with a failure (`reason`): Home Assistant is not connected or was not read again yet after an outage, or the entity is not exposed (Commands). One line at the first, then every 10 seconds the count (`dropped`). Counted as a command error. |
| `bridge.command_unserved` | warn | A controller's command that waited was not sent (`reason`): meanwhile its entity left the bridge, the entity id went to another entity, or the connection to Home Assistant was lost (Commands). Counted as a command error; the device shows Home Assistant's state again. |
| `bridge.command_expired` | warn | A controller's command had waited too long to be sent, or Home Assistant did not answer in time (`call`, `waited`, `max`, `error`; Commands). Counted as a command error; the device shows Home Assistant's state again. |
| `bridge.batch` | error | go-fabric refused part of a sync's batch (the operation and the key); the batch's other operations are applied (a batch is not a transaction). It counts as a failed sync: what it refused is tried again with `bridge.sync_failed`'s back-off, and the status shows it as `sync_error` until a sync succeeds (`sync_failed` from the second in a row). |
| `bridge.commands_unsent` | warn | The node stopped while commands of an entity waited (`entity`, `commands`, `services`): they were not sent (Commands). |
| `bridge.command_unmapped` | warn | A command the daemon's service table has no service for; the device shows Home Assistant's state again. |
| `bridge.command_discarded` | info | A controller's command the entity has no action for (`entity`, `cluster`, `command`): an Off or OffWithEffect on a scene's, script's, automation's or button's plug. It was answered with success and nothing was called — the controller's "done" changed nothing. Counted as `discards` in the status JSON (`counters`) and on the status page, over every node (Health). |
| `bridge.label_unresolved` | warn | A label of `INCLUDE_LABELS`/`EXCLUDE_LABELS` names no Home Assistant label; it is used as a label id, or follows a renamed label by its id; an exclude label that names no label excludes nothing. Logged when the set changes; also on the web UI's status page. |
| `bridge.label_ambiguous` | warn | A label of `EXCLUDE_LABELS` can name several Home Assistant labels; each of them excludes (Labels). Also on the web UI's status page. |
| `bridge.exclude_unmatched` | warn | An entry of `EXCLUDE` matches no entity and excludes nothing: a typo, or an entity that is gone. Also on the web UI's status page (`exclude_unmatched`). |
| `bridge.pattern_not_negated` | warn | A pattern of `INCLUDE` or `EXCLUDE` has a class such as `[!a]`, which does not negate: it matches the characters it lists, `!` and `a`. Write `[^a]` to match every other character; a pattern that is meant as it reads can list the `!` later in the class (`[a!]`). Also on the web UI's status page (`pattern_not_negated`). |
| `bridge.selection_applied` | info | The web UI stored overrides. |
| `bridge.forget` | info | An entity removed from Home Assistant's registry: its endpoint number is forgotten (`entity`, `key`); created again, it gets a fresh one. |
| `selection.corrupt` | warn | `selection.json` did not parse and was moved aside (`moved_to`); `restored` names the last-good copy read instead, empty when none could be (Files); also on the web UI's status page. |
| `selection.taken_over` | info | The choices of a `selection.json` that knew entity ids only (`choices`) were bound to the registry entries (Files). |
| `selection.no_registry_entry` | warn | At that takeover: choices for entity ids without a registry entry (`entities`); they are kept by entity id and expose no registered entity (Files). |
| `selection.write_failed` | warn | `selection.json` could not be written after a takeover or a rename (`error`); the choices hold, and the next sync tries again. |
| `selection.version` | warn | `selection.json` is of another version (`version`) and was read leniently (Files); also on the web UI's status page. |
| `selection.missing` | warn | `selection.json` was missing beside its last-good copy; `restored` names the copy read and written back, empty when it could not be read (Files); also on the web UI's status page. |
| `selection.not_moved` | warn | A damaged `selection.json` or last-good copy (`file`) could not be moved aside (`error`); it stays as it is, and is not overwritten (Files). |
| `selection.restore_failed` | warn | The last-good copy read at start could not be written back as `selection.json` (`error`); the next start reads the copy again. |
| `selection.backup_failed` | warn | The last-good copy could not be written before a change (`error`); the change itself is stored. |
| `selection.not_synced` | warn | The data directory did not sync (`error`) after `selection.json` or its last-good copy (`file`) was written: the change is made, but a power failure may undo it (Files). |
| `selection.temporary_files` | warn | A temporary file that a killed write of `selection.json` left could not be removed (`error`). |
| `selection.mode_tightened` | warn | `selection.json` or its last-good copy (`file`) had a mode wider than 0600 (`was`) and was set to 0600 at start; `selection.mode_wide` when that failed (Files). |
| `bridge.camera_disabled` | info | Once per start: exposed cameras skipped because `CAMERA` is off (`skipped`). |
| `camera.session` / `camera.session_ended` | info | A camera session began or ended, one line for each end whoever ended it (`entity_id`, `session`; on the end `cause`, and `reason`, the end reason's number: 8, OutOfResources, when go-fabric ended it at the bounds, see Cameras). |
| `camera.offer_failed` | warn | Home Assistant did not take a controller's offer (`session`, `error`). Repeated with the same error it is a debug line, until an offer is taken. |
| `camera.ha_error` | warn | Home Assistant reported an error for a session (`code`, `message`, each cut to 512 bytes, e.g. `go2rtc_webrtc_offer_failed`); the session ends. |
| `camera.candidates_exceeded` | warn | Home Assistant signalled more than 256 candidates in one session (`session`, `max`); the session ends. |
| `camera.candidate_refused` | warn | A candidate of Home Assistant's that cannot be carried: over 1 KiB (`bytes`, `max`) or an `sdpMLineIndex` out of range; the session stays. |
| `camera.close_overrun` | warn | A camera's sessions did not all end within the stop's deadline or `SignalTimeout` (`sessions`); the rest was abandoned. |
| `camera.streams_dropped` | info | Stored streams of a camera no picture can meet were dropped (`streams`, see Cameras). |
| `camera.signal_too_large` | error | A signal with an SDP did not fit the controller's UDP session; the session ends. See Cameras. |
| `camera.signal_failed` | warn | A signal did not reach the controller (`command`, `error`); the session ends. |
| `camera.snapshot_failed` | warn | A controller's snapshot failed at the camera proxy (`error`: off, refused, too large, no JPEG). Repeated with the same error it is a debug line, until a snapshot succeeds. |
| `camera.answer_empty` | warn | Home Assistant's answer carried no SDP; the session ends. |

## Labels

`INCLUDE_LABELS` and `EXCLUDE_LABELS` (add-on `include_labels`,
`exclude_labels`) name Home Assistant labels. A value matches the label
whose name equals it, ignoring case, else the label whose id it is; a value
that matches neither is used as a label id as given, so it takes effect
once such a label is created. An exclude value that can name more than one
label — one by its name, another by its id, or one it named before a rename
while another took the name — excludes by each of them, and
`bridge.label_ambiguous` (`label_ambiguous` in the web UI) names their
ids. The values are split at commas and
newlines, so a label whose name holds a comma is named by its id. A value
that names no label is a warning: in the log
(`bridge.label_unresolved`, when the set of unresolved values changes) and
on the web UI's status page and above its selection list
(`label_unresolved`, with the time it was first seen), until the label
exists or the value is corrected. When Home Assistant renames a label, a
value that named it follows its label id while the daemon runs, and the
warning names the id and the new name; a restart resolves the names afresh,
so update the value (or configure the label id) after a rename. An exclude
label that names no label excludes nothing, and its warning says so. The plan's `labels` column and the web UI
show an entity's labels, its own and its device's; the reason says which
label decided ("included by label 'Matter'"). The daemon subscribes to
`label_registry_updated`: creating, renaming or removing a label, or adding
one to an entity or a device (`entity_registry_updated`,
`device_registry_updated`), re-plans the bridge after a one-second
debounce; a stream of such changes puts the re-plan off by at most five
seconds. The order: disabled, hidden, the web UI's override, `EXCLUDE`
and `EXCLUDE_LABELS`, `INCLUDE` and `INCLUDE_LABELS`, Assist.

## Exposure without a registry entry

Home Assistant announces a changed Assist exposure as a change of the
entity's registry entry, and the bridge follows within the debounce. An
entity without an entry — YAML without a `unique_id` — has none, and Home
Assistant tells no client about its exposure. The daemon therefore reads
the exposure list every 15 seconds and re-plans when it changed: such an
entity can be read and commanded for that long after its exposure was
withdrawn. To take one off at once, name it in `EXCLUDE` or switch it off in
the web UI. The interval is this daemon's judgement.

## Scripts, scenes and automations

A served `script`, `scene` or `automation` appears as a plug
(OnOffPlugInUnit) that always reads off; switching it on runs it —
`script.turn_on`, `scene.turn_on` or `automation.trigger`, without data
(go-hamapping `docs/by_design.md`, "A script, scene or automation is a
plug-in unit that always reads off").

An automation's plug calls `automation.trigger` without data, and Home
Assistant then **skips the automation's conditions**
(`automation/services.py:70-79` at 2026.12.2,
`skip_condition` true by default): a condition such as "only when somebody is
at home" does not hold back a controller. Put such a check into the
automation's actions, or do not expose the automation.

Switching it off does nothing: the command is answered with success,
logged `bridge.command_discarded` and counted as `discards` (Logs,
Health). Observed on an Alexa fabric (go-ha2fabric#51, 2026-11-09): since
the plug always reads off, the app's tile drifts to the state it last
commanded, so tapping it sends Off again and lands in the discard path —
"the tile does nothing" —, and one voice command may arrive as two Offs
about a second apart, counted twice. Voice "turn on" is the control that
works there.

## Commands

A controller has its success as soon as the daemon took the command, before
Home Assistant ran the service; what the daemon cannot send as things stand
fails at once. So the daemon holds a command to what the
controller meant when it sent it:

- **One entity does not hold up another.** The commands of one entity run
  one after the other, in their order; those of different entities run side
  by side. A script or a device whose service hangs — a call may take 30
  seconds — delays its own next commands only.
- **A stop does not wait.** Some covers' services return late: a template
  cover's when its script has run, others a fixed time after the command.
  Stopping a cover goes to Home Assistant at once, beside
  the call that still runs; the cover's commands that waited are not sent,
  and what is asked for after the stop follows it.
- **The newest value counts.** A waiting command goes when the next one sets
  the same thing: a slider's earlier positions, brightnesses and setpoints,
  a lock behind a newer unlock, an off behind a newer on. So at most one of them
  waits behind the call that runs, and the last value is the one sent. A
  setpoint followed by a mode and another setpoint is sent as all three: the
  mode decides what the first one meant. Commands that count, toggle
  or trigger — a volume step, a button, a script — replace nothing. At most
  16 commands of an entity wait; past that the oldest that sets no value goes
  (`bridge.command_dropped`).
- **A command that waited too long is not sent** (`bridge.command_expired`).
  The time counts from the controller's request: 10 seconds for a lock, a
  cover, a valve, a button, a script, a scene and an automation, 30 seconds
  for everything else. Locking, closing a valve and stopping a cover have no
  limit: late, they still leave the entity as the controller was told it is.
  A cover's closing has one, since it moves. Neither Matter nor Home Assistant
  names such a time; the figures are this daemon's judgement. Once a call is
  sent, Home Assistant decides when it runs. So that an unlock is not
  delivered minutes later by a connection that lost its way, a command with a
  limit goes out only when Home Assistant sent something within the last
  second or answers a ping first; without an answer in time it is not sent.
  A connection the daemon gives up is reset, so the system drops what it had
  not delivered. That helps the stand-alone daemon and the container: in the
  add-on the Supervisor's proxy has taken the command already. What remains
  is the moment between the answer and the call, since `call_service` carries
  no time of its own.
- **Nothing is kept for later.** While Home Assistant is away no command is
  carried out, locking, closing a valve and stopping included, and none is
  sent when it is back. The controller is told so: the command fails
  (`FAILURE`, `bridge.command_refused`). One kind still answers with success: a
  level of a light that is on or of a speaker, which is applied before the
  daemon is asked; the device shows Home Assistant's state again. Commands that still wait when the node stops are not
  sent either (`bridge.commands_unsent`).
- **A command goes to the entity it was meant for.** One that waited while
  its entity left the bridge is not sent, nor is one whose entity id was
  renamed, removed or given to another entity meanwhile. After an outage of
  Home Assistant no command is sent until the daemon has read it again,
  because what is exposed may have changed: a command that comes in that time
  fails as during the outage, one that waited is not sent
  (`bridge.command_unserved`).
- **Home Assistant's state wins.** Whenever a command was not sent or
  failed, the device shows Home Assistant's state again. A call can also
  succeed and change nothing, when the device did not react; Home Assistant
  reports no change then. Ten seconds after a call that succeeded the device
  therefore takes Home Assistant's state once more. An entity that needs
  longer to report shows its earlier state in between.

## Locks with a code

The daemon calls `lock.lock` and `lock.unlock` without a `code`; it never
calls `lock.open`. A lock whose integration requires one is driven through Home
Assistant's own setting: open the lock entity's settings in Home
Assistant and enter the default code; Home Assistant stores it in the
entity registry's lock options and inserts it into every call that
carries none (`homeassistant/components/lock/entity.py:63-83,
228-245` at 2026.12.2). Without a stored code such a call fails in Home
Assistant with "The code for <entity> doesn't match pattern
<code_format>" (`lock/strings.json:106`), and the daemon logs
`bridge.call_service_failed`. No code passes through the daemon, its
log or its selection file.

## Cameras (opt-in)

With `CAMERA=true` (the add-on option `camera`) a camera entity with the
`STREAM` feature (`camera/const.py:78-82` at 2026.12.2) becomes a Matter
Camera (device type 0x0142) through go-hamapping's camera row; a camera
without it stays unmapped. The option is **off by default**: go-fabric's
ecosystem gate keeps camera clusters out of host devices until a live test
with Apple Home has passed (go-fabric `docs/guides/camera.md:761-776` at
v0.52.0), and the daemon follows it until that test is recorded.

What the daemon does — signalling only:

- A controller's `ProvideOffer` goes to Home Assistant as
  `camera/webrtc/offer`; Home Assistant's answer and ICE candidates go
  back to the controller's WebRtcTransportRequestor as `Answer` and
  `IceCandidates`, one per candidate as they arrive; the controller's
  candidates go to `camera/webrtc/candidate`; `EndSession` unsubscribes the
  offer, which closes Home Assistant's session
  (`camera/webrtc.py:252-303, 333-348`, `websocket_api/commands.py:325-342`).
- Home Assistant's WebRTC provider — go2rtc, or a camera integration with
  native WebRTC — produces the stream and talks to the controller directly
  (`camera/entity.py:513-536`); no media passes through the daemon.
- A controller's `CaptureSnapshot` is the camera proxy's still, `GET
  /api/camera_proxy/<entity_id>` with the token as a Bearer header
  (`camera/__init__.py:338-394`, `http/auth.py:226-230`); a camera that is
  off answers 503 there and the snapshot fails.

**TCP.** A signal carries an SDP, which rarely fits one UDP message (1178
bytes of payload); go-fabric sends it over the controller's TCP session
and refuses it on a UDP session (go-fabric `docs/guides/camera.md:160-167`
at v0.52.0).
With `CAMERA` on, the node therefore accepts Matter over TCP on its port;
let TCP 5540 through a firewall. A controller that reached the bridge over
UDP cannot receive the answer: the log says `camera.signal_too_large` and
the session ends.

**The live test must confirm one thing in the add-on.** The camera proxy's
URL is derived from the WebSocket URL: `ws` becomes `http` (`wss` `https`),
the path's `websocket` is dropped and `api` follows. Stand-alone,
`ws://host:8123/api/websocket` gives `http://host:8123/api/camera_proxy/…`;
in the add-on, `ws://supervisor/core/websocket` gives
`http://supervisor/core/api/camera_proxy/…`, the Supervisor's proxy of the
core API. A 401 or a connection error in `camera.snapshot_failed` means
this derivation is wrong for the installation.

Limits:

- `SolicitOffer` is refused: Home Assistant takes the client's offer only
  (`camera/webrtc.py:252-258`); the answer is INVALID_IN_STATE. At a
  session bound with no session to end, go-fabric's camera kit answers
  instead, before the daemon is asked: a session id without a deferred
  offer, then `End` with OutOfResources to the controller, or
  RESOURCE_EXHAUSTED when that `End` cannot be queued.
- The controller's ICE servers are not relayed; Home Assistant's provider
  uses its own (`camera/entity.py:484-494`).
- The microphone cannot be muted from a controller: a write of
  `MicrophoneMuted` true is refused with CONSTRAINT_ERROR, and the attribute
  always reads false. Home Assistant has no command for it, and the camera's
  sound goes to the controller without passing the daemon; a camera shown as
  muted would still be heard. Mute it at the camera, or take it off the
  bridge. Nor does the daemon compare the offer with the allocated
  streams: an offer with an audio section gets the camera's sound, also when
  the controller allocated video only.
- The stream declaration is nominal: Home Assistant names no codec,
  resolution or frame rate (`camera/entity.py:513-536`). A request for a
  video or snapshot stream that an allocated one covers takes that one,
  which narrows to the request; any other gets a stream of its own, at most
  8 of each kind (RESOURCE_EXHAUSTED beyond, until a controller deallocates
  one). There is one audio stream. The allocated streams are stored; one
  whose smallest value is above its largest, which releases up to 0.22.0
  could leave behind, is dropped at the start (`camera.streams_dropped`).
- A still is at most 64000 bytes (go-fabric's large-message bound) and
  Home Assistant scales a JPEG down only, by fixed factors
  (`camera/img_util.py:18-36`): a controller that asks for a large
  resolution of a large camera may get no snapshot.
- A camera holds at most 8 WebRTC sessions, and one fabric (one
  ecosystem's controllers) at most 4 of them; the bounds and their
  eviction are go-fabric's camera kit's, which the daemon hands them. A
  fabric keeps `8 / fabrics holding sessions` of them, at most 4. At a
  bound a new offer ends the offering fabric's own session without
  signalling for a minute, or — when the camera is full and the offering
  fabric is under its share — such a session of a fabric over its share;
  otherwise it is answered RESOURCE_EXHAUSTED before Home Assistant is
  asked. Two ecosystems at 4 each never end each other's sessions; a
  third one's offers bring the camera to 3, 3 and 2. The ended session's
  controller gets `End` with OutOfResources, Home Assistant's session
  closes, and the log says `camera.session_ended` with its `reason`.
  Idle is signalling in either direction — the offer, the controller's
  accepted candidates, Home Assistant's answer and candidates — and a
  live view signals nothing once it stands, so the session ended can be
  a view someone is watching: one of the offering fabric's own, or one
  beyond another fabric's share. A controller's SolicitOffer, which the
  daemon does not serve, passes the same bound before the daemon refuses
  it, so at a bound it can cost a view as an offer does; an ecosystem
  sending it has not been observed. Below a bound a session has no idle
  end: it stays open as long as the controller keeps it. The sessions of
  a controller go-fabric's node proved lost — an exchange the node opened
  to it went unanswered and no session with it is left — end through the
  node (`camera.session_ended`, and Home Assistant's session closes); a
  controller still on Matter that abandoned its view ends only by the
  eviction above.
- A controller's `ProvideIceCandidates` carries at most 64 candidates and
  a session at most 256; beyond, the call is answered RESOURCE_EXHAUSTED.
  Before Home Assistant names its session at most 64 wait. Home
  Assistant's side is bounded the same way: at most 256 candidates a
  session (the session ends beyond, `camera.candidates_exceeded`). A
  candidate, its line and its `sdpMid` together, is at most 1 KiB — the
  daemon's own bound, not the specification's: Home Assistant's longer
  one is refused (`camera.candidate_refused`), the session stays; a
  controller's is answered CONSTRAINT_ERROR. A candidate refused on
  either side is no activity for the eviction.
- One camera proxy request runs per camera at a time: snapshots that
  arrive meanwhile share its still, and a still younger than a second is
  handed to a further snapshot of the same size.
- A re-offer whose new Home Assistant session fails ends the session with
  `End` (reason 0); an answer without an SDP ends it the same way
  (`camera.answer_empty`).
- A camera whose endpoint is replaced, after a change of its name for
  instance, ends its sessions with `End` (reason 12), as one that leaves the
  bridge does; the controller opens the view again on the new endpoint.

## The web UI

go-fabric-ui's interface (`v0.14.1`) at `WEB_LISTEN`, in the add-on through
Ingress. The administrator — who may write (change the selection, open a
commissioning window, remove a fabric, erase a node) and read every page
but the status: the selection, fabrics, endpoints, diagnostics, pairing
with its code and the Operation page — is in the add-on a Home Assistant
administrator: a request of the Ingress proxy (`172.30.32.2`) whose
`X-Remote-User-Groups`, which the Supervisor sets from the Home Assistant
user, lists `system-admin` (an owner's groups include it); without the
header the request is not an administrator's. The check needs Supervisor
2026.10.4 or later: the add-on reads the Supervisor's version at start
(`GET http://supervisor/info`, over `SUPERVISOR_SOCKET` or with `SUPERVISOR_TOKEN`,
`ha2fabric.supervisor` in the log) and, below 2026.10.4 or until it has
read it, has no administrator — the status page only, with the warning
`supervisor_too_old` or `supervisor_unknown`; while it is below, it reads
the version again every 10 minutes and gets its administrator once the
Supervisor is updated; it keeps reading after that, and a downgrade below
2026.10.4 takes the administrator away again. The manifest sets
`panel_admin: true`, so the panel is an administrator's as well.
Stand-alone nobody, unless `WEB_ADMIN=true`, which selects the UI's token
mode (every request carries a per-process token the page reads from
`/api/v1/node/status`, so anyone who can reach the port is the
administrator). Stand-alone without `WEB_ADMIN` the UI is the status page
only.

**Co-installed add-ons.** In the add-on the administrator is told apart by the
source address of the Ingress proxy, `172.30.32.2`, alone: the groups header and
the Supervisor's version describe a request the Supervisor really sent, and
nothing the Supervisor forwards is a secret the add-on could verify (the header
is a plain value; the Ingress session is the Supervisor's to check, and the
add-on has no call that checks it, Supervisor
`supervisor/api/ingress.py:181-183` at `fe91b8db`). Every other add-on on the
same Home Assistant runs on the same Supervisor network (`hassio`,
`172.30.32.0/23`), sharing its layer 2 with the proxy, and the Supervisor leaves
add-ons the `NET_RAW` capability unless a feature flag that is off by default
drops it (`supervisor/docker/app.py:402-407` at `fe91b8db`, which names the
spoofing of ARP and MAC addresses as the reason for the flag). With it, such an
add-on can claim the proxy's address: on a real Home Assistant OS the
interception of that address was observed; a complete forged exchange with the
web UI was not run on a live system. An add-on that succeeds is the web UI's
administrator — the pairing codes (a fabric of its own, and with it the exposed
entities), the selection, erase, the nodes and the log — and the daemon cannot
tell its requests from the proxy's. The bind to the Supervisor's address (Ports
and addresses) takes the listener off the LAN's addresses; it does not stop an
add-on on the Supervisor network. What the operator can do: install only add-ons
trusted as much as a Home Assistant administrator (one with `homeassistant_api`,
or `hassio_api` with a role above `default`, reaches Home Assistant itself
without this), and check the Fabrics page for a controller nobody paired —
removing it ends that controller's access.

`WEB_ADMIN=true` on a `WEB_LISTEN` that is not a loopback address
(`0.0.0.0:8099`, for example) is refused at start (exit 2) unless
`WEB_ALLOW` names the clients: either bind the UI to loopback
(`127.0.0.1:8099`; `localhost` is accepted by name, and the web UI
refuses to serve when it resolves to an address that is not loopback) and
reach it through a proxy of one's own, or list the
administrators' addresses in `WEB_ALLOW`. The page is plain HTTP — the
pairing code and the token mode's token cross the network unencrypted —
and an address filter is not authentication: any host that has, or can
take, a listed address is the administrator. `WEB_ALLOW` entries must be
IP addresses; one that is not fails the start. `WEB_ALLOW` sees the address
the connection comes from: in a container on a bridge network with a
published port (rather than `--network host`), that can be the bridge
network's gateway for every client, and a `WEB_ALLOW` naming it then admits
everyone who reaches the published port.

The web server bounds what a client can hold. An answer has to be written
within three minutes of its request, or the connection is closed; the event
streams are not cut, since each write of a stream sets its own deadline. At
most 256 connections are open at once, and 128 from one address (behind
Ingress or a reverse proxy every user has the proxy's); loopback clients are
counted apart with the same numbers, so the health probe has room, and so are
the clients `WEB_ALLOW` does not list, with 16 connections and 4 from one
address: they get their 403 and the connection's end. A connection beyond
that is closed at once and logged (`web.connections_refused`). The numbers
are this project's judgement, not a measured capacity.

Every request's `Host` is checked: loopback names (`localhost`) and IP
addresses pass; a DNS name passes only when `WEB_ALLOWED_HOSTS` lists it
(comma-separated host names, no scheme or port, for example
`WEB_ALLOWED_HOSTS=bridge.lan`); any other is answered 403
`host_not_allowed`. The add-on needs no list: Home Assistant's Ingress
forwards the browser's `Host` (Home Assistant's own name), and the daemon
admits every request of the Ingress proxy whatever its name. A proxy of
one's own in front of a stand-alone daemon either forwards the browser's
`Host` or replaces it with the daemon's address — then the Host check is
the proxy's, which must serve its own names only; the name the browser uses
goes into `WEB_ALLOWED_HOSTS` in both cases, because an administrator's
request is refused (403 `origin_not_allowed`) when its `Origin` names a
host that is not listed. An administrator's request with an `Origin`
passes only when the Origin names a host the check admits (`localhost`, an
IP address, a listed name); in the add-on it must equal the request's
`Host`.

The selection page lists every candidate entity
with entity id, name, domain, device, area, labels, Assist exposure and
integration, grouped by device, filterable by domain, area, a single label, verdict
and the deciding layer (`rule:assist`, `rule:include`, `rule:label`,
`rule:exclude`, `override:on`, `override:off`, `disabled`, `hidden`).
Preview shows the verdicts a change would bring (go-hamapping's `Map`
without building); apply stores the overrides in `selection.json` and
re-plans the bridge before it answers. While Home Assistant is away the
choice is stored and shown, and the devices follow once it is back. Turning an entity back to what the
rule itself decides removes its override; one turned off while it is
disabled, hidden or without a state keeps the "off" for when it is back. An entity turned off and on again gets
its endpoint number back — as does one disabled, hidden or left out by the
rule and then brought back, and one whose entity id changes, also while the
daemon is stopped. An entity without a registry entry — YAML without a
`unique_id` — is known by its entity id alone, so renamed it is a new device:
give it a `unique_id`. Only an entity deleted from Home Assistant's
entity registry loses its number (`bridge.forget`): Home Assistant gives a
re-created entity its old registry id, but the bridge serves it under a
fresh number, as a new device. One deleted and re-created within the
re-sync's debounce keeps its endpoint, and so does one deleted while the
daemon was stopped or not connected to Home Assistant: the bridge learns
of a deletion from Home Assistant's event only, so re-created, such an
entity gets its old number back. A rename is the endpoint's name in the controller
as typed (its node label, at most 32 bytes), without the device name
go-hamapping puts in front of an entity name otherwise. A name or a node
label with a control or bidirectional control character is refused; Home
Assistant's own names, manufacturers, models, versions and serials reach
the controllers without them. A bridged device names Home Assistant's manufacturer
as its VendorName and the device's model, else its model id, as its
ProductName, cut to 32 bytes (go-hamapping `docs/by_design.md` at
v0.21.0); it states no ProductLabel, VendorID or ProductID. The status page
lists the configuration's warnings: unresolved label values
(`label_unresolved`), a sync with Home Assistant that keeps failing
(`sync_failed`, with the error; `bridge.sync_failed` or `bridge.batch` in Logs), a
pattern whose class only looks negated (`pattern_not_negated`), a Home
Assistant in recovery mode or one that does not finish its start
(`ha_recovery_mode`, `ha_starting`; What the daemon reads and writes), an overrides file moved aside at start
(`selection_corrupt`), the token sent unencrypted (`token_in_clear`,
The token), the token refused by Home Assistant (`ha_token_refused`,
What the daemon reads and writes), the public test passcode (`passcode_test_value`, Pairing), a
passcode that could not be kept (`passcode_not_kept`, Files) or was replaced
(`passcode_replaced`, Files), a node list that was not read as it is
(`nodes_corrupt`, Files), a store no node has (`store_unlisted`, Files), a
delete that did not end (`node_delete_unfinished`, Nodes), a node that does
not start, is tried again or runs incompletely (`node_start_failed`,
`node_start_retrying`, `node_start_incomplete`, Files), one that got another
port (`node_port_moved`, Ports and addresses), a listener that is not open
(`listener_failed`, `listener_retrying`, Files) and,
in the add-on, an address the Supervisor did not name yet
(`addon_address_unknown`, Ports and addresses), a Supervisor too old or not read yet for an administrator
(`supervisor_too_old`, `supervisor_unknown`); under them the daemon's counters (`discards`,
Health).

The Operation page shows the daemon's version and uptime, its recent log
and the log level (see Logs); changing the level is a write.

## Diagnostic reports

go-fabric keeps a diagnostic report of an operation that failed or that
an administrator asked to explain (go-fabric `docs/guides/diagnostic-reports.md`
at v0.52.0): pairing, reachability, composition, command, OTA, camera and
startup. The web UI's Diagnostics page (go-fabric-ui `v0.24.0`) lists a
node's reports, runs a diagnosis on demand, downloads a report in full
(JSON, every identifier) or in the public variant (Markdown, every
identifier replaced by a hash), copies the public variant as issue text
and — with an issue URL — opens an issue with it.

Each node's reports carry two host sections besides go-fabric's own:

- **go-hamapping** (command and composition reports): per entity the row
  that mapped it, the device type, the clusters, the verdict and the
  options applied, and on a command report the last commands the mapping
  refused or discarded (`refusal.N.kind`: `no-action`, `not-delivered`,
  `no-consumer`, `consumer-refused`, `out-of-range`, `discarded`) with the status the
  controller got.
- **ha2fabric** (`internal/bridge/diagnostics.go`): on a command report,
  per entity on the endpoint (a part's endpoint names its owner's
  entities), the last eight commands the daemon handed Home Assistant —
  the service (`call.N.command`, never its data; the command's method
  when no call was made), the result (`done`, `failed`, `unmapped`,
  `unserved`, `away`, `unread`, `expired`, `queue-full`), the failure's class (`call.N.code`: Home
  Assistant's error code such as `service_validation_error`, or
  `timeout`, `not-connected`, `no-service`, `error`) and how long the call
  ran. Home Assistant's error message and an unmappable command's payload
  are not in the report — a message can echo the call's values; they are
  in the log (`bridge.call_service_failed`, `bridge.command_unmapped`).
  go-fabric sees a command answered once go-hamapping queued it, so
  whether Home Assistant took it is only here. The outcome is recorded
  when the call returns: a report go-fabric cuts on its own at a host
  failure may come before it; a report run on demand afterwards
  (Diagnostics → Command) shows it. On a composition report, the exposure counts (candidates,
  exposed, served, left out per layer of the rule) and the entities
  go-fabric refused at the build.

Entity ids and names sit in attributes go-fabric hashes in the public
variant, and every hashed value is scrubbed from the report's texts —
from three characters up: a name of one or two characters is hashed in
its attribute but can stay in a free text (go-fabric's scrubber). A
command report's window ("since") is measured on the report's own clock.

**Issue URL.** `ISSUE_URL` (`--issue-url`, the add-on's `issue_url`) is
where **Open issue** goes: an `http` or `https` URL in which `{title}` and
`{body}` stand for the issue's title and the public variant. The default
is this project's bug form
(`https://github.com/thingfabric/go-ha2fabric/issues/new?template=bug_report.yml&title={title}&report={body}`),
with the text in the form's report field: the issue guard closes an issue
whose body matches no form, and the report field stands in for the raw log
and report uploads. The earlier default, a free `body`, is read as this
one, since Home Assistant keeps an add-on's stored options across updates;
`ISSUE_URL=off` (in the add-on: the option empty or `off`; removed, the
Supervisor puts its default back) offers only **Copy issue text**. A URL with credentials or another scheme is refused at start.

## Health

`GET /api/v1/node/status` (go-fabric-ui's contract) is the node's health
sample, its listen address, its endpoint and fabric counts and whether the
commissioning window is open, and `counters`, the daemon's own counts
since it started (go-fabric-ui contract 0.8.0), host-wide as the warnings
are, so every node's status carries the same list: `discards`, the
controller commands answered with success that called nothing
(`bridge.command_discarded`), summed over every node, the runs an erase
ended included. `GET
/api/v1/node/exposure` is every candidate entity with the exposure rule's
word, its labels, the deciding layer and go-hamapping's verdict, the same
as `--dump-plan` prints, and stays empty until Home Assistant has been read
once; an item's `key`, which a change names it by, is the entity's registry
entry id, or its entity id without one (the entity id itself is the field
`entity_id`). The Home Assistant connection is in the log (`ha.connected`,
`ha.disconnected`, `bridge.synced`). 0.1.0's `GET /api/health` and `GET
/api/plan` are gone since 0.2.0; `GET /healthz`, below, is the daemon's
own route beside go-fabric-ui's.

Two routes say how the daemon is:

- `GET /livez` is liveness: `200` with `ok` as long as the daemon answers,
  whatever Home Assistant, the nodes and the other listener do.
- `GET /healthz` is the connection to Home Assistant: `200` with `ok` while it
  is authenticated, `503` with `unavailable` otherwise (a refused token
  included). While a node or a listener does not run, a line for each follows
  with its name and `retrying` or `failed`, and the first line is `degraded`
  instead of `ok`, still with `200`: a restart does not bring back what the
  daemon tries again by itself. A node that waits for Home Assistant's list is
  no such line. The reasons are in the log and on the status page.

Both are on the **local socket** (`BACKUP_SOCKET`; the hot backup's too), which
only the daemon's user and root reach: the add-on's is
`/run/ha2fabric/backup.sock`, the image's `/data/run/ha2fabric.sock`, a release
binary has none until it is set. The web UI has them for a loopback client
(`127.0.0.1`, `::1`), ahead of `WEB_ALLOW`, so a probe on the same host needs no
entry there. Another client, or another method than `GET` and `HEAD`, gets the
web UI's answer as before: `WEB_ALLOW`'s 403, or go-fabric-ui's. The request's
Host must be `localhost` or a loopback address too. A reverse proxy on the same
host that rewrites the Host reaches them for its clients, whatever `WEB_ALLOW`
says: they give away whether Home Assistant is connected and the names of the
nodes that do not run, and the proxy can refuse them.

`ha2fabric --live` and `ha2fabric --health` ask the running daemon the one or
the other and exit `0` on `200`, `1` otherwise. They ask on `BACKUP_SOCKET`
where it is set, else on `WEB_LISTEN` (flag over environment), and need no
`HA_URL` or token: an empty or unspecified host (`:8099`, `0.0.0.0`, `::`) is
asked on loopback (`127.0.0.1`, `::1`), a loopback host or `localhost` as
given, the same port, within 3 s, without a proxy and without following a
redirect. They print nothing on stdout and at most one fixed line on stderr —
no answer, not connected to Home Assistant, degraded (with exit `0`), an
unexpected answer — never the address or a configuration value. Without a
socket they are not performable, and exit `1` with their line, when the web UI
is off (`--web-listen=`), when `WEB_LISTEN` names a specific non-loopback
address (the probe would not come from loopback), and in the add-on.

A daemon that could not open its local socket runs on, with a warning on the
status page. Meanwhile it renews a file in the system's temporary directory
(`ha2fabric-<hash>.alive`) every five seconds, and `--live` takes one that is
less than a minute old for an answer: it exits `0` with a line that says so. So
no watchdog restarts a bridge that works, and a daemon that hangs still shows.
`--health` and the hot backup need the socket.

**The images' health check** is `--live`, every 30 s with a 5 s timeout and 3
retries: a container is `unhealthy` when its daemon does not answer, not while
Home Assistant is away. Until the first answer it is `starting`, and the check
comes every 2 s (`--start-interval`, which "requires Docker Engine version 25.0
or later", [Dockerfile reference,
HEALTHCHECK](https://docs.docker.com/reference/dockerfile/#healthcheck); an
older engine asks first after 30 s). Docker itself only shows the state. A
monitor that is to tell when Home Assistant is away runs `docker exec ha2fabric
/ha2fabric --health`. The check gets the container's environment, not the
daemon's flags: set another socket with `BACKUP_SOCKET`, not
`--backup-socket`. A volume on a file system without Unix sockets needs one
elsewhere (`-e BACKUP_SOCKET=/tmp/ha2fabric/daemon.sock`; its directory is the
daemon's alone), or `--no-healthcheck`.

In the add-on the Supervisor reads the same check: it shows the add-on as
starting until the first answer, and with the user's **Watchdog** switch on it
restarts an unhealthy add-on, each time it becomes so: one that never answers
about every four and a half minutes. Its limit of five attempts, which ends in
an entry under Repairs, holds for an add-on that ends again after its start
(supervisor `apps/app.py:2200-2229`, `apps/const.py:101` at 763328c). The manifest declares no `watchdog` URL: that one asks
a port, which another program may hold while every node runs.

## Pairing

An administrator opens the pairing window on the web UI's pairing page,
which gives it fresh credentials and shows their codes with a QR code. The
window closes when a controller has paired, when the page closes it, or
when its time is up, and stays closed: a node without a fabric that nobody
is pairing accepts no pairing and is not announced as commissionable. The
log at start (`ha2fabric.pairing`) says where the window is opened. A second
ecosystem is paired the same way, or from the first controller (its
multi-admin sharing of the bridge).

`WINDOW_WHILE_UNPAIRED=true` (the add-on's `window_while_unpaired`) keeps a
node's own window open for as long as it has no fabric, on the configured
passcode and discriminator, as before 0.20.0. Its codes are in the log at
start until the first controller has paired. When a window the page opened
closes on such a node, the own window opens again; a second close closes
that too (go-fabric-ui `Options.ConfiguredWindow`, which the daemon leaves
off).

A daemon whose web UI cannot open a window does this whatever the setting
says, since nobody could pair it otherwise: stand-alone without `WEB_ADMIN`,
or without a web UI. In the add-on the page needs a Home
Assistant administrator and the Supervisor version of
[The web UI](#the-web-ui); with an older Supervisor, set the option.

The configured node's passcode is `PASSCODE` (the add-on's `passcode`
option) or, unset, a random valid one drawn on the first start and kept in
`passcode.json` beside the store (`ha2fabric.passcode_created` in the log),
as the registry nodes get theirs. The public test value 20202021 — the
default before 0.7.0, which add-on options saved before 0.7.0 keep — is
honoured, with the log line `ha2fabric.passcode_test_value` and the status
warning `passcode_test_value`: anyone in reach of the commissioning window
can pair with it. An add-on installation that never saved its options has
no `passcode` after the update and gets a random one, so an unpaired
bridge's codes change; a paired bridge stays paired either way. The other defaults are public test
values too: discriminator 3840, the CSA test vendor 0xFFF1 and product
0x8001. The bridge carries go-fabric's test attestation chain; a
controller may warn that it is an uncertified device and needs a
confirmation to go on.

## Matter version

Every node, the configured one and the web UI's, serves Matter 1.6. The
version is not a setting: go-fabric also has a preview of 1.7, which the
daemon does not offer. An entity whose device type Matter 1.6 does not have
is not mapped, and its verdict says so.

## Nodes

The first node is the daemon's configuration: `LISTEN`, `PASSCODE`,
`DISCRIMINATOR`, `VENDOR_ID`, `PRODUCT_ID`, `LABEL`, `STORE_PATH` (the
add-on's options). Every further node is registry state, created,
renamed and deleted in the web UI's node selector (go-fabric-ui contract
0.6.0, "Node registry") — one node per ecosystem when Apple Home and
Alexa should see different devices: a Matter node has one endpoint tree
for all its fabrics, so a different scope is a different node.

- **Create** allocates the node's key (a slug of its name, unique;
  `alexa`, `apple-home`), its port (the first above `LISTEN`'s port that
  no node names and that binds now, over TCP too with `CAMERA`), its
  discriminator (random in 12 bits, unique among the nodes) and its
  passcode and serial number (random), writes `nodes.json`, begins the node and
  waits up to 10 seconds for it to start; the log says `ha2fabric.node_created`.
  A node still pending then is answered pending; one whose start failed
  is rolled back, as by Delete. A create cut short leaves a node that the next
  start begins. The node shares the vendor and product
  ids and `CAMERA` with the configured node.
- **Its scope** is its own selection page alone: a new node serves
  nothing until its entities are picked there. `EXPOSE_ASSIST`,
  `INCLUDE`, `EXCLUDE` and the label lists are the configured node's.
- **Pairing**: each node has its own pairing page, codes and window
  ([Pairing](#pairing)); its line in the log at its start is
  `ha2fabric.pairing node=<key>`.
- **Rename** changes the name in the selector and the status page, and
  the running node's `NodeLabel` (cut to 32 bytes), at once: the node
  persists it and reports it to its controllers' subscriptions (go-fabric
  `Node.SetNodeLabel`), so a rename reaches the controllers without a
  restart (`ha2fabric.node_renamed`). A node that is off or pending can be
  renamed too; one that did not take the name (`ha2fabric.node_renamed` at
  warn with `error`) gets it when it starts next. A controller
  that writes a name later wins in turn.
- **Delete** is final: `nodes.json` notes it first, and when that fails (500)
  nothing else happened. Then the node leaves every fabric it holds (its
  controllers lose it), stops, and its store, its selection (with its
  `.bak` and any copy moved aside) and its record are removed (`ha2fabric.node_deleted`). A node that does not
  stop (`ha2fabric.node_stop` at warn with `error`), or a file that cannot be
  removed, ends the Delete with 500 after the controllers lost the node: it
  stays listed, not enabled, with the status warning
  `node_delete_unfinished`; a second Delete or the next start of the daemon
  finishes it. A node that does not run cannot tell its controllers, which keep
  a bridge that no longer answers until it is removed there. The configured node
  cannot be deleted (409 `node_is_default`).
- **Erase** starts the node over for the controllers and keeps it: as
  for the configured node (Erase and factory reset), its fabrics, its
  store and its endpoint records are erased, and its record, its
  selection and its pairing codes stay. Delete, by contrast, ends the
  node and removes its files.
- **Restart**: every registry node is pending with the daemon and starts
  after its bridge's first sync (Files, the start order). One that cannot is
  tried again or off (Files, A start that fails), and every node's status page
  names it; deleting it removes its files. A
  pending node can be deleted; it cannot be erased until it runs, for only a
  running node can take leave of the controllers it is paired with.
- **Limit**: `NODE_LIMIT` (`--node-limit`, the add-on's `node_limit`,
  default 8, 0 to 32) bounds how many nodes the web UI may create beside
  the configured one; one more is refused with 409 `node_limit`. Nodes
  already in `nodes.json` all start when the limit is lowered below their
  number, with the log line `ha2fabric.node_limit`.

Every node's bridge rides the daemon's one Home Assistant connection; a
registry change re-plans every node. Each status page shows its node's
configuration block — where its values come from, its address,
discriminator, ids and store — never the passcode.

## Erase and factory reset

**Erase**, on a node's Fabrics page (an administrator; two
confirmations), starts the node over. It erases the fabrics — every
paired controller loses the node, through the Leave event —, the store
(ACL, group keys, resumption records, subscriptions, settings and
counters, the pinned UniqueID; a fresh one is pinned) and the endpoint
records with their number counter (go-fabric `Node.FactoryReset`, which
calls `endpoint.Store.EraseEndpoints` since v0.19.0), so at the next sync
the entities are numbered from the first bridged number (2) again, as on
a new installation; the daemon test measures it (`TestNodeErase`: the
fixtures' entities take the numbers they had before the erase). The
controllers see a new device either way: the fabric is new. It keeps the configuration, `selection.json` (a registry node's
`selection-<key>.json`), a registry node's record, the passcode and the
discriminator, so the pairing codes stay the same. The node comes back
pending and starts once its bridge applied Home Assistant's list, ready to
be paired ([Pairing](#pairing)): the log says `ha2fabric.node_erased`, then
`ha2fabric.node_started`, `ha2fabric.fabrics count=0` and
`ha2fabric.pairing`. A pending node is not erased (`503 node_pending`). The controllers keep a dead bridge until it is
removed there. A node that does not come back (`ha2fabric.node_lost`)
leaves the daemon running, and every node's status page shows
`node_erase_failed`: Erase again, or restart the daemon, which comes up
on the erased store. For a reason that can pass, a full disk, say, it stays
pending and comes up by itself (`node_start_retrying`; Files, A start that
fails). A reset that fails (`ha2fabric.node_erased` at warn
with `error`) can leave the node running on its port and store; the
daemon stops it before the come-back, so the node comes back as it was
and the erase answers the error — Erase again. When it cannot be stopped
either, it is kept: the come-back waits for the port it holds, and the
daemon stops it again before each try. An erase runs while the status pages
keep answering. A registry node that failed for good is listed as not enabled,
without an Erase: restart the daemon or delete the node; its Delete stops it first, and is
refused (500) while it cannot be stopped.

A stop (SIGTERM, SIGINT, SIGHUP — unless the daemon was started with it
ignored, as by `nohup` —, the add-on's stop) has one budget of 25 seconds: the web
server and the Home Assistant connection end first, then every node stops
at once. An erase in progress is let finish its reset for up to 20 of
those seconds and does not bring the node back; one the stop interrupts
nonetheless (`ha2fabric.node_erased` at warn) may have removed the
fabrics without resetting the store, and must be repeated after the next
start. A delete in progress has the same 20 seconds, and the other nodes do not
wait for either. A create, rename or delete still running is not waited for
beyond the budget, nor is a node's stop (`ha2fabric.stop_overrun`) or its bridge
(`ha2fabric.bridge_stop_overrun`) that does not end in it: a camera's sessions end together
within the budget, each in at most 10 seconds (`camera.close_overrun`
when some do not). The add-on's
manifest gives the stop 30 seconds before the Supervisor kills it, and
its image hands the signal to the daemon (`S6_CMD_RECEIVE_SIGNALS=1`), so
the budget is the daemon's and not s6-overlay's grace of 3 seconds. The
container image's daemon gets the signal as PID 1, but `docker stop` and
Compose kill after 10 seconds unless told otherwise: run it with
`--stop-timeout 30` (Compose: `stop_grace_period: 30s`). A
second signal ends the process at once; a signal during the start is an
ordinary stop (exit 0).

The manual way: stop the daemon and delete the store file, a `-journal` next
to it and its snapshot (`ha2fabric.db.snapshot`), which `SNAPSHOT_ON_STOP`,
always on in the add-on, wrote at that stop; for every node, delete the
`ha2fabric-*.db`, `ha2fabric-*.db.snapshot`, `selection-*.json` and
`selection-*.json.bak` files, `nodes.json` and `nodes.json.bak` too, or delete one node in the web UI. A snapshot left
without its store is taken for a restored backup: the next start adopts it
(`ha2fabric.backup.adopted`), and every controller has its access again.
The next start pairs from nothing; the controllers keep a dead bridge until
they are told to remove it. Home Assistant is untouched.
