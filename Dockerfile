# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-ha2fabric Authors.
# The daemon's plain image: distroless, non-root, static (CGO_ENABLED=0). Run it
# on the host's network, the store on a volume, with a restart policy and a stop
# timeout above the daemon's stop budget of 25 s (Docker's default kills after
# 10 s); README.md has the same for Compose:
#
#   docker run -d --name ha2fabric --restart unless-stopped --stop-timeout 30 \
#     --network host -v ha2fabric:/data \
#     -e HA_URL=ws://homeassistant.local:8123/api/websocket -e HA_TOKEN=... \
#     ghcr.io/thingfabric/go-ha2fabric
#
# The web UI listens on the binary's default, 127.0.0.1:8099; to reach it from
# the network set WEB_LISTEN, with WEB_ALLOW naming the clients for WEB_ADMIN
# (docs/operations.md, The web UI):
#
#   -e WEB_LISTEN=0.0.0.0:8099 -e WEB_ALLOW=192.0.2.10
#
# The HEALTHCHECK runs `/ha2fabric --live`, which asks the daemon on its local
# socket whether it is alive, whatever Home Assistant does and wherever the web
# UI listens (docs/operations.md, Health). The socket is in the volume: the one
# place the user may write with a read-only root file system too.
#
# Base images by tag and digest; Dependabot (docker ecosystem) keeps both
# current. The licence texts of everything linked are in
# /usr/share/doc/go-ha2fabric/.

FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown
ENV CGO_ENABLED=0
RUN go build -trimpath \
      -ldflags="-s -w \
        -X thingfabric.dev/go-ha2fabric/internal/version.Version=${VERSION} \
        -X thingfabric.dev/go-ha2fabric/internal/version.Commit=${COMMIT} \
        -X thingfabric.dev/go-ha2fabric/internal/version.BuildDate=${BUILD_DATE}" \
      -o /out/ha2fabric ./cmd/ha2fabric && \
    mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=build /out/ha2fabric /ha2fabric
COPY LICENSE THIRD-PARTY-NOTICES.md /usr/share/doc/go-ha2fabric/
COPY licenses /usr/share/doc/go-ha2fabric/licenses
COPY --from=build --chown=nonroot:nonroot /out/data /data
VOLUME ["/data"]
ENV STORE_PATH=/data/ha2fabric.db BACKUP_SOCKET=/data/run/ha2fabric.sock
# 5540/tcp is Matter over TCP with CAMERA; 8099/tcp the web UI once
# WEB_LISTEN leaves loopback.
EXPOSE 5540/udp 5540/tcp 8099/tcp
LABEL \
  org.opencontainers.image.source="https://github.com/thingfabric/go-ha2fabric" \
  org.opencontainers.image.licenses="Apache-2.0"
# --start-interval needs Docker 25.0; an older one asks first after the interval.
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --start-interval=2s --retries=3 CMD ["/ha2fabric", "--live"]
USER nonroot:nonroot
ENTRYPOINT ["/ha2fabric"]
