#!/bin/sh
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The go-ha2fabric Authors.
#
# image_test.sh <container>: a running container of one of the images becomes
# healthy by its own health check, and a `docker stop` with the documented 30 s
# ends its daemon in order: the daemon's line, exit code 0, no kill. It removes
# the container. .github/workflows/ci.yml starts one of each image for it.
set -eu
c=${1:?container}

fail() {
  docker logs "$c" 2>&1 | tail -n 60
  echo "$c: $1" >&2
  exit 1
}

i=0
until [ "$(docker inspect -f '{{.State.Health.Status}}' "$c")" = healthy ]; do
  [ "$(docker inspect -f '{{.State.Running}}' "$c")" = true ] || fail "it ended before it was healthy"
  i=$((i + 1))
  [ "$i" -lt 60 ] || fail "not healthy after 60 s: $(docker inspect -f '{{json .State.Health}}' "$c")"
  sleep 1
done

start=$(date +%s)
docker stop -t 30 "$c" >/dev/null
took=$(($(date +%s) - start))
code=$(docker inspect -f '{{.State.ExitCode}}' "$c")
log=$(docker logs "$c" 2>&1)
[ "$code" = 0 ] || fail "exit code $code after the stop"
[ "$took" -lt 20 ] || fail "the stop took ${took} s"
case $log in *"msg=ha2fabric.stopping"*) ;; *) fail "the daemon did not hear the stop" ;; esac
# addon/Dockerfile mends the base's signal forwarder; this line is its defect.
case $log in *"invalid number"*) fail "the base's signal forwarder is not mended" ;; esac
docker rm -fv "$c" >/dev/null
echo "$c: healthy after about ${i} s, stopped in ${took} s"
