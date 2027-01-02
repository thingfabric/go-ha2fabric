// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package selection is the web UI's per-entity overrides, the daemon's own
// file: in the add-on /data/selection.json, beside the node's store, so
// the add-on's backup holds both. The file is
//
//	{"version": 2, "entities": {"<entity_id>": {"enabled": true, "name": "…", "id": "<registry entry id>"}}}
//
// A choice belongs to the entity registry's entry (id), which a rename of the
// entity id keeps; one without an id belongs to an entity without an entry,
// by its entity id ([Store.Choices]). The key is the entity id the entity was
// last seen under, or the id once another entity has that one: it lets a
// person read the file, and a daemon of version 1 — which knows entity ids
// only — apply it. A file of version 1 is taken over at the first sync
// ([Store.Follow]).
//
// The file is written atomically and durably, mode 0600, and read once at
// start, with its last-good copy <file>.bak beside it ([datadir.Kept]). A file
// of a later version is read leniently (its entities in the known shape apply);
// for one that does not parse, or is missing, the copy is read, which loses at
// most the last change. Only when neither helps does the daemon start without
// overrides, rather than not at all.
package selection

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"thingfabric.dev/go-ha2fabric/internal/datadir"
	"thingfabric.dev/go-ha2fabric/internal/text"
)

// Version is the file format's version.
const Version = 2

// entityIDVersion is the version whose entries carry entity ids only; an
// entry of such a file without an id is bound at the next [Store.Follow].
const entityIDVersion = 1

// MaxName bounds an override's name in bytes.
const MaxName = 256

// Entry is one entity's override.
type Entry struct {
	// Enabled exposes (true) or hides (false) the entity regardless of
	// the configured lists; a disabled or hidden registry entry stays
	// hidden.
	Enabled bool `json:"enabled"`
	// Name, when set, is the name the entity is exposed under.
	Name string `json:"name,omitempty"`
}

// file is the on-disk form.
type file struct {
	Version  int                  `json:"version"`
	Entities map[string]fileEntry `json:"entities"`
}

// fileEntry is one entity's entry in the file.
type fileEntry struct {
	Entry
	ID string `json:"id,omitempty"`
}

// Store is the overrides and their file. The zero path keeps them in
// memory only.
type Store struct {
	path string
	file *datadir.Kept
	log  *slog.Logger

	mu sync.Mutex
	// entries are the choices by [Choice.key].
	entries map[string]Choice
	// unwritten is a Follow whose write failed.
	unwritten bool
	recovered *Recovery
	closed    bool
}

// ErrClosed is [Store.Set]'s error after [Store.Close].
var ErrClosed = errors.New("selection: the store is closed (its node was deleted)")

// Close ends the store's writes: a Set in flight finishes first, every
// later one fails with ErrClosed and writes nothing. A node's delete
// closes it before it removes the node's files, so a web UI apply racing
// the delete leaves no orphan file behind.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

// Recovery is an overrides file that was not read as it is: one that is
// damaged or missing ([datadir.Recovery]), or one of another version.
type Recovery struct {
	datadir.Recovery
	// Version is the version of a file read leniently, 0 for any other.
	Version int
	// Empty is a file of another version of which nothing was understood
	// ({} or null): no overrides apply.
	Empty bool
}

// Message is the status page's text of the recovery: what was read, and
// what it means for the entities the web UI turned off.
func (r *Recovery) Message() string {
	const exposed = "the web UI's overrides started empty, so entities turned off there are exposed again where the configured rule exposes them"
	switch {
	case r.Empty:
		return fmt.Sprintf("the overrides file is version %d, not %d, and nothing in it was understood: %s", r.Version, Version, exposed)
	case r.Err == "" && !r.Missing:
		return fmt.Sprintf("the overrides file is version %d, not %d: its overrides were read as this version understands them and apply; saving the selection rewrites it as version %d", r.Version, Version, Version)
	case r.Restored != "":
		return r.What("the overrides file") + ", so the last change made in the web UI may be lost"
	default:
		return r.What("the overrides file") + ": " + exposed
	}
}

// Open reads the file at path for its daemon, the only one that writes it, and
// repairs it ([datadir.Kept.Open]); no file is no overrides. What was not read
// as it is, is logged and reported by [Store.Recovered]. Keys that are not
// entity ids are dropped and names cut to MaxName.
func Open(path string, log *slog.Logger) (*Store, error) {
	return openWith(path, log, (*datadir.Kept).Open)
}

// Read is [Open] without a change to any file, for a reader beside a running
// daemon (--dump-plan).
func Read(path string, log *slog.Logger) (*Store, error) {
	return openWith(path, log, (*datadir.Kept).Read)
}

func openWith(path string, log *slog.Logger, read func(*datadir.Kept) ([]byte, *datadir.Recovery, error)) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	s := &Store{path: path, log: log, entries: map[string]Choice{}}
	if path == "" {
		return s, nil
	}
	s.file = datadir.NewKept(path, "selection", func(b []byte) error { _, err := parse(b); return err }, log)
	b, rec, err := read(s.file)
	if err != nil {
		return nil, fmt.Errorf("selection: %w", err)
	}
	var f file
	if b != nil {
		f, _ = parse(b) // the check passed
		s.load(f)
	}
	switch {
	case rec != nil:
		s.recovered = &Recovery{Recovery: *rec}
		msg := "selection.corrupt"
		if rec.Missing {
			msg = "selection.missing"
		}
		log.Warn(msg, slog.String("file", path), slog.String("moved_to", rec.MovedTo), slog.String("error", rec.Err),
			slog.String("restored", rec.Restored), slog.String("hint", s.recovered.Message()))
	case b != nil && f.Version != Version && f.Version != entityIDVersion:
		s.recovered = &Recovery{Recovery: datadir.Recovery{At: time.Now()}, Version: f.Version, Empty: len(f.Entities) == 0}
		log.Warn("selection.version", slog.String("file", path), slog.Int("version", f.Version), slog.Int("entries", len(s.entries)),
			slog.String("hint", s.recovered.Message()))
	}
	return s, nil
}

// parse reads a file's content leniently: any version, unknown fields
// ignored; an error when it is not JSON of the known shape.
func parse(b []byte) (file, error) {
	var f file
	err := json.Unmarshal(b, &f)
	return f, err
}

// load takes a file's entries into the store: a key that is neither an
// entity id nor its entry's id is dropped, an id that is none ignored, a name
// cut to MaxName on a character boundary and cleaned (text.Clean).
func (s *Store) load(f file) {
	dropped := 0
	for _, k := range slices.Sorted(maps.Keys(f.Entities)) {
		e := f.Entities[k]
		c := Choice{Entry: e.Entry}
		c.Name = text.Clean(cut(c.Name, MaxName))
		if registryID(e.ID) {
			c.ID = e.ID
		}
		switch {
		case EntityID(k):
			c.EntityID = k
		case c.ID == "" || k != c.ID:
			dropped++
			continue
		}
		c.legacy = c.ID == "" && f.Version <= entityIDVersion
		if had, twice := s.entries[c.key()]; twice && !had.Enabled {
			continue // two choices for one entity: the "off" stays
		}
		s.entries[c.key()] = c
	}
	if dropped > 0 {
		s.log.Warn("selection.keys_dropped", slog.String("file", s.path), slog.Int("dropped", dropped),
			slog.String("hint", "keys that are neither an entity id (domain.object_id) nor the entry's id were ignored"))
	}
}

// EntityID reports whether id has an entity id's form: a domain and an
// object id of lower-case letters, digits and underscores, joined by one
// dot. It is a plausibility check of the file's keys, looser than Home
// Assistant's own.
func EntityID(id string) bool {
	domain, object, ok := strings.Cut(id, ".")
	if !ok || domain == "" || object == "" {
		return false
	}
	for _, r := range domain + object {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// registryID reports whether id can be a registry entry's id. Home Assistant
// gives 32 hexadecimal digits (homeassistant/util/uuid.py:7-13 at 2026.12.2);
// this is a plausibility check of the file, looser than that: at most 128
// bytes of plain text without a dot, so it is never an entity id.
func registryID(id string) bool {
	return id != "" && len(id) <= 128 && !strings.Contains(id, ".") && text.Safe(id)
}

// cut is s cut to at most n bytes on a character boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for s != "" && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// Recovered reports what [Open] did not read as it is, if anything.
func (s *Store) Recovered() (Recovery, bool) {
	if s.recovered == nil {
		return Recovery{}, false
	}
	return *s.recovered, true
}

// Path is the file's path; empty for an in-memory store.
func (s *Store) Path() string { return s.path }

// Entries returns a copy of the choices, by registry entry id, or by entity
// id for an entity without an entry.
func (s *Store) Entries() map[string]Choice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.entries)
}

// Set stores the given overrides over the current ones, drops the
// overrides of remove, and writes the file; on a write error nothing
// changes. Both name the entities by their entity ids in registry, whose
// entries the choices then belong to. A key that is not an entity id, an
// entity whose registry entry could not be read, a name longer than MaxName,
// or one with a control or bidirectional control character (it becomes a
// NodeLabel, text.Safe) is refused.
func (s *Store) Set(registry Registry, updates map[string]Entry, remove []string) error {
	for id, e := range updates {
		if !EntityID(id) {
			return fmt.Errorf("selection: %q is not an entity id", id)
		}
		if reg, registered := registry[id]; registered && reg == "" {
			return fmt.Errorf("selection: the registry entry of %s could not be read", id)
		}
		if len(e.Name) > MaxName {
			return fmt.Errorf("selection: the name of %s is %d bytes, at most %d", id, len(e.Name), MaxName)
		}
		if !text.Safe(e.Name) {
			return fmt.Errorf("selection: the name of %s, %q, carries a control or bidirectional control character", id, e.Name)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	next := maps.Clone(s.entries)
	if registry != nil {
		next, _ = s.followed(registry)
	}
	at := holders(registry)
	for _, id := range slices.Concat(remove, slices.Collect(maps.Keys(updates))) {
		// Whatever held for the entity under this id goes: its own choice,
		// and that of an entity that is gone and had the id.
		for k, c := range next {
			switch {
			case c.EntityID != id:
			case c.ID == "", at[c.ID] == id:
				delete(next, k)
			default:
				c.EntityID = ""
				next[k] = c
			}
		}
	}
	for id, e := range updates {
		c := Choice{Entry: e, EntityID: id, ID: registry[id]}
		next[c.key()] = c
	}
	if err := s.write(next); err != nil {
		return err
	}
	s.entries, s.unwritten = next, false
	return nil
}

// write writes entries to the file ([datadir.Kept.Write]). While a choice is
// not bound yet the file stays one of entityIDVersion, so the next start binds
// it.
func (s *Store) write(entries map[string]Choice) error {
	if s.path == "" {
		return nil
	}
	f := file{Version: Version, Entities: make(map[string]fileEntry, len(entries))}
	for _, c := range entries {
		k := c.EntityID
		if k == "" {
			k = c.ID
		}
		f.Entities[k] = fileEntry{Entry: c.Entry, ID: c.ID}
		if c.legacy {
			f.Version = entityIDVersion
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("selection: %w", err)
	}
	if err := s.file.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("selection: write %s: %w", s.path, err)
	}
	return nil
}
