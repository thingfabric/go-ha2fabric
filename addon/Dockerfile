# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-ha2fabric Authors.
# Home Assistant add-on Dockerfile (the local-build fallback; the preferred path
# is the pre-built image `image:` in addon/config.yaml names, built by
# .github/workflows/release-on-tag.yml).
#
# The Go sources are at the repository root: build with the root as context,
#
#   docker build --build-arg BUILD_ARCH=amd64 -f addon/Dockerfile -t go-ha2fabric-addon .
#
# BUILD_ARCH (amd64, aarch64; the Supervisor passes it) picks the runtime
# base below. Every base is pinned by tag and digest, one FROM line each so
# that Dependabot (docker ecosystem) keeps them current; a BUILD_FROM the
# Supervisor passes is not used. No armv7: Home Assistant publishes no armv7
# base after 3.22-2025.11.1.

# An ARG used in a FROM is declared before the first FROM.
ARG BUILD_ARCH=amd64

# ---------- The per-arch Home Assistant base images ----------
FROM ghcr.io/home-assistant/amd64-base:3.24-2026.11.1@sha256:d4d8bc2b0b4b6158a2c8c863f2a4d20e84d98f829724bf34c3b165f8e3cee33f AS base-amd64
FROM ghcr.io/home-assistant/aarch64-base:3.24-2026.11.1@sha256:c1c5c5d83c7b5e75489c0751da127b07314fcf1984c99e24d0dbbe5f1184b4e5 AS base-aarch64

# ---------- Stage 1: build the Go binary ----------
FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=addon
ARG COMMIT=none
ARG BUILD_DATE=unknown
ENV CGO_ENABLED=0
RUN go build -trimpath \
      -ldflags="-s -w \
        -X thingfabric.dev/go-ha2fabric/internal/version.Version=${VERSION} \
        -X thingfabric.dev/go-ha2fabric/internal/version.Commit=${COMMIT} \
        -X thingfabric.dev/go-ha2fabric/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/ha2fabric ./cmd/ha2fabric

# ---------- Stage 2: Home Assistant add-on runtime ----------
FROM base-${BUILD_ARCH}
COPY --from=builder /out/ha2fabric /usr/bin/ha2fabric
COPY script/run.sh /run.sh
RUN chmod +x /run.sh
# The licence texts of everything linked.
COPY LICENSE THIRD-PARTY-NOTICES.md /usr/share/doc/go-ha2fabric/
COPY licenses /usr/share/doc/go-ha2fabric/licenses
# The container's SIGTERM goes to the CMD, which run.sh exec's into the
# daemon, and s6-overlay ends when the daemon exits: the stop takes the
# daemon's one budget of 25 s within the manifest's timeout: 30. Without it
# s6-overlay TERMs the CMD last and KILLs it after S6_KILL_GRACETIME, 3 s.
ENV S6_CMD_RECEIVE_SIGNALS=1
# The forwarder s6-overlay installs for it (libexec/stage0:77 copies
# etc/s6-linux-init/skel/CMDSIG to the SIG<signal> scripts) runs
# `kill -s "${0##*/SIG}" -- "$pid"` under the base's busybox sh, whose kill
# refuses the `--` there: every stop logged `sh: invalid number '--'` and
# the script exited 1, though the TERM still reached the daemon (the file
# read in both pinned bases, s6-overlay 3.2.3.2; the message reproduced in
# the aarch64 one). This drops the `--`, as go-fabric-server's add-on
# image does (its addon/Dockerfile), and is a no-op once the base's
# forwarder no longer carries it. The grep fails the build if the
# forwarder changed shape.
RUN cmdsig=/package/admin/s6-overlay/etc/s6-linux-init/skel/CMDSIG \
 && sed -i 's/ -- "\$pid"/ "$pid"/' "$cmdsig" \
 && grep -qF 'kill -s "${0##*/SIG}" "$pid"' "$cmdsig"
# Liveness, over the daemon's local socket (BACKUP_SOCKET, script/run.sh): the
# Supervisor shows the add-on as starting until the first answer, so the check
# comes every 2 s in the start period (from Docker 25.0 on; an older one asks
# first after the interval). The period covers run.sh's wait for the
# Supervisor, two minutes at most.
HEALTHCHECK --interval=30s --timeout=5s --start-period=180s --start-interval=2s --retries=3 \
  CMD ["/usr/bin/ha2fabric", "--live", "--backup-socket", "/run/ha2fabric/backup.sock"]
ARG BUILD_ARCH
ARG VERSION=addon
ARG BUILD_VERSION=${VERSION}
LABEL \
  io.hass.version="${BUILD_VERSION}" \
  io.hass.type="addon" \
  io.hass.arch="${BUILD_ARCH}" \
  org.opencontainers.image.source="https://github.com/thingfabric/go-ha2fabric" \
  org.opencontainers.image.licenses="Apache-2.0"
CMD ["/run.sh"]
