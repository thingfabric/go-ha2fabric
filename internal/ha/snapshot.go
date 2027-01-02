// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Source is the reads one snapshot takes from Home Assistant; *Client is
// the daemon's.
type Source interface {
	ListEntities(ctx context.Context) ([]EntityEntry, error)
	ListDevices(ctx context.Context) ([]DeviceEntry, error)
	ListAreas(ctx context.Context) ([]Area, error)
	ListLabels(ctx context.Context) ([]Label, error)
	GetStates(ctx context.Context) ([]State, error)
	GetConfig(ctx context.Context) (Config, error)
	ListExposed(ctx context.Context) (Exposed, error)
}

// Snapshot is what one read of Home Assistant returned: the registries,
// the states, the configuration and the Assist exposure list.
type Snapshot struct {
	Entities []EntityEntry
	Devices  []DeviceEntry
	Areas    []Area
	Labels   []Label
	States   []State
	Config   Config
	Exposed  Exposed
	// Skipped are the registry entries that did not decode, by id
	// ([SkippedError]): the entities and the devices whose entities a sync
	// cannot judge, and the labels a rule cannot resolve.
	Skipped Skipped
	// Began is when the read was sent.
	Began time.Time
}

// Skipped are a snapshot's registry entries that did not decode, by id.
type Skipped struct {
	Entities, Devices, Labels []string
}

// ReadSnapshot reads the configuration, the states, the registries and —
// when assist is set, the exposure rule following Assist — the exposure
// list. A Home Assistant that is not ready is a [*NotReadyError], and
// nothing more is read. A registry entry that does not decode is in Skipped
// by its id, not in the lists.
func ReadSnapshot(ctx context.Context, src Source, assist bool) (*Snapshot, error) {
	s := Snapshot{Began: time.Now()}
	var err error
	// The configuration first: lists read before Home Assistant was ready
	// must not pass for a ready one's.
	if s.Config, err = src.GetConfig(ctx); err != nil {
		return nil, fmt.Errorf("get_config: %w", err)
	}
	if err := s.Config.Ready(); err != nil {
		return nil, err
	}
	// The states before the registries: an entity registered between the reads then has no
	// state yet and stays out until its state_changed re-syncs, instead of
	// being planned once without its registry entry.
	if s.States, err = src.GetStates(ctx); err != nil {
		return nil, fmt.Errorf("get_states: %w", err)
	}
	if s.Entities, err = src.ListEntities(ctx); err != nil {
		if s.Skipped.Entities, err = skippedIDs(err); err != nil {
			return nil, fmt.Errorf("config/entity_registry/list: %w", err)
		}
	}
	if s.Devices, err = src.ListDevices(ctx); err != nil {
		if s.Skipped.Devices, err = skippedIDs(err); err != nil {
			return nil, fmt.Errorf("config/device_registry/list: %w", err)
		}
	}
	if s.Areas, err = src.ListAreas(ctx); err != nil {
		return nil, fmt.Errorf("config/area_registry/list: %w", err)
	}
	if s.Labels, err = src.ListLabels(ctx); err != nil {
		if s.Skipped.Labels, err = skippedIDs(err); err != nil {
			return nil, fmt.Errorf("config/label_registry/list: %w", err)
		}
	}
	if assist {
		if s.Exposed, err = src.ListExposed(ctx); err != nil {
			return nil, fmt.Errorf("homeassistant/expose_entity/list: %w", err)
		}
	}
	return &s, nil
}

// skippedIDs is a list's skipped ids when err is a [*SkippedError], else
// err.
func skippedIDs(err error) ([]string, error) {
	if se, ok := errors.AsType[*SkippedError](err); ok {
		return se.IDs, nil
	}
	return nil, err
}

var _ Source = (*Client)(nil)

// Snapshots is one connection's snapshot reader, shared by the bridges of
// its nodes: an event reaches every node, and each one's sync would
// otherwise read everything on its own. A read is single- flight: a caller
// gets the read in flight, or the last one that finished, when that read
// began after the caller's trigger — it then saw everything the trigger
// stands for — and starts one otherwise. What each node makes of the
// snapshot (internal/plan) stays its own; the snapshot is shared, so no
// caller changes it.
type Snapshots struct {
	src Source
	mu  sync.Mutex
	// last are the latest reads, without and with the exposure list.
	last [2]*flight
	// lists is the latest read of the exposure list alone.
	lists *flight
}

// flight is one read: began when it was sent, done closed when snap and
// err are set.
type flight struct {
	began time.Time
	done  chan struct{}
	snap  *Snapshot
	err   error
}

// NewSnapshots returns the shared reader of src.
func NewSnapshots(src Source) *Snapshots { return &Snapshots{src: src} }

// Read returns a snapshot read that began after since, with the
// exposure list when assist is set (ReadSnapshot). The read runs detached
// from ctx, as the others that join it need it; ctx ends only this
// caller's wait.
func (s *Snapshots) Read(ctx context.Context, since time.Time, assist bool) (*Snapshot, error) {
	s.mu.Lock()
	var f *flight
	for _, c := range s.last[b2i(assist):] {
		// At or after: a read that began in the trigger's clock tick is shared. On
		// a coarse clock (Windows) every read of one trigger begins in its tick,
		// so "after" alone would make each node read on its own. The read may have
		// left just before the event in that tick; the next trigger corrects it.
		if c != nil && !c.began.Before(since) {
			f = c
			break
		}
	}
	if f == nil {
		f = &flight{began: time.Now(), done: make(chan struct{})}
		s.last[b2i(assist)] = f
		go func() {
			defer close(f.done)
			f.snap, f.err = ReadSnapshot(context.WithoutCancel(ctx), s.src, assist)
		}()
	}
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.snap, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Exposed is the exposure list, read on its own at or after since; like Read
// it is shared with the callers whose since that read satisfies.
func (s *Snapshots) Exposed(ctx context.Context, since time.Time) (Exposed, error) {
	s.mu.Lock()
	f := s.lists
	if f == nil || f.began.Before(since) {
		f = &flight{began: time.Now(), done: make(chan struct{}), snap: &Snapshot{}}
		s.lists = f
		go func() {
			defer close(f.done)
			f.snap.Exposed, f.err = s.src.ListExposed(context.WithoutCancel(ctx))
		}()
	}
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.snap.Exposed, f.err
	case <-ctx.Done():
		return Exposed{}, ctx.Err()
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
