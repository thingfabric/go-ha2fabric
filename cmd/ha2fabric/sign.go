// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// A daemon whose local socket is not open has nobody to answer --live, and a
// watchdog would restart it again and again although its nodes run. Until the
// socket opens it therefore renews a file, its sign of life, in the system's
// temporary directory, which fails for other reasons than the socket's.
const (
	// signEvery is how often the sign is renewed, and signAge how old one still
	// counts: a daemon that hangs or has gone shows within that time.
	signEvery = 5 * time.Second
	signAge   = time.Minute
)

// signPath is the sign of the daemon whose local socket is socket: both sides
// know that path, and two daemons have two.
func signPath(socket string) string {
	sum := sha256.Sum256([]byte(absolute(filepath.Clean(socket))))
	return filepath.Join(os.TempDir(), "ha2fabric-"+hex.EncodeToString(sum[:8])+".alive")
}

// keepSign renews the sign at path while down says that the socket is not
// open, and removes it otherwise and at the end.
func keepSign(ctx context.Context, path string, down func() bool, log *slog.Logger) {
	t := time.NewTicker(signEvery)
	defer t.Stop()
	defer func() { _ = os.Remove(path) }()
	said := false
	for {
		var err error
		if down() {
			err = renewSign(path)
		} else if err = os.Remove(path); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		if err != nil && !said {
			said = true
			log.Warn("ha2fabric.sign_of_life", slog.String("file", path), slog.String("error", err.Error()),
				slog.String("hint", "while the local socket is not open, a health check takes the daemon for dead, and a watchdog restarts it"))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// renewSign makes the sign at path one of now.
func renewSign(path string) error {
	if _, err := ownSign(path); err == nil {
		now := time.Now()
		return os.Chtimes(path, now, now)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // signPath, in the temporary directory
	if err != nil {
		return err
	}
	return f.Close()
}

// signed reports whether the daemon at path gave a sign of life lately.
func signed(path string) bool {
	fi, err := ownSign(path)
	return err == nil && time.Since(fi.ModTime()).Abs() < signAge
}

// ownSign is the file at path when it is a regular one of this user's: anyone
// may write in the temporary directory.
func ownSign(path string) (fs.FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if uid, ok := fileOwner(fi); !fi.Mode().IsRegular() || ok && uid != os.Geteuid() {
		return nil, fmt.Errorf("%s is there and is no file of this user's", path)
	}
	return fi, nil
}
