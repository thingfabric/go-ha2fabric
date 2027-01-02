// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package nodes_test

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"testing"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/nodes"
)

// writerEnv names the directory the writer process renames a node in.
const writerEnv = "HA2FABRIC_TEST_NODES_WRITER"

// TestWriterProcess renames a node until it is killed, and says each rename that
// is done; no test.
func TestWriterProcess(t *testing.T) {
	dir := os.Getenv(writerEnv)
	if dir == "" {
		t.Skip("the process TestKilledWhileWriting kills")
	}
	r := open(t, dir)
	for i := 0; ; i++ {
		if err := r.Rename("alexa", fmt.Sprintf("n%d", i)); err != nil {
			t.Fatal(err)
		}
		fmt.Printf("done %d\n", i)
	}
}

// TestKilledWhileWriting: whenever a writer is killed, the next start reads the
// last change that was confirmed, or the one under way, and has no finding.
func TestKilledWhileWriting(t *testing.T) {
	dir := put(t, map[string]string{nodes.File: list(alexa)})
	for round := range 12 {
		c := exec.Command(os.Args[0], "-test.run=^TestWriterProcess$", "-test.v") //nolint:gosec // this test's own binary
		c.Env = append(os.Environ(), writerEnv+"="+dir)
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		last, armed := -1, false
		for sc := bufio.NewScanner(out); sc.Scan(); {
			if n, _ := fmt.Sscanf(sc.Text(), "done %d", &last); n == 1 && !armed {
				armed = true
				time.AfterFunc(time.Duration(rand.IntN(40_000))*time.Microsecond, func() { _ = c.Process.Kill() }) //nolint:gosec // a moment, no secret
			}
		}
		_ = c.Wait()
		r, log := logged(t, dir)
		if rec, ok := r.Recovered(); ok || r.Len() != 1 || log != "" {
			t.Fatalf("round %d: %v, %+v\n%s", round, keys(r), rec, log)
		}
		var at int
		if _, err := fmt.Sscanf(r.Nodes()[0].Label, "n%d", &at); err != nil || last < 0 || at < last || at > last+1 {
			t.Fatalf("round %d: confirmed %d, the file has %s", round, last, r.Nodes()[0].Label)
		}
	}
}
