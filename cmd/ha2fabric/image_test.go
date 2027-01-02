// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package main

import (
	"net"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-ha2fabric/internal/config"
)

// TestImageDefaults holds the plain image's defaults against the
// repository's Dockerfile: the web UI is not given a listener beyond
// loopback — the binary's default 127.0.0.1:8099 holds unless the operator
// sets WEB_LISTEN — the camera's TCP port is declared, the HEALTHCHECK
// asks --live in exec form (#71) on a socket in the volume, and a .dockerignore keeps the notes,
// the held files and the repository's history out of the build context.
func TestImageDefaults(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range imageListenProblems(string(b)) {
		t.Error(p)
	}
	var expose []string
	for _, in := range instructions(string(b)) {
		if f := strings.Fields(in); len(f) > 0 && strings.EqualFold(f[0], "EXPOSE") {
			expose = append(expose, f[1:]...)
		}
	}
	for _, p := range []string{"5540/udp", "5540/tcp"} {
		if !strings.Contains(strings.Join(expose, " "), p) {
			t.Errorf("EXPOSE %v lacks %s", expose, p)
		}
	}
	checkHealth(t, string(b), `CMD ["/ha2fabric", "--live"]`)
	// The volume is the one place the image's user may write with a read-only
	// root file system too; a directory of its own, as listenBackup wants it.
	if !strings.Contains(string(b), " BACKUP_SOCKET=/data/run/") {
		t.Error("the image names no BACKUP_SOCKET in a directory of its own in /data")
	}
	ig, err := os.ReadFile("../../.dockerignore")
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for line := range strings.Lines(string(ig)) {
		have[strings.TrimSpace(line)] = true
	}
	for _, p := range []string{".git", "notes", "held", "dist", "**/.env", "**/*.db"} {
		if !have[p] {
			t.Errorf(".dockerignore lacks %s", p)
		}
	}
}

// checkHealth holds an image's one HEALTHCHECK on cmd, in exec form (the
// distroless image has no shell), and on a first answer that does not wait for
// the interval: the Supervisor shows an add-on as starting until then.
func checkHealth(t *testing.T, dockerfile, cmd string) {
	t.Helper()
	var check []string
	for _, in := range instructions(dockerfile) {
		if f := strings.Fields(in); len(f) > 0 && strings.EqualFold(f[0], "HEALTHCHECK") {
			check = append(check, strings.Join(f, " "))
		}
	}
	if len(check) != 1 || !strings.Contains(check[0], cmd) || !strings.Contains(check[0], "--start-interval=2s") {
		t.Errorf("HEALTHCHECK %q, want one with a start interval and %s", check, cmd)
	}
}

// TestAddonLiveness: the add-on's image asks the daemon on the socket run.sh
// gives it, and the manifest names no port for the Supervisor to ask, which
// another program may hold.
func TestAddonLiveness(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile("../../" + p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	checkHealth(t, read("addon/Dockerfile"), `CMD ["/usr/bin/ha2fabric", "--live", "--backup-socket", "/run/ha2fabric/backup.sock"]`)
	if !strings.Contains(read("script/run.sh"), `export BACKUP_SOCKET="/run/ha2fabric/backup.sock"`) {
		t.Error("run.sh gives the daemon another socket than the health check asks")
	}
	for line := range strings.Lines(read("addon/config.yaml")) {
		if strings.HasPrefix(line, "watchdog:") {
			t.Errorf("the manifest has the Supervisor ask a port: %s", line)
		}
	}
}

// TestAddonSchemaTakesSavedOptions: the add-on starts with what an
// installation may have saved: an empty label, which add-ons before 0.8.0
// took, and as issue_url a URL, nothing or "off".
func TestAddonSchemaTakesSavedOptions(t *testing.T) {
	b, err := os.ReadFile("../../addon/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, schema, _ := strings.Cut(string(b), "\nschema:\n")
	typ := func(key string) string {
		for line := range strings.Lines(schema) {
			if v, ok := strings.CutPrefix(line, "  "+key+": "); ok {
				return strings.TrimSpace(v)
			}
		}
		t.Fatalf("no %s in the schema", key)
		return ""
	}
	if got := typ("label"); got != "str(0,32)" {
		t.Errorf("label: %s", got)
	}
	m := regexp.MustCompile(`^match\((.*)\)\?$`).FindStringSubmatch(typ("issue_url"))
	if m == nil {
		t.Fatalf("issue_url: %s", typ("issue_url"))
	}
	re := regexp.MustCompile(m[1])
	for v, want := range map[string]bool{
		"": true, "off": true, config.DefaultIssueURL: true, config.LegacyIssueURL: true, "HTTP://tracker.example/new": true,
		"offline": false, "javascript:alert(1)": false, "ftp://tracker.example/new": false, "https://": false,
	} {
		if re.MatchString(v) != want {
			t.Errorf("issue_url %q: taken %v, want %v", v, !want, want)
		}
	}
}

// TestDocumentedContainerRestarts: every documented command that leaves the
// daemon running in a container has it started again after a crash or a reboot,
// and stopped with time for its nodes.
func TestDocumentedContainerRestarts(t *testing.T) {
	found := 0
	for _, p := range []string{"README.md", "Dockerfile", "docs/operations.md"} {
		b, err := os.ReadFile("../../" + p)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(string(b), "\\\n#", "")
		text = strings.ReplaceAll(text, "\\\n", "")
		for line := range strings.Lines(text) {
			if !strings.Contains(line, "docker run ") {
				continue
			}
			found++
			for _, want := range []string{" -d ", " --name ", " --restart unless-stopped ", " --stop-timeout 30 "} {
				if !strings.Contains(line, want) {
					t.Errorf("%s: no%sin: %s", p, want, line)
				}
			}
		}
	}
	if found < 2 {
		t.Errorf("%d commands read, want README.md's and the Dockerfile's", found)
	}
}

// instructions are a Dockerfile's instructions with their continuation
// lines joined and the comments left out.
func instructions(dockerfile string) []string {
	var out []string
	var cur strings.Builder
	for line := range strings.Lines(dockerfile) {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "#") || t == "" && cur.Len() == 0 {
			continue
		}
		if c, ok := strings.CutSuffix(t, "\\"); ok {
			cur.WriteString(c + " ")
			continue
		}
		cur.WriteString(t)
		out = append(out, cur.String())
		cur.Reset()
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// imageListenProblems are the Dockerfile's settings of the web UI's
// listener beyond loopback: WEB_LISTEN in an ENV, in either form and on a
// continuation line, and --web-listen in an ENTRYPOINT or CMD.
func imageListenProblems(dockerfile string) []string {
	var out []string
	check := func(v string) {
		v = strings.Trim(v, `"'`)
		host, _, err := net.SplitHostPort(v)
		if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
			out = append(out, "the image sets WEB_LISTEN="+v+", which is not loopback")
		}
	}
	for _, in := range instructions(dockerfile) {
		f := strings.Fields(in)
		if len(f) == 0 {
			continue
		}
		switch strings.ToUpper(f[0]) {
		case "ENV":
			if len(f) == 3 && !strings.Contains(f[1], "=") {
				if f[1] == "WEB_LISTEN" {
					check(f[2])
				}
				continue
			}
			for _, kv := range f[1:] {
				if k, v, _ := strings.Cut(kv, "="); k == "WEB_LISTEN" {
					check(v)
				}
			}
		case "ENTRYPOINT", "CMD":
			if strings.Contains(in, "--web-listen") || strings.Contains(in, "-web-listen") {
				out = append(out, "the image's "+strings.ToUpper(f[0])+" passes --web-listen: "+in)
			}
		}
	}
	return out
}

// TestImageListenProblems holds the reading of the Dockerfile on the
// forms that escaped it.
func TestImageListenProblems(t *testing.T) {
	for src, want := range map[string]int{
		"ENV STORE_PATH=/data/x.db\nENTRYPOINT [\"/ha2fabric\"]\n":          0,
		"ENV WEB_LISTEN=127.0.0.1:8099\n":                                   0,
		"ENV WEB_LISTEN=0.0.0.0:8099\n":                                     1,
		"ENV A=1 \\\n    WEB_LISTEN=0.0.0.0:8099\n":                         1,
		"ENV WEB_LISTEN :8099\n":                                            1,
		"# ENV WEB_LISTEN=0.0.0.0:8099\n":                                   0,
		"ENTRYPOINT [\"/ha2fabric\", \"--web-listen\", \"0.0.0.0:8099\"]\n": 1,
		"CMD [\"-web-listen=:8099\"]\n":                                     1,
	} {
		if got := imageListenProblems(src); len(got) != want {
			t.Errorf("%q: %v, want %d problems", src, got, want)
		}
	}
}

// TestAddonStopTimeout: the add-on's stop timeout leaves the daemon's stop
// budget room, so the Supervisor's SIGKILL does not land inside a node's
// stop (its default is 10 s).
func TestAddonStopTimeout(t *testing.T) {
	b, err := os.ReadFile("../../addon/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(b)) {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), "timeout:")
		if !ok {
			continue
		}
		secs, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || time.Duration(secs)*time.Second < defaultStopBudget+5*time.Second {
			t.Fatalf("timeout: %s leaves the stop budget %v no room", strings.TrimSpace(v), defaultStopBudget)
		}
		return
	}
	t.Fatalf("addon/config.yaml sets no timeout; the Supervisor's default 10 s is below the stop budget %v", defaultStopBudget)
}

// TestAddonHotBackup (#104): the add-on is backed up hot, its hooks call
// the daemon on the socket run.sh gives it, the live stores are left out
// and their snapshots are not, and the daemon snapshots at its stop.
func TestAddonHotBackup(t *testing.T) {
	b, err := os.ReadFile("../../addon/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := os.ReadFile("../../script/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	const sock = "/run/ha2fabric/backup.sock"
	for _, want := range []string{`export BACKUP_SOCKET="` + sock + `"`, `export SNAPSHOT_ON_STOP="true"`} {
		if !strings.Contains(string(r), want) {
			t.Errorf("script/run.sh lacks %s", want)
		}
	}
	keys := map[string]string{}
	var exclude []string
	inExclude := false
	for line := range strings.Lines(string(b)) {
		l := strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(strings.TrimSpace(l), "#") || strings.TrimSpace(l) == "" {
			continue
		}
		if item, ok := strings.CutPrefix(l, "  - "); ok && inExclude {
			exclude = append(exclude, strings.Trim(item, `"`))
			continue
		}
		k, v, _ := strings.Cut(l, ":")
		keys[k] = strings.TrimSpace(v)
		inExclude = k == "backup_exclude"
	}
	for k, want := range map[string]string{
		"backup":      "hot",
		"backup_pre":  "/usr/bin/ha2fabric --backup snapshot --backup-socket " + sock,
		"backup_post": "/usr/bin/ha2fabric --backup remove --backup-socket " + sock,
	} {
		if keys[k] != want {
			t.Errorf("addon/config.yaml %s: %q, want %q", k, keys[k], want)
		}
	}
	for _, p := range []string{"*.db", "*.db-journal", "*.db-wal", "*.db-shm"} {
		if !slices.Contains(exclude, p) {
			t.Errorf("backup_exclude %v lacks %s", exclude, p)
		}
	}
	for _, p := range exclude {
		if m, _ := path.Match(p, "ha2fabric.db.snapshot"); m {
			t.Errorf("backup_exclude %s matches the snapshot", p)
		}
	}
}

// TestAddonStopSignal: the add-on's final stage hands the container's
// SIGTERM to the CMD (S6_CMD_RECEIVE_SIGNALS=1) and run.sh exec's the
// daemon into that process, so the stop budget is the daemon's and not
// s6-overlay's 3 s S6_KILL_GRACETIME.
func TestAddonStopSignal(t *testing.T) {
	b, err := os.ReadFile("../../addon/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	set := false
	for _, in := range instructions(string(b)) {
		f := strings.Fields(in)
		switch {
		case len(f) == 0:
		case strings.EqualFold(f[0], "FROM"):
			set = false // an ENV holds in its own stage only
		case strings.EqualFold(f[0], "ENV") && slices.Contains(f[1:], "S6_CMD_RECEIVE_SIGNALS=1"):
			set = true
		}
	}
	if !set {
		t.Error("addon/Dockerfile's final stage does not set ENV S6_CMD_RECEIVE_SIGNALS=1: s6-overlay TERMs the daemon last and KILLs it 3 s later")
	}
	r, err := os.ReadFile("../../script/run.sh")
	if err != nil {
		t.Fatal(err)
	}
	last := ""
	for line := range strings.Lines(string(r)) {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
			last = l
		}
	}
	if last != "exec /usr/bin/ha2fabric" {
		t.Errorf("script/run.sh ends with %q, not exec /usr/bin/ha2fabric: the signal would reach the shell, not the daemon", last)
	}
}
