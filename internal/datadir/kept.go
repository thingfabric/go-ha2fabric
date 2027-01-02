// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package datadir

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// CopySuffix names a [Kept] file's last-good copy beside it.
const CopySuffix = ".bak"

// asideInfix joins a file's name and the time a damaged one was set aside.
const asideInfix = ".corrupt-"

// Kept is a file of the daemon's that it cannot do without, with its
// last-good copy beside it: the web UI's selections and the node list. Each
// write keeps the content it replaces as the copy, and a start the content it
// read, so the copy is at most one change behind. A file that is damaged or
// gone is read from the copy; a damaged one is set aside and never
// overwritten, and the copy never comes from one. Its methods are not safe for
// concurrent use; the daemon's lock ([Lock]) keeps a second daemon on the same
// store away, not one with another store in this directory, which the
// documentation advises against.
type Kept struct {
	dir, name string
	topic     string
	check     func([]byte) error
	log       *slog.Logger
	// Amend, when set, is what [Kept.Open] makes of a content read from the
	// copy before it becomes the file: the copy can be older than what is on
	// disk beside it.
	Amend func([]byte) []byte
}

// NewKept is the file at path. check reports why a content is not usable;
// topic leads the log's messages (<topic>.backup_failed).
func NewKept(path, topic string, check func([]byte) error, log *slog.Logger) *Kept {
	return &Kept{dir: filepath.Dir(path), name: filepath.Base(path), topic: topic, check: check, log: log}
}

// Recovery is what [Kept.Read] and [Kept.Open] met instead of a usable file.
type Recovery struct {
	// Missing is a file that is not there, although a copy of it or one set
	// aside is.
	Missing bool
	// Err is why the file, or its copy when it is missing, is not usable.
	Err string
	// MovedTo is where the damaged file is now; empty while it is still in its
	// place.
	MovedTo string
	// Restored is the last-good copy read instead, empty without a usable one.
	Restored string
	// At is when this was met.
	At time.Time
}

// What says what happened to the file, which it calls name.
func (r *Recovery) What(name string) string {
	var s string
	switch {
	case !r.Missing && r.MovedTo != "":
		s = fmt.Sprintf("%s did not parse (%s) and was moved to %s", name, r.Err, r.MovedTo)
	case !r.Missing:
		s = fmt.Sprintf("%s does not parse (%s) and could not be moved aside", name, r.Err)
	case r.MovedTo != "":
		s = fmt.Sprintf("%s is missing since a damaged one was moved to %s", name, r.MovedTo)
	case r.Restored == "":
		s = fmt.Sprintf("%s was missing and its last-good copy could not be read (%s)", name, r.Err)
	default:
		s = name + " was missing"
	}
	switch {
	case r.Restored != "":
		s += fmt.Sprintf("; the last-good copy %s was read instead", r.Restored)
	case !r.Missing:
		s += ", and no last-good copy could be read"
	}
	return s
}

func (k *Kept) path(suffix string) string { return filepath.Join(k.dir, k.name+suffix) }

// Read answers the file's content, else its last-good copy's, and changes
// nothing. rec is nil when the file is read as it is, and when nothing says
// that there ever was one; the content is nil without a usable one. A file
// that is there and cannot be read is an error.
func (k *Kept) Read() (b []byte, rec *Recovery, err error) {
	b, err = os.ReadFile(k.path(""))
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return nil, nil, err
	}
	rec = &Recovery{Missing: missing, At: time.Now()}
	if !missing {
		if err = k.check(b); err == nil {
			return b, nil, nil
		}
		rec.Err = err.Error()
	}
	b, err = k.usable(CopySuffix)
	switch {
	case err == nil:
		rec.Restored = k.path(CopySuffix)
		return b, rec, nil
	case !missing:
		return nil, rec, nil
	case !errors.Is(err, fs.ErrNotExist):
		rec.Err = err.Error()
		return nil, rec, nil
	}
	if rec.MovedTo = k.lastAside(); rec.MovedTo == "" {
		return nil, nil, nil
	}
	return nil, rec, nil
}

// lastAside is the damaged file set aside last, "" without one.
func (k *Kept) lastAside() string {
	entries, _ := os.ReadDir(k.dir) // sorted by name
	for _, e := range slices.Backward(entries) {
		if strings.HasPrefix(e.Name(), k.name+asideInfix) {
			return filepath.Join(k.dir, e.Name())
		}
	}
	return ""
}

// usable reads the file's suffix neighbour, which has to pass the check.
func (k *Kept) usable(suffix string) ([]byte, error) {
	b, err := os.ReadFile(k.path(suffix))
	if err == nil {
		err = k.check(b)
	}
	return b, err
}

// Open is [Kept.Read] with the repair: file and copy are made the daemon's
// user's alone, a killed write's temporary files go, a damaged file is set
// aside, a content read from the copy becomes the file again, and a good file
// the copy. A step that fails is logged and ends nothing, so a directory that
// takes no write costs no start.
func (k *Kept) Open() (b []byte, rec *Recovery, err error) {
	for _, s := range []string{"", CopySuffix} {
		k.tighten(k.path(s))
	}
	temps := func(of string) bool { return of == k.name || of == k.name+CopySuffix }
	if err := RemoveTemps(k.dir, temps); err != nil && !errors.Is(err, fs.ErrNotExist) {
		k.log.Warn(k.topic+".temporary_files", slog.String("file", k.path("")), slog.String("error", err.Error()))
	}
	if b, rec, err = k.Read(); err != nil {
		return nil, nil, err
	}
	if b != nil && rec != nil && k.Amend != nil {
		b = k.Amend(b)
	}
	if rec != nil && !rec.Missing {
		if rec.MovedTo, err = k.setAside(""); err != nil {
			k.log.Warn(k.topic+".not_moved", slog.String("file", k.path("")), slog.String("error", err.Error()))
			return b, rec, nil
		}
		k.tighten(rec.MovedTo)
	}
	switch {
	case b == nil:
	case rec == nil:
		k.keep(b)
	default:
		if err := k.replace("", b); err != nil {
			k.log.Warn(k.topic+".restore_failed", slog.String("file", k.path("")), slog.String("error", err.Error()))
		}
	}
	return b, rec, nil
}

// Write replaces the file with b, after keeping the former content as the
// copy; the first write keeps b itself. A copy that cannot be written is
// logged, and the write goes on. On an error the former content is still there,
// in the file, or in the copy of a damaged one.
func (k *Kept) Write(b []byte) error {
	former, err := os.ReadFile(k.path(""))
	first := errors.Is(err, fs.ErrNotExist)
	switch {
	case first:
	case err != nil:
		return err
	case k.check(former) == nil:
		k.keep(former)
	default:
		if _, err := k.setAside(""); err != nil {
			return fmt.Errorf("the file is damaged and cannot be moved aside: %w", err)
		}
	}
	if err := k.replace("", b); err != nil {
		return err
	}
	if first {
		k.keep(b)
	}
	return nil
}

// keep makes b the copy. A damaged copy is set aside, not overwritten.
func (k *Kept) keep(b []byte) {
	had, err := os.ReadFile(k.path(CopySuffix))
	switch {
	case err != nil:
	case bytes.Equal(had, b):
		return
	case k.check(had) != nil:
		if _, err := k.setAside(CopySuffix); err != nil {
			k.log.Warn(k.topic+".not_moved", slog.String("file", k.path(CopySuffix)), slog.String("error", err.Error()))
			return
		}
	}
	if err := k.replace(CopySuffix, b); err != nil {
		k.log.Warn(k.topic+".backup_failed", slog.String("file", k.path(CopySuffix)), slog.String("error", err.Error()))
	}
}

// setAside renames the file's suffix neighbour to <file>.corrupt-<unix
// seconds>, or to the next name that is free.
func (k *Kept) setAside(suffix string) (to string, err error) {
	return SetAside(k.dir, k.name+suffix, k.name)
}

// SetAside renames dir/name to <as>.corrupt-<unix seconds>, or to the next
// second's that is free: one set aside earlier stays.
func SetAside(dir, name, as string) (to string, err error) {
	for at := time.Now().Unix(); ; at++ {
		to = filepath.Join(dir, fmt.Sprintf("%s%s%d", as, asideInfix, at))
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if err := os.Rename(filepath.Join(dir, name), to); err != nil {
			return "", err
		}
		return to, nil
	}
}

// replace makes b the file's suffix neighbour. A directory that does not sync
// is logged and no error: the file is in place, and its owner must agree with
// it.
func (k *Kept) replace(suffix string, b []byte) error {
	err := WriteFile(k.dir, k.name+suffix, b)
	if errors.Is(err, ErrNotDurable) {
		k.log.Warn(k.topic+".not_synced", slog.String("file", k.path(suffix)), slog.String("error", err.Error()))
		return nil
	}
	return err
}

// tighten is [Tighten], logged.
func (k *Kept) tighten(path string) {
	switch was, err := Tighten(path); {
	case err != nil:
		k.log.Warn(k.topic+".mode_wide", slog.String("file", path), slog.String("mode", was.String()), slog.String("error", err.Error()))
	case was != 0:
		k.log.Warn(k.topic+".mode_tightened", slog.String("file", path), slog.String("was", was.String()),
			slog.String("hint", "the file was readable beyond the daemon's user and is now 0600"))
	}
}
