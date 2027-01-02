// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package nodes

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"thingfabric.dev/go-fabric/node"

	"thingfabric.dev/go-ha2fabric/internal/datadir"
)

// PasscodeFile is the configured node's passcode when PASSCODE is unset,
// beside the store as nodes.json is: {"passcode": 34567890,
// "created_at": "…"}, written 0600 and atomically like the registry.
const PasscodeFile = "passcode.json"

// ErrPasscodeNotKept is a passcode drawn for this start that could not be
// kept in PasscodeFile.
var ErrPasscodeNotKept = errors.New("nodes: the passcode could not be kept")

// passcodeFile is PasscodeFile's form.
type passcodeFile struct {
	Passcode  uint32    `json:"passcode"`
	CreatedAt time.Time `json:"created_at"`
}

// Passcode is the configured node's passcode when the operator set none.
type Passcode struct {
	Value uint32
	// Created reports a new one.
	Created bool
	// Replaced is where a damaged PasscodeFile was moved to, which the new one
	// stands in for.
	Replaced string
}

// ConfiguredPasscode is the one in PasscodeFile, or on the first start a
// random valid one, as a registry node gets ([Registry.Allocate]), written there
// before it is used. A file that does not parse or holds an invalid passcode is
// set aside ([datadir.SetAside]), logged, and a new one drawn: a
// node with fabrics keeps them, and its own window, the only user of the
// passcode, opens only without one. A file that cannot be read, moved
// aside or written still yields a drawn passcode, for this start only,
// with an error that wraps [ErrPasscodeNotKept]: a paired node serves
// without it, and the daemon reports it rather than not starting.
func (r *Registry) ConfiguredPasscode() (p Passcode, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	path := r.Path(PasscodeFile)
	var keep error // why the drawn passcode cannot be kept
	r.tighten(path)
	b, err := os.ReadFile(path) //nolint:gosec // the daemon's own file beside its store
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		keep = err
	default:
		var f passcodeFile
		perr := json.Unmarshal(b, &f)
		if perr == nil {
			if perr = node.ValidateSetupPIN(f.Passcode); perr == nil {
				return Passcode{Value: f.Passcode}, nil
			}
		}
		moved, rerr := datadir.SetAside(r.dir, PasscodeFile, PasscodeFile)
		if rerr != nil {
			keep = fmt.Errorf("%s is unusable (%w) and cannot be moved aside: %w", path, perr, rerr)
			break
		}
		p.Replaced = moved
		r.tighten(moved)
		r.log.Error("nodes.passcode_corrupt", slog.String("moved_to", moved), slog.String("error", perr.Error()),
			slog.String("hint", "the configured node gets a new random passcode; a paired node keeps its fabrics, the new code is on the pairing page"))
	}
	if p.Value, err = r.passcode(); err != nil {
		return Passcode{}, err
	}
	p.Created = true
	if keep == nil {
		keep = r.writePasscode(p.Value)
	}
	if keep != nil {
		return p, fmt.Errorf("%w: %w", ErrPasscodeNotKept, keep)
	}
	return p, nil
}

// writePasscode replaces PasscodeFile. A directory that does not sync is
// logged and no error: the file is in place.
func (r *Registry) writePasscode(p uint32) error {
	b, err := json.MarshalIndent(passcodeFile{Passcode: p, CreatedAt: r.now().UTC().Truncate(time.Second)}, "", "  ")
	if err != nil {
		return err
	}
	err = datadir.WriteFile(r.dir, PasscodeFile, append(b, '\n'))
	if errors.Is(err, datadir.ErrNotDurable) {
		r.log.Warn("nodes.not_synced", slog.String("file", r.Path(PasscodeFile)), slog.String("error", err.Error()))
		return nil
	}
	return err
}
