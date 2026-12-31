// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package datadir writes and guards the daemon's own files in its data
// directory: the node stores and their snapshots, the node list, the
// passcode and the web UI's selections. Most hold keys or passcodes, so each
// is the daemon's user's alone (mode 0600) and is replaced as a whole.
package datadir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// tempInfix joins a file's name and the random part of the temporary file
// it is written to first. go-fabric's snapshots use the same one (go-fabric
// store/snapshot.go:26-28 at v0.51.0).
const tempInfix = ".tmp-"

// ErrNotDurable is a [WriteFile] whose file is in place, whole and synced,
// while the directory's sync failed: after a power failure the former file
// may be back. A file system that does not sync directories answers it
// every time.
var ErrNotDurable = errors.New("the file is written, its directory entry is not synced")

// WriteFile replaces dir/name with data, mode 0600: a temporary file
// beside it, synced, renamed onto name, the directory synced. A reader
// sees the former file or the new one, never a part. Any error but
// [ErrNotDurable] leaves the former file.
func WriteFile(dir, name string, data []byte) error {
	tmp, err := os.CreateTemp(dir, name+tempInfix+"*") // mode 0600
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmpName, filepath.Join(dir, name))
	}
	if werr != nil {
		_ = os.Remove(tmpName)
		return werr
	}
	if err := Sync(dir); err != nil {
		return fmt.Errorf("%w: %w", ErrNotDurable, err)
	}
	return nil
}

// TempOf is the file that name is a temporary file of; ok is false for any
// other name.
func TempOf(name string) (of string, ok bool) {
	i := strings.LastIndex(name, tempInfix)
	if i <= 0 {
		return "", false
	}
	digits := name[i+len(tempInfix):]
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return "", false
	}
	return name[:i], true
}

// RemoveTemps removes the temporary files in dir that a killed process left
// of the files owned reports. No write of these may be under way.
func RemoveTemps(dir string, owned func(name string) bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		of, ok := TempOf(e.Name())
		if !ok || !e.Type().IsRegular() || !owned(of) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Tighten sets the file at path to 0600 when group or others have any
// right on it — copied, restored from a backup, or written by a version
// that did not set the mode — and answers the mode it had; 0 when there was
// nothing to do, no such file, or a path that is none (a directory). On an error the file is as it was.
func Tighten(path string) (was fs.FileMode, err error) {
	if runtime.GOOS == "windows" {
		return 0, nil // no POSIX modes; the data directory's ACL is the service's concern
	}
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	was = fi.Mode().Perm()
	if !fi.Mode().IsRegular() || was&0o077 == 0 {
		return 0, nil
	}
	return was, os.Chmod(path, 0o600)
}
