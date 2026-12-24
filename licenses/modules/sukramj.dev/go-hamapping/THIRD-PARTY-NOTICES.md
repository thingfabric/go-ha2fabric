# Third-Party Notices

go-hamapping is licensed under the Apache License 2.0 (see
[`LICENSE`](LICENSE)). It depends on five Go modules directly (one of them, `golang.org/x/mod`,
in a test only); every
further dependency is a decision recorded here (MIT, Apache-2.0 and BSD
only, checked by `make licenses`). Files with portions of another project name
it in their copyright line; the works are listed under
[Works with portions in this tree](#works-with-portions-in-this-tree), and
[docs/provenance.md](docs/provenance.md) states the rules.

## Direct dependencies

### go-fabric — Apache-2.0

The Matter side: the device kit (`device`), `contract`, `eligibility`,
`datatype` (the typed identifiers), `diagreport` (the sections of its
diagnostic reports) and the generated `<cluster>def`
packages the rows are typed by; in tests its in-process controller
(`fabrictest`).

- Source: <https://github.com/thingfabric/go-fabric>, module `thingfabric.dev/go-fabric`, pinned `v0.47.0`.
- Copyright (C) 2026 The go-fabric Authors. Apache License 2.0; its own notices
  (matter.js, filippo.io/nistec, modernc.org/sqlite, …) travel in its
  `THIRD-PARTY-NOTICES.md` and `licenses/`.
- Reason: the one place of Matter knowledge.

### go-hamqtt — MIT

The Home Assistant vocabulary the table reads: `model.Device`,
`model.Entity`, `model.State`, `model.Command`.

- Source: <https://github.com/SukramJ/go-hamqtt>, module `sukramj.dev/go-hamqtt`, pinned `v0.44.0`.
- Copyright (c) 2026 SukramJ. MIT License.
- Reason: the input is go-hamqtt's vocabulary.

### go-ha-catalog — MIT

Home Assistant's tables: platforms, device classes, units, feature flags,
the MQTT schema with its defaults.

- Source: <https://github.com/SukramJ/go-ha-catalog>, module
  `sukramj.dev/go-ha-catalog`, pinned `v0.6.1` (snapshot 2026.12.2).
- Copyright (c) 2026 SukramJ. MIT License.
- Reason: Home Assistant facts come from the catalog's tables.

### gopkg.in/yaml.v3 — MIT and Apache-2.0

The row files (`rows/*.yaml`), read by `internal/rowfile` for the generator
and its tests only; the generated Go form does not import it.

- Source: <https://github.com/go-yaml/yaml>, module `gopkg.in/yaml.v3`, `v3.0.1`.
- Copyright (c) 2006-2011 Kirill Simonov (MIT), Copyright (c) 2011-2019
  Canonical Ltd (Apache-2.0).
- Reason: the rows are YAML. A new module in the graph: neither
  go-fabric nor go-hamqtt carries it.

### golang.org/x/mod — BSD-3-Clause

The module zip (`golang.org/x/mod/zip`), built in a test of `script/cite`
that keeps `held/` out of the module the go command serves;
no package of this module imports it.

- Source: <https://go.googlesource.com/mod>, module `golang.org/x/mod`,
  `v0.44.0`.
- Copyright 2009 The Go Authors. BSD 3-Clause License.
- Reason: it is in go-fabric's graph already; a test alone requires it.

## Indirect dependencies

The modules go-fabric and go-hamqtt bring (`go list -m all`); their
licences are checked by `make licenses` and listed in go-fabric's notices.

## Works with portions in this tree

The files concerned name the work in the second line of their head. All of
these works are licensed under the Apache License 2.0, whose text is
[`LICENSE`](LICENSE).

### Home Assistant Core — Apache-2.0

Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/home-assistant/core>, read at 2026.12.2. Its
  licence file names no holder; its `pyproject.toml` names the authors.
- Portions: the order of its states, modes, device classes, features and units
  in `rows/binary_sensor.yaml`, `rows/climate.yaml`, `rows/cover.yaml`,
  `rows/light.yaml`, `rows/lock.yaml`, `rows/media_player.yaml`,
  `rows/sensor.yaml`, `rows/vacuum.yaml` and `rows/water_heater.yaml`, and in
  `rows_gen.go`, which is generated from them; the resolution of a cover's tilt
  ends in `value.go`; limits, values and cases in tests.

### home-assistant-matter-hub — Apache-2.0

home-assistant-matter-hub (its licence file names no holder), Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/RiDDiX/home-assistant-matter-hub>, read at
  `664575a`. Its `package.json` names riddix as the author, its README t0bst4r
  as the author of the original.
- Portions: which device type, state and command stands for which of Home
  Assistant's, and the order of the attributes and commands, in
  `rows/binary_sensor.yaml`, `rows/camera.yaml`, `rows/climate.yaml`,
  `rows/cover.yaml`, `rows/fan.yaml`, `rows/light.yaml`, `rows/lock.yaml`,
  `rows/media_player.yaml`, `rows/sensor.yaml`, `rows/vacuum.yaml`,
  `rows/valve.yaml` and `rows/water_heater.yaml`, and in `rows_gen.go`, which is
  generated from them; cases in tests.

### matter.js — Apache-2.0

matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0
([text](LICENSE), [notice](licenses/NOTICE-matter.js.txt)).

- Source: <https://github.com/matter-js/matter.js>, read at `862ad75f`.
- Portions: values and cases in tests.

### connectedhomeip — Apache-2.0

connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0
([text](LICENSE), [notice](licenses/NOTICE-connectedhomeip.txt)).

- Source: <https://github.com/project-chip/connectedhomeip>, read at
  `6170af84`.
- Portions: the capabilities of its camera app in `rows/camera.yaml`, the
  percentages of the fan modes in `rows/climate.yaml` and `rows/fan.yaml`, and
  both in `rows_gen.go`; values and cases in tests.
