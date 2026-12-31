// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package selection

import (
	"log/slog"
	"maps"
	"slices"
)

// Choice is one stored override and the entity it is for.
type Choice struct {
	Entry
	// ID is the id of the entity's registry entry, which a rename keeps
	// (homeassistant/helpers/entity_registry.py:286-288 at 2026.12.2); empty for
	// an entity without an entry.
	ID string
	// EntityID is the entity id: of an entity without an entry its identity,
	// else the one it was last seen under. Empty once another entity with a
	// choice of its own took it.
	EntityID string
	// legacy is a choice of a file that knew entity ids only: which entity
	// it is for is settled at the next Follow.
	legacy bool
}

// key identifies c's entity in the store.
func (c *Choice) key() string {
	if c.ID != "" {
		return c.ID
	}
	return c.EntityID
}

// Registry is Home Assistant's entity registry as the store reads it: the id
// of each entity's registry entry by entity id. An entry with an empty id is
// one that could not be read; an entity that is not in it has no entry.
type Registry = map[string]string

// holders are the entity ids by registry entry id.
func holders(r Registry) map[string]string {
	out := make(map[string]string, len(r))
	for entity, id := range r {
		if id != "" {
			out[id] = entity
		}
	}
	return out
}

// Choices are the overrides as the exposure rule and the plan read them, by
// the entity ids of registry: each overridden entity's exposure, and each
// renamed one's name. A choice goes to the entity with its registry entry,
// under whatever entity id; one of an entity without an entry goes to such an
// entity alone. An "off" whose entity is gone also holds for the entity that
// has its entity id now, unless that one has a choice of its own; an "on"
// never does.
func (s *Store) Choices(registry Registry) (enabled map[string]bool, names map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := holders(registry)
	enabled, names = map[string]bool{}, map[string]string{}
	var gone []string
	for _, c := range s.entries {
		entity, found := at[c.ID], c.ID != "" && at[c.ID] != ""
		if c.ID == "" {
			id, registered := registry[c.EntityID]
			entity, found = c.EntityID, !registered || c.legacy && id != ""
		}
		switch {
		case found:
			enabled[entity] = c.Enabled
			if c.Name != "" {
				names[entity] = c.Name
			}
		case !c.Enabled && c.EntityID != "":
			gone = append(gone, c.EntityID)
		}
	}
	for _, entity := range gone {
		if _, own := enabled[entity]; !own {
			enabled[entity] = false
		}
	}
	return enabled, names
}

// Follow brings the store to registry and writes the file when that changed
// it: a choice from a file that knew entity ids only is bound to the registry
// entry its entity id has now, and each choice's entity id is the one its
// entry has now. A failed write is logged and tried again at the next
// Follow; the choices hold meanwhile.
func (s *Store) Follow(registry Registry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	next, moved := s.followed(registry)
	if !moved && !s.unwritten {
		return
	}
	s.entries = next
	if err := s.write(next); err != nil {
		s.unwritten = true
		s.log.Warn("selection.write_failed", slog.String("file", s.path), slog.String("error", err.Error()))
		return
	}
	s.unwritten = false
}

// followed is the store's choices brought to registry ([Store.Follow]).
func (s *Store) followed(registry Registry) (next map[string]Choice, moved bool) {
	at := holders(registry)
	next = make(map[string]Choice, len(s.entries))
	var taken int
	var alone []string
	for _, k := range slices.Sorted(maps.Keys(s.entries)) {
		c := s.entries[k]
		if c.legacy {
			id, registered := registry[c.EntityID]
			switch {
			case registered && id == "":
				// Its entry could not be read: a later registry says which it is.
			case registered:
				c.ID, c.legacy = id, false
				taken++
			default:
				c.legacy = false
				taken++
				alone = append(alone, c.EntityID)
			}
		}
		if now := at[c.ID]; c.ID != "" && now != "" {
			c.EntityID = now
		}
		if had, twice := next[c.key()]; twice && !had.Enabled {
			continue // two choices for one entity: the "off" stays
		}
		next[c.key()] = c
	}
	oneEach(next, at)
	if taken > 0 {
		s.log.Info("selection.taken_over", slog.String("file", s.path), slog.Int("choices", taken))
	}
	if len(alone) > 0 {
		s.log.Warn("selection.no_registry_entry", slog.String("file", s.path), slog.Any("entities", alone),
			slog.String("hint", "Home Assistant has no registry entry for these entity ids: the choices are kept by entity id; an \"on\" holds only for an entity without a registry entry, an \"off\" for whichever entity has the id"))
	}
	return next, !maps.Equal(next, s.entries)
}

// oneEach leaves each entity id to one choice, since the file names the
// choices by it: that of the entity that has it now, else that of an entity
// without a registry entry. Another choice keeps its registry entry's id
// alone; one without an entry goes, its entity id being another entity's with
// a choice of its own.
func oneEach(choices map[string]Choice, at map[string]string) {
	rank := func(c Choice) int {
		switch {
		case c.ID != "" && at[c.ID] != "":
			return 2
		case c.ID == "":
			return 1
		}
		return 0
	}
	first := map[string]string{}
	for _, k := range slices.Sorted(maps.Keys(choices)) {
		c := choices[k]
		if c.EntityID == "" {
			continue
		}
		loser := k
		if had, taken := first[c.EntityID]; !taken || rank(c) > rank(choices[had]) {
			first[c.EntityID] = k
			loser = had
		}
		if loser == "" {
			continue
		}
		if l := choices[loser]; l.ID == "" {
			delete(choices, loser)
		} else {
			l.EntityID = ""
			choices[loser] = l
		}
	}
}
